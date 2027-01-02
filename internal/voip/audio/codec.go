// Package audio encapsulates the Go call audio driver. The MLow codec is
// linked from a source-built, pinned Opus/SMPL implementation: no Node or
// separate service, no substitution of stock Opus for MLow.
package audio

import "errors"

const (
	SampleRate   = 16000
	Channels     = 1
	FrameSamples = 960 // 60 ms, mono, as used by the existing call driver
)

var (
	ErrCodecUnavailable = errors.New("voip: MLow codec unavailable in this build")
	ErrFrame            = errors.New("voip: invalid audio frame")
	ErrClosed           = errors.New("voip: audio codec closed")
	ErrBackpressure     = errors.New("voip: audio buffer full")
)

type Codec interface {
	Encode([]int16) ([]byte, error)
	// nil/empty input requests packet-loss concealment, not a fabricated receipt.
	Decode([]byte) ([]int16, error)
	Close() error
}
type Options struct {
	Bitrate, Complexity int
	FEC                 bool
}
