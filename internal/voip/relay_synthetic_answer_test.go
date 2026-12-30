package voip

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/pion/logging"
	"github.com/pion/transport/v5/vnet"
	"github.com/pion/webrtc/v4"
)

// Exercise the exact production Pion-offer-to-relay-answer path without
// contacting a real relay. The expected fingerprint is a reference pin.
func TestSyntheticRelayAnswerAcceptedByPion(t *testing.T) {
	router, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "10.2.0.0/24", LoggerFactory: logging.NewDefaultLoggerFactory()})
	if err != nil {
		t.Fatal(err)
	}
	n, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{"10.2.0.10"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = router.AddNet(n); err != nil {
		t.Fatal(err)
	}
	if err = router.Start(); err != nil {
		t.Fatal(err)
	}
	defer router.Stop()
	var se webrtc.SettingEngine
	se.SetNet(n)
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	r, err := newSCTPRelay(pc)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	done := webrtc.GatheringCompletePromise(pc)
	if err = pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Reserved documentation IP: virtual network never dials actual internet.
	c := RelayConfig{Address: netip.MustParseAddrPort("192.0.2.1:3478"), AuthToken: "ZmFrZV90b2tlbg==", ICEPassword: "fixture-password-123456789"}
	answer, err := relayAnswer(pc.LocalDescription().SDP, c)
	if err != nil {
		t.Fatal("answer construction:", err)
	}
	if err = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatal("Pion rejected synthetic answer:", err)
	}
}
