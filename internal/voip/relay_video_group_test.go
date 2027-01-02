package voip

import (
	"bytes"
	"context"
	"net/netip"
	"testing"
	"time"
)

func TestVideoSecondaryRelayDeliversAuthenticatedMediaWithoutChangingPrimary(t *testing.T) {
	cfgA, cfgB, callA, _ := mediaConfigFixture(t, true)
	streams := RelayStreams{Self: []uint32{cfgA.SelfAudio, cfgA.SelfVideo}, Peer: []uint32{cfgA.PeerAudio, cfgA.PeerVideo, cfgA.PeerRTX}}
	cfgA.Streams = streams
	candidate := func(ip string, fna bool) RelayCandidate {
		return RelayCandidate{Address: netip.MustParseAddrPort(ip + ":3480"), FNA: fna, token: "fixture-auth", rawToken: []byte("fixture-token"), key: "fixture-key-for-test-only-123"}
	}
	ack := RelayAck{Candidates: []RelayCandidate{candidate("8.8.8.8", true), candidate("1.1.1.1", false), candidate("9.9.9.9", false)}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	letSecondary := make(chan struct{})
	first, second, unsigned := fakeRegistrationRelay(), fakeRegistrationRelay(), fakeRegistrationRelay()
	relay, err := dialVideoRegisteredRelays(ctx, ack, streams, nil, func(c context.Context, x RelayCandidate, _ RelayAck, s RelayStreams) (*RegisteredRelay, error) {
		raw := first
		if x.Address.Addr().String() == "1.1.1.1" {
			select {
			case <-letSecondary:
			case <-c.Done():
				return nil, c.Err()
			}
			raw = second
		}
		if x.Address.Addr().String() == "9.9.9.9" {
			raw = unsigned
		}
		config := registrationFixture()
		r, e := newRegisteredRelay(c, raw, config, s)
		if e != nil {
			return nil, e
		}
		go func() {
			// Respond to the actual generated Allocate transaction with valid MI.
			for {
				select {
				case <-c.Done():
					return
				case p := <-raw.sends:
					if len(p) < 20 || uint16(p[0])<<8|uint16(p[1]) != AllocateRequest {
						continue
					}
					var tx Transaction
					copy(tx[:], p[8:20])
					key := config.hmacKey
					if raw == unsigned {
						key = nil
					}
					reply, _ := EncodeSTUN(STUN{Type: AllocateSuccess, Transaction: tx}, key, false)
					raw.packets <- reply
					return
				}
			}
		}()
		return r, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	group, ok := relay.(*videoRelayGroup)
	if !ok || len(group.liveRoutes()) != 1 {
		t.Fatal("first route was not retained")
	}
	close(letSecondary)
	untilMedia(t, func() bool { return len(group.liveRoutes()) == 2 })
	session, err := StartRegisteredMedia(ctx, callA, relay, cfgA, pcmFixture{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	peer, _ := mediaDevice(cfgB.OwnDevice)
	own, _ := mediaDevice(cfgB.PeerDevice)
	tx, _ := DeriveDeviceKey(cfgB.SendCallKey, peer)
	rx, _ := DeriveDeviceKey(cfgB.ReceiveCallKey, own)
	crypt, _ := NewSRTP(tx, rx, 4, 4)
	makePacket := func(ssrc uint32, pt uint8, seq uint16, ts uint32, p []byte) []byte {
		raw, e := BuildRTP(RTPHeader{Sequence: seq, Timestamp: ts, SSRC: ssrc, PayloadType: pt, Marker: true}, p)
		if e != nil {
			t.Fatal(e)
		}
		enc, e := crypt.Protect(raw)
		if e != nil {
			t.Fatal(e)
		}
		return enc
	}
	// Audio authenticates and activates through first registration exactly as
	// before. The second route is not necessary for transmitting audio.
	first.packets <- makePacket(cfgA.PeerAudio, audioPT, 1, 100, []byte{0x2a, 1})
	untilMedia(t, func() bool { return callA.Snapshot().State == Active })
	// A forged "registered" relay's unsigned response never admits its media,
	// despite the payload being encrypted with the call's fixture SRTP key.
	badRoute := makePacket(cfgA.PeerVideo, videoPT, 1, 100, []byte{0x65, 0xb8})
	unsigned.packets <- badRoute
	select {
	case <-session.Video():
		t.Fatal("unsigned registration delivered media")
	case <-time.After(80 * time.Millisecond):
	}
	// Phone -> API picture arrives only on the later verified relay.
	video := makePacket(cfgA.PeerVideo, videoPT, 2, 200, []byte{0x65, 0xb8})
	second.packets <- video
	select {
	case f := <-session.Video():
		if !f.KeyFrame || !bytes.Equal(f.Data, []byte{0, 0, 0, 1, 0x65, 0xb8}) {
			t.Fatal("alternate video payload")
		}
	case <-time.After(time.Second):
		t.Fatal("later relay video discarded")
	}
	first.packets <- video
	untilMedia(t, func() bool { return session.Stats().VideoReplay == 1 })
	if session.Stats().VideoAuthFailed != 0 {
		t.Fatal("duplicate misclassified as SRTP authentication failure")
	}
	select {
	case <-session.Video():
		t.Fatal("duplicate encrypted packet delivered across routes")
	default:
	}
	// Ordinary RTP unchanged: only first live route receives outgoing video.
	a := []byte{0x80, 97, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1}
	if err = group.Send(a); err != nil {
		t.Fatal(err)
	}
	expect := func(raw *relayFixture, p []byte, should bool) {
		t.Helper()
		deadline := time.After(150 * time.Millisecond)
		for {
			select {
			case item := <-raw.sends:
				if bytes.Equal(item, p) {
					if !should {
						t.Fatal("unexpected duplicate outbound RTP")
					}
					return
				}
			case <-deadline:
				if should {
					t.Fatal("missing packet")
				}
				return
			}
		}
	}
	expect(first, a, true)
	expect(second, a, false)
	rtcp := []byte{0x81, 206, 0, 2, 0, 0, 0, 1, 0, 0, 0, 2}
	if err = group.Send(rtcp); err != nil {
		t.Fatal(err)
	}
	expect(first, rtcp, true)
	expect(second, rtcp, true)
	// If initial relay closes, the registered secondary remains available.
	_ = first.Close()
	untilMedia(t, func() bool { return len(group.liveRoutes()) == 1 })
	select {
	case <-group.Done():
		t.Fatal("video group closed healthy secondary")
	default:
	}
}

func TestVideoRelayCandidateEffectiveDedupAndBudget(t *testing.T) {
	c := func(addr string, fna bool, authID string) RelayCandidate {
		return RelayCandidate{Address: netip.MustParseAddrPort(addr), FNA: fna, authTokenID: authID, token: "fixture-auth", rawToken: []byte("fixture-token"), key: "fixture-key-for-test-only-123"}
	}
	a := RelayAck{Candidates: []RelayCandidate{
		c("1.1.1.1:3480", false, "a"), c("1.1.1.1:3481", false, "a"), c("1.1.1.1:3482", false, "b"),
		c("8.8.8.8:3480", false, "a"), c("9.9.9.9:3480", false, "a"),
		c("1.1.1.1:3480", true, "a"), c("1.1.1.1:3481", true, "a"), c("8.8.8.8:3480", true, "a"), c("9.9.9.9:3480", true, "a"),
	}}
	got := usableVideoRelayIndices(a)
	want := []int{0, 2, 3, 5, 7}
	if len(got) != len(want) {
		t.Fatalf("budget/dedup %v", got)
	}
	for i, x := range got {
		if x != want[i] {
			t.Fatalf("dedup lost distinct authenticated route %v", got)
		}
	}
}
