package voip

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

var (
	ErrRelayClosed       = errors.New("voip: relay closed")
	ErrRelayBackpressure = errors.New("voip: relay send budget exhausted")
	ErrRelayEndpoint     = errors.New("voip: invalid relay endpoint")
)

type relayStageError struct {
	stage string
	cause error
}

func (e *relayStageError) Error() string { return "voip: relay stage " + e.stage }
func (e *relayStageError) Unwrap() error { return e.cause }
func relayDialFailure(stage string, err error) error {
	return &relayStageError{stage: stage, cause: err}
}

// RelayFailureCode is safe for technical diagnostics. Never return Pion's
// error text, ICE password, relay IP, SDP or certificate data.
func RelayFailureCode(err error) string {
	var failure *relayStageError
	if errors.As(err, &failure) {
		return failure.stage
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, ErrRelayEndpoint):
		return "invalid-relay"
	case errors.Is(err, ErrRelayUnavailable):
		return "no-relay"
	case errors.Is(err, ErrRelayClosed):
		return "closed"
	case err == nil:
		return ""
	default:
		return "other"
	}
}

const maxRelayPacket = 1500
const maxRelayBuffered = 10 * 1024

// Fixed relay certificate fingerprint used by the existing video driver.
// Never disable DTLS certificate validation.
const relayFingerprint = "F9:CA:0C:98:A3:CC:71:D6:42:CE:5A:E2:53:D2:15:20:D3:1B:BA:D8:57:A4:F0:AF:BE:0B:FB:F3:6B:0C:A0:68"

type RelayConfig struct {
	Address     netip.AddrPort
	AuthToken   string `json:"-"`
	ICEPassword string `json:"-"`
}

func (c RelayConfig) String() string {
	return fmt.Sprintf("relay config %s (credentials redacted)", c.Address)
}
func (c RelayConfig) GoString() string { return c.String() }

func publicRelayAddress(a netip.AddrPort) bool {
	ip := a.Addr()
	return a.IsValid() && a.Port() != 0 && ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast()
}
func sdpToken(s string, min, max int) bool {
	if len(s) < min || len(s) > max {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=_-.", c) {
			return false
		}
	}
	return true
}

// relayAnswer constructs the same single application/data-channel answer
// as the existing video driver, with the authenticated relay's endpoint and
// pinned certificate. Credentials cannot inject arbitrary SDP lines.
func relayAnswer(offer string, c RelayConfig) (string, error) {
	if !publicRelayAddress(c.Address) || !sdpToken(c.AuthToken, 4, 256) || !sdpToken(c.ICEPassword, 22, 256) {
		return "", ErrRelayEndpoint
	}
	lines := strings.Split(strings.ReplaceAll(offer, "\r\n", "\n"), "\n")
	var out []string
	var apps, ufrags, pwds, fps, setups int
	for _, l := range lines {
		if strings.HasPrefix(l, "a=candidate:") || l == "a=end-of-candidates" || strings.HasPrefix(l, "a=ice-options:") {
			continue
		}
		switch {
		case strings.HasPrefix(l, "m="):
			if !strings.HasPrefix(l, "m=application ") {
				return "", ErrRelayEndpoint
			}
			apps++
		case strings.HasPrefix(l, "a=ice-ufrag:"):
			l = "a=ice-ufrag:" + c.AuthToken
			ufrags++
		case strings.HasPrefix(l, "a=ice-pwd:"):
			l = "a=ice-pwd:" + c.ICEPassword
			pwds++
		case strings.HasPrefix(l, "a=fingerprint:"):
			l = "a=fingerprint:sha-256 " + relayFingerprint
			fps++
		case strings.HasPrefix(l, "a=setup:"):
			l = "a=setup:passive"
			setups++
		case strings.HasPrefix(l, "a=max-message-size:"):
			l = "a=max-message-size:1500"
		}
		if l != "" {
			out = append(out, l)
		}
	}
	if apps != 1 || ufrags != 1 || pwds != 1 || fps != 1 || setups != 1 {
		return "", ErrRelayEndpoint
	}
	out = append(out, fmt.Sprintf("a=candidate:2 1 udp 2122262783 %s %d typ host generation 0 network-cost 5", c.Address.Addr(), c.Address.Port()), "a=end-of-candidates")
	return strings.Join(out, "\r\n") + "\r\n", nil
}

