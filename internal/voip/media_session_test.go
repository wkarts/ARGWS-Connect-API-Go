package voip

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"sync"
	"testing"
	"time"

	voipAudio "connect-api-go/internal/voip/audio"
	"go.mau.fi/whatsmeow/types"
)

type pcmFixture struct{}

func (pcmFixture) Encode(p []int16) ([]byte, error) {
	if len(p) != voipAudio.FrameSamples {
		return nil, voipAudio.ErrFrame
	}
	// Fixture codec uses two bytes per frame, not a real MLow stream.
	return []byte{0x2a, byte(p[0])}, nil
}
func (pcmFixture) Decode(p []byte) ([]int16, error) {
	if len(p) != 2 || p[0] != 0x2a {
		return nil, voipAudio.ErrFrame
	}
	result := make([]int16, voipAudio.FrameSamples)
	result[0] = int16(p[1])
	return result, nil
}
func (pcmFixture) Close() error { return nil }

type mediaTestRelay struct {
	rx, tx chan []byte
	done   chan struct{}
	once   sync.Once
}

func mediaPair() (*mediaTestRelay, *mediaTestRelay) {
	a, b := make(chan []byte, 100), make(chan []byte, 100)
	return &mediaTestRelay{rx: a, tx: b, done: make(chan struct{})}, &mediaTestRelay{rx: b, tx: a, done: make(chan struct{})}
}
func (r *mediaTestRelay) Send(p []byte) error {
	select {
	case <-r.done:
		return ErrRelayClosed
	default:
	}
	select {
	case r.tx <- append([]byte{}, p...):
		return nil
	default:
		return ErrRelayBackpressure
	}
}
func (r *mediaTestRelay) Packets() <-chan []byte { return r.rx }
func (r *mediaTestRelay) Done() <-chan struct{}  { return r.done }
func (r *mediaTestRelay) Close() error           { r.once.Do(func() { close(r.done) }); return nil }
func mediaConfigFixture(t *testing.T, video bool) (MediaConfig, MediaConfig, *Call, *Call) {
	t.Helper()
	a, b := types.NewJID("55000001", types.DefaultUserServer), types.NewJID("55000002", types.HiddenUserServer)
	b.Device = 3
	sa := SignalID{Call: "fixture123", Creator: a, Peer: b.ToNonAD()}
	sb := SignalID{Call: "fixture123", Creator: a, Peer: a}
	ka, kb := [32]byte{1, 2, 3}, [32]byte{4, 5, 6}
	ca, e := NewOutgoing(sa, video)
	if e != nil {
		t.Fatal(e)
	}
	cb, e := NewIncoming(sb, video)
	if e != nil {
		t.Fatal(e)
	}
	if e = ca.Transition("offer-sent", sa); e != nil {
		t.Fatal(e)
	}
	if e = ca.Transition("remote-accepted", sa); e != nil {
		t.Fatal(e)
	}
	if e = cb.Transition("local-accepted", sb); e != nil {
		t.Fatal(e)
	}
	pa := MediaConfig{Signal: sa, OwnDevice: a, PeerDevice: b, SendCallKey: ka, ReceiveCallKey: kb, SelfAudio: 11, PeerAudio: 21}
	pb := MediaConfig{Signal: sb, OwnDevice: b, PeerDevice: a, SendCallKey: kb, ReceiveCallKey: ka, SelfAudio: 21, PeerAudio: 11}
	if video {
		pa.SelfVideo = 12
		pa.PeerVideo = 22
		pa.PeerRTX = 23
		pb.SelfVideo = 22
		pb.PeerVideo = 12
		pb.PeerRTX = 13
	}
	return pa, pb, ca, cb
}
func untilMedia(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !cond() {
		select {
		case <-deadline:
			t.Fatal("media timeout")
		case <-tick.C:
		}
	}
}
func TestAcceptedNativeMediaPair(t *testing.T) {
	cfgA, cfgB, callA, callB := mediaConfigFixture(t, true)
	ra, rb := mediaPair()
	sa, e := newMediaSession(context.Background(), callA, ra, cfgA, pcmFixture{})
	if e != nil {
		t.Fatal(e)
	}
	defer sa.Close()
	if callA.Snapshot().State != Connecting {
		t.Fatal("registration alone activated call")
	}
	if _, e = newMediaSession(context.Background(), callA, ra, cfgA, pcmFixture{}); !errors.Is(e, ErrTransition) {
		t.Fatal("duplicate media")
	}
	sb, e := newMediaSession(context.Background(), callB, rb, cfgB, pcmFixture{})
	if e != nil {
		t.Fatal(e)
	}
	defer sb.Close()
	frame := make([]int16, voipAudio.FrameSamples)
	frame[0] = 42
	if e = sa.FeedPCM(frame); e != nil {
		t.Fatal(e)
	}
	untilMedia(t, func() bool { return callA.Snapshot().State == Active && callB.Snapshot().State == Active })
	untilMedia(t, func() bool { p, ok := sb.ReadPCM(); return ok && p[0] == 42 })
	video := append([]byte{0, 0, 0, 1, 0x65}, bytes.Repeat([]byte{0x44}, 1600)...)
	n, e := sa.SendVideo(video, 100000)
	if e != nil || n < 2 {
		t.Fatalf("video: %d %v", n, e)
	}
	select {
	case v := <-sb.Video():
		if !v.KeyFrame || !bytes.Equal(v.Data, video) || v.Timestamp != 9000 {
			t.Fatal("invalid video")
		}
	case <-time.After(time.Second):
		t.Fatal("video absent")
	}
	if e = sb.RequestKeyFrame(); e != nil {
		t.Fatal(e)
	}
	select {
	case <-sa.KeyFrameRequests():
	case <-time.After(time.Second):
		t.Fatal("authenticated PLI missing")
	}
	if e = sa.SetMuted(true); e != nil || !callA.Snapshot().Muted {
		t.Fatal("mute")
	}
	if _, e = sa.SendVideo(video, 100000); !errors.Is(e, ErrVideo) {
		t.Fatal("reused capture timestamp")
	}
	if e = sa.Close(); e != nil {
		t.Fatal(e)
	}
	if callA.Snapshot().State != Ended {
		t.Fatal("call remained active")
	}
	count := sa.Stats().AudioSent
	time.Sleep(90 * time.Millisecond)
	if sa.Stats().AudioSent != count {
		t.Fatal("continued after close")
	}
	if e = sa.FeedPCM(frame); !errors.Is(e, ErrRelayClosed) {
		t.Fatal("accepted stale PCM")
	}
}
func TestMediaAuthenticationAndRTPClock(t *testing.T) {
	cfgA, cfgB, callA, _ := mediaConfigFixture(t, false)
	ra, rb := mediaPair()
	s, e := newMediaSession(context.Background(), callA, ra, cfgA, pcmFixture{})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	peer, _ := mediaDevice(cfgB.OwnDevice)
	own, _ := mediaDevice(cfgA.OwnDevice)
	if own != "55000001:0@s.whatsapp.net" || peer != "55000002:3@lid" {
		t.Fatalf("incorrect key device %s %s", own, peer)
	}
	tx, _ := DeriveDeviceKey(cfgB.SendCallKey, peer)
	rx, _ := DeriveDeviceKey(cfgB.ReceiveCallKey, own)
	crypto, _ := NewSRTP(tx, rx, 4, 4)
	p := func(seq uint16, ssrc uint32, payload []byte) []byte {
		raw, _ := BuildRTPWithExtension(RTPHeader{Sequence: seq, Timestamp: uint32(seq) * 960, SSRC: ssrc, PayloadType: audioPT}, payload, waRTPProfile, nil)
		protected, e := crypto.Protect(raw)
		if e != nil {
			t.Fatal(e)
		}
		return protected
	}
	bad := p(1, 99, []byte{0x2a, 1})
	bad[len(bad)-1] ^= 1
	if e = rb.Send(bad); e != nil {
		t.Fatal(e)
	}
	if e = rb.Send(p(2, 99, []byte{0, 1})); e != nil {
		t.Fatal(e)
	}
	untilMedia(t, func() bool { return s.Stats().Rejected >= 2 })
	if callA.Snapshot().State != Connecting {
		t.Fatal("forged or invalid payload activated")
	}
	valid := p(4, 21, []byte{0x2a, 7})
	if e = rb.Send(valid); e != nil {
		t.Fatal(e)
	}
	untilMedia(t, func() bool { return callA.Snapshot().State == Active })
	if e = rb.Send(valid); e != nil {
		t.Fatal(e)
	}
	if e = rb.Send(p(3, 21, []byte{0x2a, 9})); e != nil {
		t.Fatal(e)
	} // authenticated late frame must not affect decoder
	if e = rb.Send(p(5, 99, []byte{0x2a, 8})); e != nil {
		t.Fatal(e)
	}
	untilMedia(t, func() bool { return s.Stats().Rejected >= 5 })
	if s.Stats().AudioReceived != 1 {
		t.Fatal("replay or wrong stream accepted")
	}
	ch := rb.Packets()
	var last RTPHeader
	for i := 0; i < 2; i++ {
		select {
		case raw := <-ch:
			plain, e := crypto.Unprotect(raw)
			if e != nil {
				t.Fatal(e)
			}
			h, e := ParseRTPHeader(plain)
			if e != nil || h.Size != 16 || binary.BigEndian.Uint16(plain[12:14]) != waRTPProfile || binary.BigEndian.Uint16(plain[14:16]) != 0 {
				t.Fatal("wrong audio extension")
			}
			if i == 0 && !h.Marker {
				t.Fatal("first marker missing")
			}
			if i == 1 && (h.Timestamp-last.Timestamp != 960 || h.Sequence-last.Sequence != 1 || h.Marker) {
				t.Fatal("wrong audio clock")
			}
			last = h
		case <-time.After(time.Second):
			t.Fatal("audio absent")
		}
	}
}
func TestVideoExtensionLayout(t *testing.T) {
	if got := videoExtension(true, true, 0x1234, 0xabcd); !bytes.Equal(got, []byte{0x32, 8, 0x12, 0x34, 0x51, 0, 0, 0x61, 0, 0, 0x91, 0xab, 0xcd, 0, 0, 0}) {
		t.Fatalf("%x", got)
	}
	if got := videoExtension(false, false, 0, 0xabcd); !bytes.Equal(got, []byte{0x30, 0x20, 0x51, 0, 0, 0x61, 0, 0, 0x91, 0xab, 0xcd, 0}) {
		t.Fatalf("%x", got)
	}
}

