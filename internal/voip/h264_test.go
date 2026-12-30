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
		f = r.Push(p, 9000, i == len(packets)-1, uint16(65534+i))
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
	if f := r.Push(ps[0], 100, false, 1); f != nil {
		t.Fatal("partial")
	}
	if f := r.Push(ps[len(ps)-1], 100, true, uint16(len(ps))); f != nil {
		t.Fatal("suffix emitted")
	}
	if f := r.Push([]byte{0x65, 99}, 200, true, uint16(len(ps)+1)); f == nil || !f.KeyFrame {
		t.Fatal("next complete frame lost")
	}
}
func TestH264MalformedAggregateAndBounds(t *testing.T) {
	var r H264Receiver
	if f := r.Push([]byte{24, 0, 2, 0x67, 1, 0, 9, 0x65}, 100, true, 1); f != nil {
		t.Fatal("truncated aggregate")
	}
	if _, e := PacketizeWhatsAppH264(make([]byte, maxAccessUnit+1), 800); e == nil {
		t.Fatal("oversized frame")
	}
}

func TestH264NewIDRRecoversAfterPreviousTimestampGap(t *testing.T) {
	var r H264Receiver
	if f := r.Push([]byte{0x65, 1}, 100, true, 1); f == nil {
		t.Fatal("initial IDR")
	}
	if f := r.Push([]byte{0x41, 2}, 200, true, 4); f != nil {
		t.Fatal("dependent frame after gap")
	}
	if f := r.Push([]byte{0x65, 3}, 300, true, 7); f == nil || !f.KeyFrame {
		t.Fatal("new IDR after previous gap")
	}
}
