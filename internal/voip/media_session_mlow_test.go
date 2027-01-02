//go:build mlow && cgo

package voip

import (
	"context"
	"math"
	"testing"

	voipAudio "connect-api-go/internal/voip/audio"
)

func TestNativeMLowMediaPair(t *testing.T) {
	ca, cb, a, b := mediaConfigFixture(t, false)
	ra, rb := mediaPair()
	ac, err := voipAudio.NewCodec(voipAudio.Options{})
	if err != nil {
		t.Fatal(err)
	}
	bc, err := voipAudio.NewCodec(voipAudio.Options{})
	if err != nil {
		_ = ac.Close()
		t.Fatal(err)
	}
	sa, err := newMediaSession(context.Background(), a, ra, ca, ac)
	if err != nil {
		_ = ac.Close()
		_ = bc.Close()
		t.Fatal(err)
	}
	defer sa.Close()
	sb, err := newMediaSession(context.Background(), b, rb, cb, bc)
	if err != nil {
		_ = bc.Close()
		t.Fatal(err)
	}
	defer sb.Close()
	// Synthetic PCM only: no microphone, user data or actual account.
	frame := make([]int16, voipAudio.FrameSamples)
	for i := range frame {
		frame[i] = int16(10000 * math.Sin(2*math.Pi*440*float64(i)/16000))
	}
	for i := 0; i < 4; i++ {
		if err := sa.FeedPCM(frame); err != nil {
			t.Fatal(err)
		}
		if err := sb.FeedPCM(frame); err != nil {
			t.Fatal(err)
		}
	}
	untilMedia(t, func() bool { return a.Snapshot().State == Active && b.Snapshot().State == Active })
	var receivedA, receivedB bool
	untilMedia(t, func() bool {
		check := func(s *MediaSession) bool {
			p, ok := s.ReadPCM()
			if !ok || len(p) != voipAudio.FrameSamples {
				return false
			}
			var energy int64
			for _, v := range p {
				energy += int64(v) * int64(v)
			}
			return energy > 100000
		}
		if check(sa) {
			receivedA = true
		}
		if check(sb) {
			receivedB = true
		}
		return receivedA && receivedB
	})
}
