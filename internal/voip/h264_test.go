package voip

import (
	"bytes"
	"testing"
)

func TestWhatsAppH264AccessUnit(t *testing.T) {
	au := []byte{0, 0, 0, 1, 9, 1, 0, 0, 1, 0x67, 2, 3, 0, 0, 1, 0x68, 4, 0, 0, 1, 0x65, 5, 6, 7, 8, 9, 10}
	expected := []byte{0, 0, 0, 1, 0x67, 2, 3, 0, 0, 0, 1, 0x68, 4, 0, 0, 0, 1, 0x65, 5, 6, 7, 8, 9, 10}
	packets, e := PacketizeWhatsAppH264(au, 8)
	if e != nil || len(packets) < 2 {
		t.Fatal(e, len(packets))
	}
	var r H264Receiver
	var f *VideoFrame
	for i, p := range packets {
		f = pushSingle(t, &r, p, 9000, i == len(packets)-1, uint16(65534+i))
	}
	if f == nil || !f.KeyFrame || !bytes.Equal(f.Data, expected) {
		t.Fatalf("frame mismatch %v", f)
	}
}
func TestH264LossNeverEmitsSuffix(t *testing.T) {
	n := []byte{0x65, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	ps, e := PacketizeH264(n, 5)
	if e != nil || len(ps) < 3 {
		t.Fatal(e)
	}
	var r H264Receiver
	if f := pushSingle(t, &r, ps[0], 100, false, 1); f != nil {
		t.Fatal("partial")
	}
	if f := pushSingle(t, &r, ps[len(ps)-1], 100, true, uint16(len(ps))); f != nil {
		t.Fatal("suffix emitted")
	}
	if f := pushSingle(t, &r, []byte{0x65, 99}, 200, true, uint16(len(ps)+1)); f == nil || !f.KeyFrame {
		t.Fatal("next complete frame lost")
	}
}
func TestH264MalformedAggregateAndBounds(t *testing.T) {
	var r H264Receiver
	if f := pushSingle(t, &r, []byte{24, 0, 2, 0x67, 1, 0, 9, 0x65}, 100, true, 1); f != nil {
		t.Fatal("truncated aggregate")
	}
	if _, e := PacketizeWhatsAppH264(make([]byte, maxAccessUnit+1), 800); e == nil {
		t.Fatal("oversized frame")
	}
}

func TestH264NewIDRRecoversAfterPreviousTimestampGap(t *testing.T) {
	var r H264Receiver
	if f := pushSingle(t, &r, []byte{0x65, 1}, 100, true, 1); f == nil {
		t.Fatal("initial IDR")
	}
	if f := pushSingle(t, &r, []byte{0x41, 2}, 200, true, 4); f != nil {
		t.Fatal("dependent frame after gap")
	}
	if f := pushSingle(t, &r, []byte{0x65, 3}, 300, true, 7); f == nil || !f.KeyFrame {
		t.Fatal("new IDR after previous gap")
	}
}

func pushSingle(t *testing.T, r *H264Receiver, p []byte, ts uint32, marker bool, seq uint16) *VideoFrame {
	t.Helper()
	frames := r.Push(p, ts, marker, seq)
	if len(frames) > 1 {
		t.Fatal("unexpected multiple frames")
	}
	if len(frames) == 0 {
		return nil
	}
	return frames[0]
}

func TestH264ContiguousTimestampBoundaryParity(t *testing.T) {
	var r H264Receiver
	if f := r.Push([]byte{0x65, 0xb8}, 100, false, 65535); len(f) != 0 {
		t.Fatal("early frame")
	}
	frames := r.Push([]byte{0x41, 0xe0}, 200, true, 0)
	if len(frames) != 2 || !frames[0].KeyFrame || !frames[0].TimestampBoundary || frames[0].Timestamp != 100 || frames[1].Timestamp != 200 || frames[1].TimestampBoundary {
		t.Fatalf("frames: %+v", frames)
	}
}
func TestH264TimestampBoundaryNeverFlushesIncompleteOrLost(t *testing.T) {
	for _, c := range []struct {
		name    string
		first   []byte
		nextSeq uint16
	}{
		{"incomplete FU-A", []byte{0x7c, 0x85, 0xb8}, 2},
		{"sequence gap", []byte{0x65, 0xb8}, 3},
		{"invalid aggregate", []byte{24, 0, 7, 0x65}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			var r H264Receiver
			_ = r.Push(c.first, 100, false, 1)
			frames := r.Push([]byte{0x65, 0xb8}, 200, true, c.nextSeq)
			if len(frames) != 1 || frames[0].Timestamp != 200 || frames[0].TimestampBoundary {
				t.Fatalf("invalid previous frame emitted: %+v", frames)
			}
		})
	}
}

func TestMarkerlessPackedFUADeliveredAtNextTimestamp(t *testing.T) {
	au := []byte{0, 0, 0, 1, 0x67, 0x42, 0, 0x1f, 0x80, 0, 0, 0, 1, 0x68, 0xc0, 0, 0, 0, 1, 0x65, 0xb8, 0x12, 0x34, 0x56}
	packets, err := PacketizeWhatsAppH264(au, 8)
	if err != nil || len(packets) < 2 {
		t.Fatal(err)
	}
	var r H264Receiver
	for i, p := range packets {
		if f := r.Push(p, 9000, false, uint16(i+1)); len(f) != 0 {
			t.Fatal("premature frame")
		}
	}
	frames := r.Push([]byte{0x41, 0xe0}, 12000, false, uint16(len(packets)+1))
	if len(frames) != 1 || !frames[0].KeyFrame || !frames[0].TimestampBoundary || !bytes.Equal(frames[0].Data, au) {
		t.Fatalf("packed frame lost: %+v", frames)
	}
}
