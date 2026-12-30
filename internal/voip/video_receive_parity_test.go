package voip

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"
)

func TestVideoPlanVerifiedCompanionSubscription(t *testing.T) {
	own := types.NewJID("55000001", types.DefaultUserServer)
	peer := types.NewJID("55000002", types.HiddenUserServer)
	peer.Device = 3
	signal := SignalID{Call: "fixture123", Creator: own, Peer: peer.ToNonAD()}
	cfg, _, err := PlanMedia(signal, own, peer, types.JID{}, [32]byte{1}, [32]byte{2}, true)
	if err != nil {
		t.Fatal(err)
	}
	companion := peer
	companion.Device = 0
	foreign := types.NewJID("55000008", types.HiddenUserServer)
	alias := types.NewJID("55000003", types.DefaultUserServer)
	alias.Device = 3
	c, streams, err := WithVerifiedVideoPeers(cfg, []VerifiedVideoPeer{{Device: foreign}, {Device: companion}, {Device: alias, Alias: peer.ToNonAD()}, {Device: companion}})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.PeerVideoCandidates) != 3 || streams.Peer[0] != cfg.PeerAudio || len(streams.Peer) > 16 || c.SendCallKey != cfg.SendCallKey || c.ReceiveCallKey != cfg.ReceiveCallKey {
		t.Fatal("wrong bounded plan")
	}
	for _, d := range []types.JID{peer, companion, alias} {
		p, _ := DeriveStreamSSRC(signal.Call, d, 2)
		r, _ := DeriveStreamSSRC(signal.Call, d, 3)
		if c.PeerRTXPrimary[r] != p {
			t.Fatal("missing corresponding primary/RTX pair")
		}
	}
	p, _ := DeriveStreamSSRC(signal.Call, foreign, 2)
	for _, v := range streams.Peer {
		if v == p {
			t.Fatal("unverified foreign account subscribed")
		}
	}
}

func TestSeparateParameterSetsRequireMatchingIDR(t *testing.T) {
	sps := []byte{0x67, 0x42, 0, 0x1f, 0x80} // SPS ID 0
	pps := []byte{0x68, 0xc0}                // PPS ID 0 uses SPS 0
	idr := []byte{0x65, 0xb8}                // first_mb=0 slice_type=2 PPS ID 0
	var a H264Receiver
	_ = pushSingle(t, &a, sps, 100, true, 1)
	_ = pushSingle(t, &a, pps, 200, true, 2)
	f := pushSingle(t, &a, idr, 300, true, 3)
	if f == nil || !f.KeyFrame {
		t.Fatal("IDR absent")
	}
	want := append(append(append(append(append(append([]byte{}, startCode...), sps...), startCode...), pps...), startCode...), idr...)
	if !bytes.Equal(f.Data, want) {
		t.Fatal("matching parameter sets lost")
	}
	var b H264Receiver
	f = pushSingle(t, &b, idr, 100, true, 1)
	if f == nil || !bytes.Equal(f.Data, append(append([]byte{}, startCode...), idr...)) {
		t.Fatal("cross-stream cache")
	}
	var c H264Receiver
	_ = pushSingle(t, &c, sps, 100, true, 1)
	_ = pushSingle(t, &c, pps, 200, true, 2)
	// same slice header but PPS ID 1 (ue code 010)
	wrong := []byte{0x65, 0xb4}
	f = pushSingle(t, &c, wrong, 300, true, 3)
	if f == nil || !bytes.Equal(f.Data, append(append([]byte{}, startCode...), wrong...)) {
		t.Fatal("mismatched parameter set prepended")
	}
}

