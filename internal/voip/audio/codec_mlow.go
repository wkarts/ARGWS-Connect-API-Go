//go:build mlow && cgo

package audio

/*
#cgo LDFLAGS: -lopus -lm
#include <opus-mlow/opus.h>
#ifndef OPUS_SET_USE_SMPL_REQUEST
#error "opus_mlow with SMPL is required; stock libopus is not compatible"
#endif
static int connect_mlow_encoder_ctl(OpusEncoder *enc, int bitrate, int complexity, int fec) {
    int rc;
    if ((rc=opus_encoder_ctl(enc, OPUS_SET_USING_SMPL(1)))!=OPUS_OK) return rc;
    if ((rc=opus_encoder_ctl(enc, OPUS_SET_BITRATE(bitrate)))!=OPUS_OK) return rc;
    if ((rc=opus_encoder_ctl(enc, OPUS_SET_COMPLEXITY(complexity)))!=OPUS_OK) return rc;
    if ((rc=opus_encoder_ctl(enc, OPUS_SET_INBAND_FEC(fec)))!=OPUS_OK) return rc;
    if ((rc=opus_encoder_ctl(enc, OPUS_SET_DTX(1)))!=OPUS_OK) return rc;
    if ((rc=opus_encoder_ctl(enc, OPUS_SET_SIGNAL(OPUS_SIGNAL_VOICE)))!=OPUS_OK) return rc;
    return OPUS_OK;
}
static int connect_mlow_decoder_ctl(OpusDecoder *dec) {
    return opus_decoder_ctl(dec, OPUS_SET_USING_SMPL(1));
}
*/
import "C"
import (
	"fmt"
	"sync"
	"unsafe"
)

// The SMPL tables are process-global and shared by all call codecs.
// Initialize once before any encoder/decoder; keep them until process exit.
var initializeMLow sync.Once

type mlow struct {
	mu  sync.Mutex
	enc *C.OpusEncoder
	dec *C.OpusDecoder
}

func opusError(code C.int) error {
	return fmt.Errorf("voip: MLow codec: %s", C.GoString(C.opus_strerror(code)))
}
func NewCodec(o Options) (Codec, error) {
	bitrate := o.Bitrate
	if bitrate == 0 {
		bitrate = 25000
	}
	complexity := o.Complexity
	if complexity == 0 {
		complexity = 9
	}
	if bitrate < 6000 || bitrate > 64000 || complexity < 0 || complexity > 10 {
		return nil, ErrFrame
	}
	initializeMLow.Do(func() { C.opus_global_create() })
	var st C.int
	dec := C.opus_decoder_create(SampleRate, Channels, &st)
	if dec == nil || st != C.OPUS_OK {
		return nil, opusError(st)
	}
	enc := C.opus_encoder_create(SampleRate, Channels, C.OPUS_APPLICATION_VOIP, &st)
	if enc == nil || st != C.OPUS_OK {
		C.opus_decoder_destroy(dec)
		return nil, opusError(st)
	}
	c := &mlow{enc: enc, dec: dec}
	fec := 0
	if o.FEC {
		fec = 1
	}
	if st = C.connect_mlow_encoder_ctl(enc, C.int(bitrate), C.int(complexity), C.int(fec)); st != C.OPUS_OK {
		_ = c.Close()
		return nil, opusError(st)
	}
	if st = C.connect_mlow_decoder_ctl(dec); st != C.OPUS_OK {
		_ = c.Close()
		return nil, opusError(st)
	}
	return c, nil
}
func (c *mlow) Encode(pcm []int16) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.enc == nil {
		return nil, ErrClosed
	}
	if len(pcm) != FrameSamples {
		return nil, ErrFrame
	}
	out := make([]byte, 1500)
	n := C.opus_encode(c.enc, (*C.opus_int16)(unsafe.Pointer(&pcm[0])), FrameSamples, (*C.uchar)(unsafe.Pointer(&out[0])), C.opus_int32(len(out)))
	if n < 0 {
		return nil, opusError(C.int(n))
	}
	return out[:int(n)], nil
}
func (c *mlow) Decode(encoded []byte) ([]int16, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dec == nil {
		return nil, ErrClosed
	}
	if len(encoded) > 1500 {
		return nil, ErrFrame
	}
	out := make([]int16, FrameSamples*2)
	var input *C.uchar
	frameSize := C.int(len(out))
	if len(encoded) > 0 {
		input = (*C.uchar)(unsafe.Pointer(&encoded[0]))
	} else {
		frameSize = FrameSamples
	}
	n := C.opus_decode(c.dec, input, C.opus_int32(len(encoded)), (*C.opus_int16)(unsafe.Pointer(&out[0])), frameSize, 0)
	if n < 0 {
		return nil, opusError(C.int(n))
	}
	return out[:int(n)], nil
}
func (c *mlow) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.enc != nil {
		C.opus_encoder_destroy(c.enc)
		c.enc = nil
	}
	if c.dec != nil {
		C.opus_decoder_destroy(c.dec)
		c.dec = nil
	}
	return nil
}

// Available reports that this binary includes the source-built MLow codec.
func Available() bool { return true }
