//go:build !mlow || !cgo

package audio

func NewCodec(Options) (Codec, error) { return nil, ErrCodecUnavailable }