func TestAuthenticatedCompanionRTXAndParameterSetsReachGateway(t *testing.T) {
	cfgA, cfgB, callA, _ := mediaConfigFixture(t, true)
	// Full peer subscription: alternate primary was already subscribed. RTX
	// uses its own SSRC, never the accepted signaling identity.
	cfgA.PeerVideoCandidates = []uint32{22, 42}
	cfgA.PeerRTXPrimary = map[uint32]uint32{23: 22, 43: 42}
	cfgA.Streams = RelayStreams{Self: []uint32{11, 12}, Peer: []uint32{21, 22, 23, 42, 43, 44, 45, 46, 47, 48, 49, 50, 51, 52, 53, 54}}
	ra, rb := mediaPair()
	session, err := newMediaSession(context.Background(), callA, ra, cfgA, pcmFixture{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	peer, _ := mediaDevice(cfgB.OwnDevice)
	own, _ := mediaDevice(cfgB.PeerDevice)
	tx, _ := DeriveDeviceKey(cfgB.SendCallKey, peer)
	rx, _ := DeriveDeviceKey(cfgB.ReceiveCallKey, own)
	crypto, _ := NewSRTP(tx, rx, 4, 4)
	send := func(seq uint16, ts, ssrc uint32, pt uint8, payload []byte, corrupt bool) {
		t.Helper()
		raw, e := BuildRTP(RTPHeader{Sequence: seq, Timestamp: ts, SSRC: ssrc, PayloadType: pt, Marker: true}, payload)
		if e != nil {
			t.Fatal(e)
		}
		enc, e := crypto.Protect(raw)
		if e != nil {
			t.Fatal(e)
		}
		if corrupt {
			enc[len(enc)-1] ^= 1
		}
		if e = rb.Send(enc); e != nil {
			t.Fatal(e)
		}
	}
	send(1, 100, 42, videoPT, []byte{0x67, 0x42, 0, 0x1f, 0x80}, false)
	send(2, 200, 42, videoPT, []byte{0x68, 0xc0}, false)
	rtx := make([]byte, 4)
	binary.BigEndian.PutUint16(rtx, 3)
	copy(rtx[2:], []byte{0x65, 0xb8})
	send(1, 300, 43, videoRTX, rtx, true)
	untilMedia(t, func() bool { return session.Stats().VideoAuthFailed == 1 })
	select {
	case <-session.Video():
		t.Fatal("forged frame delivered")
	default:
	}
	send(2, 300, 43, videoRTX, rtx, false)
	select {
	case f := <-session.Video():
		expected := []byte{0, 0, 0, 1, 0x67, 0x42, 0, 0x1f, 0x80, 0, 0, 0, 1, 0x68, 0xc0, 0, 0, 0, 1, 0x65, 0xb8}
		if !f.KeyFrame || !bytes.Equal(f.Data, expected) {
			t.Fatal("RTX frame/config mismatch")
		}
	case <-time.After(time.Second):
		t.Fatal("verified alternate RTX frame absent")
	}
	if st := session.Stats(); st.VideoRTP != 4 || st.VideoAuthenticated != 3 || st.VideoAuthFailed != 1 || st.VideoFramesQueued != 1 || st.VideoRTX != 2 {
		t.Fatalf("stage counters: %+v", st)
	}
}

func TestAuthenticatedMarkerlessPictureReachesMediaQueue(t *testing.T) {
	cfgA, cfgB, callA, _ := mediaConfigFixture(t, true)
	ra, rb := mediaPair()
	session, err := newMediaSession(context.Background(), callA, ra, cfgA, pcmFixture{})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	peer, _ := mediaDevice(cfgB.OwnDevice)
	own, _ := mediaDevice(cfgB.PeerDevice)
	tx, _ := DeriveDeviceKey(cfgB.SendCallKey, peer)
	rx, _ := DeriveDeviceKey(cfgB.ReceiveCallKey, own)
	crypto, _ := NewSRTP(tx, rx, 4, 4)
	send := func(seq uint16, ts uint32, marker bool, payload []byte) {
		t.Helper()
		raw, e := BuildRTP(RTPHeader{Sequence: seq, Timestamp: ts, SSRC: cfgA.PeerVideo, PayloadType: videoPT, Marker: marker}, payload)
		if e != nil {
			t.Fatal(e)
		}
		enc, e := crypto.Protect(raw)
		if e != nil {
			t.Fatal(e)
		}
		if e = rb.Send(enc); e != nil {
			t.Fatal(e)
		}
	}
	send(1, 100, false, []byte{0x65, 0xb8})
	untilMedia(t, func() bool { return session.Stats().VideoAuthenticated == 1 })
	select {
	case <-session.Video():
		t.Fatal("premature output")
	default:
	}
	send(2, 200, true, []byte{0x41, 0xe0})
	for i, ts := range []uint32{100, 200} {
		select {
		case f := <-session.Video():
			if f.Timestamp != ts || f.KeyFrame != (i == 0) || f.TimestampBoundary != (i == 0) {
				t.Fatalf("frame %+v", f)
			}
		case <-time.After(time.Second):
			t.Fatal("picture missing")
		}
	}
	if s := session.Stats(); s.VideoTimestampFrames != 1 || s.VideoFramesQueued != 2 {
		t.Fatalf("stats %+v", s)
	}
}
