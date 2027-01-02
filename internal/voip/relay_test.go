package voip

import (
	"bytes"
	"context"
	"github.com/pion/logging"
	"github.com/pion/transport/v5/vnet"
	"github.com/pion/webrtc/v4"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestRelayAnswerPinAndInjection(t *testing.T) {
	// A documentation-only address is sufficient to construct a test SDP;
	// no connection attempt is made to it.
	c := RelayConfig{Address: netip.MustParseAddrPort("192.0.2.1:3480"), AuthToken: "fixture-token", ICEPassword: "fixture-password-123456789"}
	offer := "v=0\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\na=ice-ufrag:old\r\na=ice-pwd:old\r\na=fingerprint:sha-256 old\r\na=setup:actpass\r\na=candidate:old\r\na=max-message-size:100000\r\n"
	answer, e := relayAnswer(offer, c)
	if e != nil || !strings.Contains(answer, "192.0.2.1 3480") || !strings.Contains(answer, relayFingerprint) || strings.Contains(answer, "a=candidate:old") {
		t.Fatal(e)
	}
	c.AuthToken = "x\r\na=candidate:injection"
	if _, e = relayAnswer(offer, c); e == nil {
		t.Fatal("SDP injection accepted")
	}
}
func TestLocalUDPRelayTransport(t *testing.T) {
	// Real loopback UDP, no WhatsApp, account or external endpoint.
	endpoint, e := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer endpoint.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	addr := endpoint.LocalAddr().(*net.UDPAddr).AddrPort()
	if _, e = DialUDPRelay(ctx, addr); e == nil {
		t.Fatal("public dial accepted loopback")
	}
	r, e := dialUDP(ctx, addr)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if e = r.Send([]byte("fixture")); e != nil {
		t.Fatal(e)
	}
	_ = endpoint.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 64)
	n, peer, e := endpoint.ReadFromUDP(buf)
	if e != nil || !bytes.Equal(buf[:n], []byte("fixture")) {
		t.Fatal(e)
	}
	if _, e = endpoint.WriteToUDP([]byte("reply"), peer); e != nil {
		t.Fatal(e)
	}
	select {
	case p := <-r.Packets():
		if string(p) != "reply" {
			t.Fatal("unexpected payload")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
func TestLocalSCTPDataChannel(t *testing.T) {
	// Use a virtual IP network in the test only: the execution sandbox
	// cannot enumerate host interfaces via netlink. DTLS, ICE and SCTP
	// themselves still run real authenticated handshakes.
	router, e := vnet.NewRouter(&vnet.RouterConfig{CIDR: "10.0.0.0/24", LoggerFactory: logging.NewDefaultLoggerFactory()})
	if e != nil {
		t.Fatal(e)
	}
	networkA, e := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{"10.0.0.10"}})
	if e != nil {
		t.Fatal(e)
	}
	networkB, e := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{"10.0.0.11"}})
	if e != nil {
		t.Fatal(e)
	}
	if e = router.AddNet(networkA); e != nil {
		t.Fatal(e)
	}
	if e = router.AddNet(networkB); e != nil {
		t.Fatal(e)
	}
	if e = router.Start(); e != nil {
		t.Fatal(e)
	}
	defer router.Stop()
	var seA, seB webrtc.SettingEngine
	seA.SetNet(networkA)
	seB.SetNet(networkB)
	a, e := webrtc.NewAPI(webrtc.WithSettingEngine(seA)).NewPeerConnection(webrtc.Configuration{})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	b, e := webrtc.NewAPI(webrtc.WithSettingEngine(seB)).NewPeerConnection(webrtc.Configuration{})
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	r, e := newSCTPRelay(a)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	received := make(chan []byte, 1)
	b.OnDataChannel(func(d *webrtc.DataChannel) {
		d.OnMessage(func(m webrtc.DataChannelMessage) {
			select {
			case received <- append([]byte{}, m.Data...):
			default:
			}
			_ = d.Send([]byte("reply"))
		})
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	offer, e := a.CreateOffer(nil)
	if e != nil {
		t.Fatal(e)
	}
	done := webrtc.GatheringCompletePromise(a)
	if e = a.SetLocalDescription(offer); e != nil {
		t.Fatal(e)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if e = b.SetRemoteDescription(*a.LocalDescription()); e != nil {
		t.Fatal(e)
	}
	answer, e := b.CreateAnswer(nil)
	if e != nil {
		t.Fatal(e)
	}
	done = webrtc.GatheringCompletePromise(b)
	if e = b.SetLocalDescription(answer); e != nil {
		t.Fatal(e)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if e = a.SetRemoteDescription(*b.LocalDescription()); e != nil {
		t.Fatal(e)
	}
	select {
	case <-r.ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if e = r.Send([]byte("authenticated DTLS SCTP fixture")); e != nil {
		t.Fatal(e)
	}
	select {
	case p := <-received:
		if string(p) != "authenticated DTLS SCTP fixture" {
			t.Fatal("payload")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case p := <-r.Packets():
		if string(p) != "reply" {
			t.Fatal("reply")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
