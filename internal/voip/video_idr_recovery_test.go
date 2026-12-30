package voip

import (
	"context"
	"encoding/binary"
	"testing"
	"time"
)

func TestLearnedPrimaryStillReceivesPLIWhenAnotherStreamArrives(t *testing.T) {
	cfgA, cfgB, callA, _ := mediaConfigFixture(t, true)
	ra, rb := mediaPair()
	session, e := newMediaSession(context.Background(), callA, ra, cfgA, pcmFixture{})
	if e != nil {
		t.Fatal(e)
	}
	defer session.Close()
	peer, _ := mediaDevice(cfgB.OwnDevice)
	own, _ := mediaDevice(cfgB.PeerDevice)
	tx, _ := DeriveDeviceKey(cfgB.SendCallKey, peer)
	rx, _ := DeriveDeviceKey(cfgB.ReceiveCallKey, own)
	crypt, _ := NewSRTP(tx, rx, 4, 4)
	feedback, _ := NewSRTCP(tx, rx, 4)
	send := func(id uint32, pt uint8, seq uint16, ts uint32, marker bool, p []byte) {
		t.Helper()
		raw, e := BuildRTP(RTPHeader{SSRC: id, PayloadType: pt, Sequence: seq, Timestamp: ts, Marker: marker}, p)
		if e != nil {
			t.Fatal(e)
		}
		enc, e := crypt.Protect(raw)
		if e != nil {
			t.Fatal(e)
		}
		if e = rb.Send(enc); e != nil {
			t.Fatal(e)
		}
	}
	send(42, videoPT, 1, 100, false, []byte{0x41, 0xe0})
	send(43, videoPT, 1, 100, false, []byte{0x41, 0xe0})
	send(cfgA.PeerAudio, audioPT, 1, 100, true, []byte{0x2a, 1})
	untilMedia(t, func() bool { return callA.Snapshot().State == Active })
	if e = session.RequestKeyFrame(); e != nil {
		t.Fatal(e)
	}
	targets := map[uint32]bool{}
	deadline := time.After(300 * time.Millisecond)
	for !targets[42] || !targets[43] {
		select {
		case p := <-rb.Packets():
			if len(p) < 2 || p[1] != 206 {
				continue
			}
			data, e := feedback.Unprotect(p)
			if e != nil {
				t.Fatal(e)
			}
			if len(data) == 12 {
				targets[binary.BigEndian.Uint32(data[8:12])] = true
			}
		case <-deadline:
			t.Fatal("first authenticated primary omitted from PLI; starvation")
		}
	}
	// A simulated smartphone returns a complete IDR only in response to its PLI.
	send(42, videoPT, 2, 200, true, []byte{0x65, 0xb8})
	select {
	case f := <-session.Video():
		if !f.KeyFrame || f.Timestamp != 200 {
			t.Fatal("wrong IDR")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("targeted primary IDR not delivered")
	}
}

func TestVideoFeedbackTargetBudgetPrefersObservedPrimary(t *testing.T) {
	s := &MediaSession{peerVideo: 22, peerVideoCandidates: []uint32{22, 23, 24, 25, 26, 27, 28}}
	for id := uint32(40); id < 50; id++ {
		s.rememberVideoFeedbackTarget(id)
	}
	targets := s.videoFeedbackTargetList(0, time.Now())
	if len(targets) != 8 {
		t.Fatal("feedback recovery exceeds receiver budget")
	}
	for i, id := range targets {
		if id != uint32(40+i) {
			t.Fatal("observed primary displaced by derived candidate")
		}
	}
	now := time.Now()
	s.videoLastFrameAt.Store(now.UnixNano())
	if healthy := s.videoFeedbackTargetList(40, now); len(healthy) != 1 || healthy[0] != 40 {
		t.Fatal("healthy primary should be sole target")
	}
}
func TestH264DiagnosticReasonsWithoutPayload(t *testing.T) {
	var r H264Receiver
	r.Push([]byte{0x7c, 0x85, 0xb8}, 100, true, 1) // marker closes unfinished FU
	r.Push([]byte{0x7c, 0x45, 0x11}, 200, true, 2) // continuation without start
	r.Push([]byte{24, 0, 9, 0x65}, 300, true, 3)   // truncated STAP-A
	if r.stats.IncompleteFU != 1 || r.stats.FragmentMismatch != 1 || r.stats.MalformedNAL != 1 || r.stats.Keyframes != 0 || r.stats.Damaged != 3 {
		t.Fatalf("unexpected counters %+v", r.stats)
	}
	// Packed SPS/PPS/IDR is normal WhatsApp FU-A; no marker required when the
	// contiguous following timestamp closes the completed access unit.
	au := []byte{0, 0, 0, 1, 0x67, 0x42, 0, 0x1f, 0x80, 0, 0, 0, 1, 0x68, 0xc0, 0, 0, 0, 1, 0x65, 0xb8, 0x13, 0x42}
	packets, e := PacketizeWhatsAppH264(au, 8)
	if e != nil {
		t.Fatal(e)
	}
	for i, p := range packets {
		if f := r.PushOrdered(p, 400, false, uint16(4+i), time.Now()); len(f) != 0 {
			t.Fatal("partial access unit")
		}
	}
	f := r.PushOrdered([]byte{0x41, 0xe0}, 500, false, uint16(4+len(packets)), time.Now())
	if len(f) != 1 || !f[0].KeyFrame || !f[0].TimestampBoundary || r.stats.Keyframes != 1 {
		t.Fatalf("packed markerless GOP not recovered %+v", r.stats)
	}
}