// Relay carries authenticated media envelopes, never interprets raw media as
// evidence of an active call. PacketQueue is bounded: dropping live packets
// under pressure is safer than unbounded buffering.
type Relay interface {
	Send([]byte) error
	Packets() <-chan []byte
	Done() <-chan struct{}
	Close() error
}
type sctpRelay struct {
	localUfrag           string
	pc                   *webrtc.PeerConnection
	channel              *webrtc.DataChannel
	queue                chan []byte
	ready, done          chan struct{}
	closeOnce, readyOnce sync.Once
	writeMu              sync.Mutex
	failureMu            sync.Mutex
	failure              string
}

func newSCTPRelay(pc *webrtc.PeerConnection) (*sctpRelay, error) {
	r := &sctpRelay{pc: pc, queue: make(chan []byte, 64), ready: make(chan struct{}), done: make(chan struct{})}
	ordered := false
	dc, e := pc.CreateDataChannel("wa-web-call", &webrtc.DataChannelInit{Ordered: &ordered})
	if e != nil {
		return nil, e
	}
	r.channel = dc
	bind := func(d *webrtc.DataChannel) {
		d.OnMessage(func(m webrtc.DataChannelMessage) {
			if m.IsString || len(m.Data) == 0 || len(m.Data) > maxRelayPacket {
				return
			}
			select {
			case <-r.done:
				return
			default:
			}
			data := append([]byte{}, m.Data...)
			select {
			case r.queue <- data:
			default:
			}
		})
	}
	bind(dc)
	pc.OnDataChannel(bind)
	dc.OnOpen(func() { r.readyOnce.Do(func() { close(r.ready) }) })
	dc.OnClose(func() { r.noteFailure("data-channel-closed"); go r.Close() })
	dc.OnError(func(error) { r.noteFailure("data-channel-error"); go r.Close() })
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			stage := "peer-" + state.String() + "-ice-" + pc.ICEConnectionState().String()
			if sc := pc.SCTP(); sc != nil && sc.Transport() != nil {
				stage += "-dtls-" + sc.Transport().State().String()
			}
			r.noteFailure(stage)
			go r.Close()
		}
	})
	return r, nil
}
func (r *sctpRelay) noteFailure(stage string) {
	r.failureMu.Lock()
	defer r.failureMu.Unlock()
	if r.failure == "" {
		r.failure = stage
	}
}
func (r *sctpRelay) failureCode() string {
	r.failureMu.Lock()
	defer r.failureMu.Unlock()
	if r.failure == "" {
		return "closed"
	}
	return r.failure
}
func DialSCTPRelay(ctx context.Context, c RelayConfig) (Relay, error) {
	if !dialableRelayAddress(c.Address) || !sdpToken(c.AuthToken, 4, 256) || !sdpToken(c.ICEPassword, 22, 256) {
		return nil, relayDialFailure("relay-config", ErrRelayEndpoint)
	}
	// A bounded establishment is distinct from the caller's ongoing session.
	setup, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	pc, e := webrtc.NewPeerConnection(webrtc.Configuration{})
	if e != nil {
		return nil, relayDialFailure("peer-create", e)
	}
	r, e := newSCTPRelay(pc)
	if e != nil {
		_ = pc.Close()
		return nil, relayDialFailure("data-channel-create", e)
	}
	failed := true
	defer func() {
		if failed {
			_ = r.Close()
		}
	}()
	offer, e := pc.CreateOffer(nil)
	if e != nil {
		return nil, relayDialFailure("create-offer", e)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if e = pc.SetLocalDescription(offer); e != nil {
		return nil, relayDialFailure("set-local", e)
	}
	select {
	case <-gathered:
	case <-setup.Done():
		if errors.Is(setup.Err(), context.Canceled) {
			return nil, setup.Err()
		}
		return nil, relayDialFailure("ice-gather-timeout", setup.Err())
	}
	local := pc.LocalDescription()
	if local == nil {
		return nil, relayDialFailure("local-ufrag", ErrRelayEndpoint)
	}
	// Save the actual local ICE username from Pion, never fabricate it.
	for _, line := range strings.Split(strings.ReplaceAll(local.SDP, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "a=ice-ufrag:") {
			if r.localUfrag != "" {
				return nil, relayDialFailure("local-ufrag", ErrRelayEndpoint)
			}
			r.localUfrag = strings.TrimPrefix(line, "a=ice-ufrag:")
		}
	}
	if !sdpToken(r.localUfrag, 4, 256) {
		return nil, relayDialFailure("local-ufrag", ErrRelayEndpoint)
	}
	answer, e := relayAnswer(local.SDP, c)
	if e != nil {
		return nil, relayDialFailure("answer-build", e)
	}
	if e = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); e != nil {
		return nil, relayDialFailure("set-remote", ErrRelayEndpoint)
	}
	select {
	case <-r.ready:
		failed = false
	case <-setup.Done():
		if errors.Is(setup.Err(), context.Canceled) {
			return nil, setup.Err()
		}
		return nil, relayDialFailure("connection-timeout-ice-"+pc.ICEConnectionState().String(), setup.Err())
	case <-r.done:
		return nil, relayDialFailure(r.failureCode(), ErrRelayClosed)
	}
	go func() {
		select {
		case <-ctx.Done():
			_ = r.Close()
		case <-r.done:
		}
	}()
	return r, nil
}
func (r *sctpRelay) Send(p []byte) error {
	if len(p) == 0 || len(p) > maxRelayPacket {
		return ErrPacket
	}
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	select {
	case <-r.done:
		return ErrRelayClosed
	default:
	}
	if r.channel.ReadyState() != webrtc.DataChannelStateOpen {
		return ErrRelayClosed
	}
	if r.channel.BufferedAmount()+uint64(len(p)) > maxRelayBuffered {
		return ErrRelayBackpressure
	}
	return r.channel.Send(p)
}
func (r *sctpRelay) Packets() <-chan []byte { return r.queue }
func (r *sctpRelay) Done() <-chan struct{}  { return r.done }
func (r *sctpRelay) Close() error {
	var err error
	r.closeOnce.Do(func() { close(r.done); err = r.pc.Close() })
	return err
}

