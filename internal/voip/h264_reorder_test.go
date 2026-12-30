package voip

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
	"time"
)

func TestH264ReorderRecoversFUWithNormalizedRTX(t *testing.T) {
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
	n := []byte{0x65, 0xb8, 11, 12, 13, 14, 15, 16, 17, 18}
	ps, err := PacketizeH264(n, 6)
	if err != nil || len(ps) != 3 {
		t.Fatalf("fixture %v %d", err, len(ps))
	}
	packet := func(seq uint16, ssrc uint32, pt uint8, p []byte, marker bool) []byte {
		raw, e := BuildRTP(RTPHeader{Sequence: seq, Timestamp: 9000, SSRC: ssrc, PayloadType: pt, Marker: marker}, p)
		if e != nil {
			t.Fatal(e)
		}
		enc, e := crypto.Protect(raw)
		if e != nil {
			t.Fatal(e)
		}
		return enc
	}
	first := packet(120, 22, videoPT, ps[0], false)
	last := packet(122, 22, videoPT, ps[2], true)
	rtx := make([]byte, len(ps[1])+2)
	binary.BigEndian.PutUint16(rtx, 121)
	copy(rtx[2:], ps[1])
	repair := packet(401, 23, videoRTX, rtx, false)
	for _, p := range [][]byte{first, last, repair} {
		if e := rb.Send(p); e != nil {
			t.Fatal(e)
		}
	}
	select {
	case f := <-session.Video():
		if !f.KeyFrame || !bytes.Equal(f.Data, append(append([]byte{}, startCode...), n...)) {
			t.Fatal("reassembly mismatch")
		}
	case <-time.After(time.Second):
		t.Fatal("authenticated RTX did not repair the gap")
	}
	st := session.Stats()
	if st.VideoAuthenticated != 3 || st.VideoRTX != 1 || st.VideoReorderBuffered == 0 || st.VideoAuthFailed != 0 {
		t.Fatalf("unexpected counters %+v", st)
	}
}

func TestH264ReorderExpiresIncompleteThenRecoversAUDPrefixedIDR(t *testing.T) {
	var r H264Receiver
	now := time.Unix(100, 0)
	ps, _ := PacketizeH264([]byte{0x65, 0xb8, 1, 2, 3, 4, 5, 6, 7, 8}, 6)
	if f := r.PushOrdered(ps[0], 100, false, 1, now); len(f) != 0 {
		t.Fatal("partial frame")
	}
	if f := r.PushOrdered(ps[2], 100, true, 3, now); len(f) != 0 {
		t.Fatal("early suffix")
	}
	if f := r.FlushReorder(now.Add(h264ReorderWait + time.Millisecond)); len(f) != 0 {
		t.Fatal("incomplete suffix")
	}
	if r.stats.ReorderExpired != 1 || r.stats.Gaps != 1 || r.stats.Damaged == 0 {
		t.Fatalf("diagnostics %+v", r.stats)
	}
	// The next timestamp starts with an AUD, not an IDR NAL. A missing
	// packet in the prior timestamp cannot prevent collecting the new IDR.
	now = now.Add(2 * h264ReorderWait)
	if f := r.PushOrdered([]byte{0x09, 0xf0}, 200, false, 5, now); len(f) != 0 {
		t.Fatal("early AUD")
	}
	if f := r.PushOrdered([]byte{0x65, 0xb8}, 200, true, 6, now); len(f) != 0 {
		t.Fatal("early IDR")
	}
	f := r.FlushReorder(now.Add(h264ReorderWait + time.Millisecond))
	if len(f) != 1 || !f[0].KeyFrame || !f[0].Discontinuity || f[0].Timestamp != 200 {
		t.Fatalf("recovery %+v", f)
	}
}

func TestH264ReorderWrapAndFarGapBound(t *testing.T) {
	var r H264Receiver
	now := time.Unix(100, 0)
	ps, _ := PacketizeH264([]byte{0x65, 0xb8, 1, 2, 3, 4, 5, 6, 7, 8}, 6)
	_ = r.PushOrdered(ps[0], 100, false, 65535, now)
	_ = r.PushOrdered(ps[2], 100, true, 1, now)
	f := r.PushOrdered(ps[1], 100, false, 0, now)
	if len(f) != 1 || !f[0].KeyFrame || r.reorderBytes != 0 {
		t.Fatal("wrap reorder")
	}
	f = r.PushOrdered([]byte{0x65, 0xb8}, 200, true, 1000, now)
	if len(f) != 1 || !f[0].KeyFrame || len(r.reorder) != 0 {
		t.Fatal("far gap must terminate without retaining unbounded packets")
	}
}

func TestVideoReceiveQueueDropsUntilIDRAndPinsHealthyPrimary(t *testing.T) {
	cfg, _, call, _ := mediaConfigFixture(t, true)
	s := &MediaSession{call: call, id: cfg.Signal, ctx: context.Background(), video: make(chan VideoFrame, 2)}
	now := time.Unix(100, 0)
	frame := func(ts uint32, key bool) *VideoFrame {
		return &VideoFrame{Timestamp: ts, Data: []byte{0, 0, 0, 1, 0x65, 0xb8}, KeyFrame: key}
	}
	s.acceptVideoFrames(22, []*VideoFrame{frame(1, true), frame(2, false), frame(3, false)}, now)
	if len(s.video) != 0 || !s.videoQueueNeedsIDR || s.videoQueueDrops.Load() == 0 {
		t.Fatal("queue continuity not gated after loss")
	}
	s.acceptVideoFrames(22, []*VideoFrame{frame(4, false)}, now)
	if len(s.video) != 0 {
		t.Fatal("dependent frame after queue loss")
	}
	s.acceptVideoFrames(22, []*VideoFrame{frame(5, true)}, now)
	if len(s.video) != 1 {
		t.Fatal("fresh keyframe not queued")
	}
	if f := <-s.video; !f.Discontinuity || !f.KeyFrame {
		t.Fatal("recovery marker missing")
	}
	s.acceptVideoFrames(42, []*VideoFrame{frame(6, true)}, now.Add(100*time.Millisecond))
	if len(s.video) != 0 || s.videoTarget.Load() != 22 {
		t.Fatal("flapped to alternate active stream")
	}
	s.acceptVideoFrames(42, []*VideoFrame{frame(7, true)}, now.Add(time.Second))
	if len(s.video) != 1 || s.videoTarget.Load() != 42 {
		t.Fatal("alternate IDR failed to replace stale stream")
	}
	if f := <-s.video; !f.StreamChanged || !f.Discontinuity {
		t.Fatal("receiver stream reset missing")
	}
}
