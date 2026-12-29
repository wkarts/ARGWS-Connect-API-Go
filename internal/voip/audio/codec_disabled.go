//go:build !mlow || !cgo

package audio

func NewCodec(Options) (Codec, error) { return nil, ErrCodecUnavailable }

// Available reports build-time availability without allocating native codecs.
func Available() bool { return false }
