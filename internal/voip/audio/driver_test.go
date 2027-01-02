package audio

import (
	"errors"
	"testing"
)

func TestBoundedPCMQueue(t *testing.T) {
	q, e := NewPCMQueue(2)
	if e != nil {
		t.Fatal(e)
	}
	frame := make([]int16, FrameSamples)
	frame[10] = 1234
	if e = q.Write(frame); e != nil {
		t.Fatal(e)
	}
	if e = q.Write(frame); e != nil {
		t.Fatal(e)
	}
	if e = q.Write(frame); !errors.Is(e, ErrBackpressure) {
		t.Fatal("unbounded queue")
	}
	out, ok := q.ReadFrame()
	if !ok || out[10] != 1234 {
		t.Fatal("frame mismatch")
	}
	if q.BufferedMs() != 60 {
		t.Fatal(q.BufferedMs())
	}
	q.Clear()
	if _, ok = q.ReadFrame(); ok {
		t.Fatal("stale call data")
	}
}