type udpRelay struct {
	conn    *net.UDPConn
	queue   chan []byte
	done    chan struct{}
	once    sync.Once
	writeMu sync.Mutex
}

func DialUDPRelay(ctx context.Context, addr netip.AddrPort) (Relay, error) {
	if !dialableRelayAddress(addr) {
		return nil, ErrRelayEndpoint
	}
	return dialUDP(ctx, addr)
}
func dialUDP(ctx context.Context, addr netip.AddrPort) (Relay, error) {
	c, e := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(addr))
	if e != nil {
		return nil, e
	}
	r := &udpRelay{conn: c, queue: make(chan []byte, 64), done: make(chan struct{})}
	go func() {
		defer r.Close()
		buf := make([]byte, maxRelayPacket+1)
		for {
			n, e := c.Read(buf)
			if e != nil {
				return
			}
			if n == 0 || n > maxRelayPacket {
				continue
			}
			p := append([]byte{}, buf[:n]...)
			select {
			case r.queue <- p:
			default:
			}
		}
	}()
	go func() {
		select {
		case <-ctx.Done():
			_ = r.Close()
		case <-r.done:
		}
	}()
	return r, nil
}
func (r *udpRelay) Send(p []byte) error {
	if len(p) == 0 || len(p) > maxRelayPacket {
		return ErrPacket
	}
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	select {
	case <-r.done:
		return ErrRelayClosed
	default:
	}
	_ = r.conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, e := r.conn.Write(p)
	return e
}
func (r *udpRelay) Packets() <-chan []byte { return r.queue }
func (r *udpRelay) Done() <-chan struct{}  { return r.done }
func (r *udpRelay) Close() error {
	var e error
	r.once.Do(func() { close(r.done); e = r.conn.Close() })
	return e
}