func TestMediaRequiresAuthenticatedRegistration(t *testing.T) {
	cfgA, cfgB, callA, _ := mediaConfigFixture(t, false)
	raw := fakeRegistrationRelay()
	cfg := registrationFixture()
	relay, err := newRegisteredRelay(context.Background(), raw, cfg, RelayStreams{Self: []uint32{cfgA.SelfAudio}, Peer: []uint32{cfgA.PeerAudio}})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	req := getRequests(t, raw)
	unsigned, _ := EncodeSTUN(STUN{Type: BindingSuccess, Transaction: req[BindingRequest][0]}, nil, false)
	raw.packets <- unsigned
	waitRegistration(t, relay, func(v RegistrationView) bool { return v.Observed })
	if _, err = StartRegisteredMedia(context.Background(), callA, relay, cfgA, pcmFixture{}); !errors.Is(err, ErrMediaNotReady) {
		t.Fatal("unsigned registration enabled media")
	}
	signed, _ := EncodeSTUN(STUN{Type: AllocateSuccess, Transaction: req[AllocateRequest][0]}, cfg.hmacKey, false)
	raw.packets <- signed
	waitRegistration(t, relay, func(v RegistrationView) bool { return v.Authenticated })
	session, err := StartRegisteredMedia(context.Background(), callA, relay, cfgA, pcmFixture{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if callA.Snapshot().State != Connecting {
		t.Fatal("registration alone activated session")
	}
	peer, _ := mediaDevice(cfgB.OwnDevice)
	own, _ := mediaDevice(cfgA.OwnDevice)
	tx, _ := DeriveDeviceKey(cfgB.SendCallKey, peer)
	rx, _ := DeriveDeviceKey(cfgB.ReceiveCallKey, own)
	crypt, _ := NewSRTP(tx, rx, 4, 4)
	p, _ := BuildRTPWithExtension(RTPHeader{Sequence: 1, Timestamp: 960, SSRC: cfgB.SelfAudio, PayloadType: audioPT}, []byte{0x2a, 8}, waRTPProfile, nil)
	encrypted, _ := crypt.Protect(p)
	raw.packets <- encrypted
	untilMedia(t, func() bool { return callA.Snapshot().State == Active })
	session.Close()
	select {
	case <-relay.Done():
	default:
		t.Fatal("relay survived media close")
	}
}

type subscriptionMediaRelay struct {
	*mediaTestRelay
	updates chan RelayStreams
}

func (r *subscriptionMediaRelay) UpdateStreams(s RelayStreams) error {
	v, e := checkedStreams(s)
	if e != nil {
		return e
	}
	select {
	case r.updates <- v:
		return nil
	default:
		return ErrRelayBackpressure
	}
}
func TestAuthenticatedVideoSourceCanChangeWithoutReplayReset(t *testing.T) {
	cfgA, cfgB, callA, _ := mediaConfigFixture(t, true)
	ra, rb := mediaPair()
	registered := &subscriptionMediaRelay{mediaTestRelay: ra, updates: make(chan RelayStreams, 4)}
	s, e := newMediaSession(context.Background(), callA, registered, cfgA, pcmFixture{})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	peer, _ := mediaDevice(cfgB.OwnDevice)
	own, _ := mediaDevice(cfgA.OwnDevice)
	tx, _ := DeriveDeviceKey(cfgB.SendCallKey, peer)
	rx, _ := DeriveDeviceKey(cfgB.ReceiveCallKey, own)
	crypto, _ := NewSRTP(tx, rx, 4, 4)
	packet := func(ssrc uint32, seq uint16, ts uint32, pt uint8, payload []byte) []byte {
		raw, e := BuildRTP(RTPHeader{SSRC: ssrc, Sequence: seq, Timestamp: ts, PayloadType: pt, Marker: true}, payload)
		if e != nil {
			t.Fatal(e)
		}
		out, e := crypto.Protect(raw)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	bad := packet(99, 1, 3000, videoPT, []byte{0x65, 0x42})
	bad[len(bad)-1] ^= 1
	_ = rb.Send(bad)
	untilMedia(t, func() bool { return s.Stats().Rejected > 0 })
	if s.videoTarget.Load() != 0 {
		t.Fatal("unauthenticated SSRC learned")
	}
	select {
	case <-registered.updates:
		t.Fatal("unauthenticated subscription update")
	default:
	}
	// First authenticated but dependent frame must not switch playback.
	_ = rb.Send(packet(99, 2, 6000, videoPT, []byte{0x41, 0x21}))
	select {
	case streams := <-registered.updates:
		if streams.Peer[len(streams.Peer)-1] != 99 {
			t.Fatal("authenticated stream not subscribed")
		}
	case <-time.After(time.Second):
		t.Fatal("subscription update missing")
	}
	time.Sleep(15 * time.Millisecond)
	select {
	case <-s.Video():
		t.Fatal("new source switched on dependent frame")
	default:
	}
	key := packet(99, 3, 9000, videoPT, []byte{0x65, 0x42})
	_ = rb.Send(key)
	select {
	case f := <-s.Video():
		if !f.KeyFrame || s.videoTarget.Load() != 99 {
			t.Fatal("authenticated source did not lock on IDR")
		}
	case <-time.After(time.Second):
		t.Fatal("authenticated source not received")
	}
	// A replay cannot reset SRTP or emit another access unit.
	before := s.Stats().Rejected
	_ = rb.Send(key)
	untilMedia(t, func() bool { return s.Stats().Rejected > before })
	// A genuine newer authenticated sequence may carry a restarted RTP clock.
	_ = rb.Send(packet(99, 4, 1000, videoPT, []byte{0x65, 0x43}))
	select {
	case f := <-s.Video():
		if !f.KeyFrame || f.Timestamp != 1000 {
			t.Fatal("authenticated camera restart not assembled")
		}
	case <-time.After(time.Second):
		t.Fatal("camera restart absent")
	}
	// An unknown RTX SSRC cannot attach to the selected stream.
	before = s.Stats().Rejected
	_ = rb.Send(packet(333, 1, 1000, videoRTX, []byte{0, 4, 0x65, 0x43}))
	untilMedia(t, func() bool { return s.Stats().Rejected > before })
}

func TestVideoSenderReportCompoundAuthenticated(t *testing.T) {
	now := time.Unix(1, 500_000_000)
	p, e := SenderReportSDES(12, 90000, 5, 1200, now, []byte("fixture-cname"))
	if e != nil || ValidateRTCP(p) != nil {
		t.Fatal("compound RTCP invalid", e)
	}
	if p[1] != 200 || p[29] != 202 || binary.BigEndian.Uint32(p[8:12]) != 2208988801 || binary.BigEndian.Uint32(p[12:16]) != 0x80000000 || binary.BigEndian.Uint32(p[16:20]) != 90000 || binary.BigEndian.Uint32(p[20:24]) != 5 || binary.BigEndian.Uint32(p[24:28]) != 1200 || !bytes.Contains(p, []byte("fixture-cname")) {
		t.Fatal("SR/SDES fields")
	}
	var a, b Keying
	a.MasterKey[0] = 1
	b.MasterKey[0] = 2
	send, _ := NewSRTCP(a, b, 4)
	recv, _ := NewSRTCP(b, a, 4)
	wire, e := send.Protect(p)
	if e != nil {
		t.Fatal(e)
	}
	plain, e := recv.Unprotect(wire)
	if e != nil || !bytes.Equal(plain, p) {
		t.Fatal("SRTCP compound roundtrip", e)
	}
	if _, e = recv.Unprotect(wire); !errors.Is(e, ErrReplay) {
		t.Fatal("SRTCP replay not rejected", e)
	}
}

func TestPrepareEndStopsCaptureBeforeSignalingCompletes(t *testing.T) {
	cfgA, cfgB, ca, cb := mediaConfigFixture(t, true)
	ra, rb := mediaPair()
	a, e := newMediaSession(context.Background(), ca, ra, cfgA, pcmFixture{})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	b, e := newMediaSession(context.Background(), cb, rb, cfgB, pcmFixture{})
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	untilMedia(t, func() bool { return ca.Snapshot().State == Active && cb.Snapshot().State == Active })
	a.PrepareEnd()
	count := a.Stats().AudioSent
	if ca.Snapshot().State != Active {
		t.Fatal("local state ended before signaling")
	}
	if e = a.FeedPCM(make([]int16, voipAudio.FrameSamples)); !errors.Is(e, ErrMediaNotReady) {
		t.Fatal("capturing after end")
	}
	if _, e = a.SendVideo([]byte{0, 0, 0, 1, 0x65, 1}, 10000); !errors.Is(e, ErrMediaNotReady) {
		t.Fatal("video after end")
	}
	time.Sleep(100 * time.Millisecond)
	if a.Stats().AudioSent != count {
		t.Fatal("audio sent after local privacy stop")
	}
}
