package connect

import (
	"encoding/binary"
	"errors"
	"math"
)

const (
	voiceMaxBytes    = 256 * 1024
	videoHeaderBytes = 16
	videoMaxBytes    = 8 * 1024 * 1024
	mediaControlMax  = 4096
)

var errMediaFrame = errors.New("invalid media frame")

func decodeVoicePCM(b []byte) ([]int16, error) {
	if len(b) == 0 || len(b) > voiceMaxBytes || len(b)%4 != 0 {
		return nil, errMediaFrame
	}
	out := make([]int16, len(b)/4)
	for i := range out {
		f := math.Float32frombits(binary.LittleEndian.Uint32(b[4*i : 4*i+4]))
		if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
			f = 0
		}
		if f >= 1 {
			out[i] = 32767
		} else if f <= -1 {
			out[i] = -32768
		} else {
			out[i] = int16(min(32767, max(-32768, int(math.Round(float64(f)*32768)))))
		}
	}
	return out, nil
}
func encodeVoicePCM(p []int16) []byte {
	b := make([]byte, len(p)*4)
	for i, v := range p {
		binary.LittleEndian.PutUint32(b[4*i:4*i+4], math.Float32bits(float32(v)/32768))
	}
	return b
}

type wireVideoFrame struct {
	data        []byte
	timestampUs uint64
	keyFrame    bool
}

func annexBPrefix(b []byte, i int) int {
	if len(b)-i < 3 || b[i] != 0 || b[i+1] != 0 {
		return 0
	}
	if b[i+2] == 1 {
		return 3
	}
	if len(b)-i >= 4 && b[i+2] == 0 && b[i+3] == 1 {
		return 4
	}
	return 0
}
func inspectWireAnnexB(b []byte) (bool, error) {
	if len(b) < 5 || len(b) > videoMaxBytes || annexBPrefix(b, 0) == 0 {
		return false, errMediaFrame
	}
	key := false
	count := 0
	for i := 0; i < len(b); {
		prefix := annexBPrefix(b, i)
		at := i + prefix
		count++
		if prefix == 0 || at >= len(b) || count > 1024 {
			return false, errMediaFrame
		}
		typ := b[at] & 31
		if b[at]&128 != 0 || typ == 0 || typ > 23 {
			return false, errMediaFrame
		}
		key = key || typ == 5
		i = at + 1
		for i < len(b) && annexBPrefix(b, i) == 0 {
			i++
		}
	}
	return key, nil
}
func decodeWireVideo(b []byte) (wireVideoFrame, error) {
	var f wireVideoFrame
	if len(b) < videoHeaderBytes || b[0] != 0x43 || b[1] != 0x56 || b[2] != 1 || b[3]&^byte(1) != 0 {
		return f, errMediaFrame
	}
	size := binary.BigEndian.Uint32(b[12:16])
	ts := binary.BigEndian.Uint64(b[4:12])
	if size == 0 || size > videoMaxBytes || uint64(size) != uint64(len(b)-videoHeaderBytes) || ts > 9007199254740991 {
		return f, errMediaFrame
	}
	key, err := inspectWireAnnexB(b[16:])
	if err != nil || key != (b[3]&1 != 0) {
		return f, errMediaFrame
	}
	return wireVideoFrame{data: b[16:], timestampUs: ts, keyFrame: key}, nil
}
func encodeWireVideo(f wireVideoFrame) ([]byte, error) {
	key, err := inspectWireAnnexB(f.data)
	if err != nil || key != f.keyFrame || f.timestampUs > 9007199254740991 {
		return nil, errMediaFrame
	}
	b := make([]byte, videoHeaderBytes+len(f.data))
	b[0], b[1], b[2] = 0x43, 0x56, 1
	if f.keyFrame {
		b[3] = 1
	}
	binary.BigEndian.PutUint64(b[4:12], f.timestampUs)
	binary.BigEndian.PutUint32(b[12:16], uint32(len(f.data)))
	copy(b[16:], f.data)
	return b, nil
}

// videoWireClock converts the authenticated RTP 90 kHz clock to a continuous
// microsecond timeline, including uint32 wrap. Dependent frames cannot reset it.
type videoWireClock struct {
	ready bool
	last  uint32
	total uint64
}

func (c *videoWireClock) timestamp(ts uint32, key bool) (uint64, bool) {
	if !c.ready {
		if !key {
			return 0, false
		}
		c.ready = true
		c.last = ts
		return 0, true
	}
	delta := ts - c.last
	if delta == 0 {
		return 0, false
	}
	if delta >= 0x80000000 {
		if !key {
			return 0, false
		}
		// A fresh keyframe may start a new RTP clock. Keep the public
		// timestamp monotonic without pretending to know missing duration.
		c.total++
		c.last = ts
		return c.total * 1000000 / 90000, true
	}
	c.total += uint64(delta)
	c.last = ts
	return c.total * 1000000 / 90000, true
}
