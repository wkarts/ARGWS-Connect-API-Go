//go:build mlow && cgo

package audio

import (
	"errors"
	"math"
	"testing"
)

func TestNativeMLowRoundtripPLC(t *testing.T) {
	c, e := NewCodec(Options{Bitrate: 25000, Complexity: 9})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	pcm := make([]int16, FrameSamples)
	for i := range pcm {
		pcm[i] = int16(math.Sin(2*math.Pi*200*float64(i)/SampleRate) * 1500)
	}
	packet, e := c.Encode(pcm)
	if e != nil || len(packet) == 0 {
		t.Fatal("MLow encode", e)
	}
	out, e := c.Decode(packet)
	if e != nil || len(out) != FrameSamples {
		t.Fatal("MLow decode", len(out), e)
	}
	plc, e := c.Decode(nil)
	if e != nil || len(plc) != FrameSamples {
		t.Fatal("PLC", len(plc), e)
	}
	if _, e = c.Encode(pcm[:100]); !errors.Is(e, ErrFrame) {
		t.Fatal(e)
	}
	if e = c.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Encode(pcm); !errors.Is(e, ErrClosed) {
		t.Fatal(e)
	}
}
