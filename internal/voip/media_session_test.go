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
