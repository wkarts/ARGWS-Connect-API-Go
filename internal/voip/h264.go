// Packetization follows the video transport described in vinikjkkj/zapo PR
// #274 (MIT) and the Connect API video driver. The native Go implementation
// keeps bounded buffers, sequence/loss validation and no partial frame output.
package voip

import (
	"encoding/binary"
	"errors"
)

const maxAccessUnit = 8 << 20
const maxParts = 65536

var ErrVideo = errors.New("voip: invalid H264 access unit")
var startCode = []byte{0, 0, 0, 1}

func startSize(b []byte, i int) int {
	if i+2 >= len(b) || b[i] != 0 || b[i+1] != 0 {
		return 0
	}
	if b[i+2] == 1 {
		return 3
	}
	if i+3 < len(b) && b[i+2] == 0 && b[i+3] == 1 {
		return 4
	}
	return 0
}
func splitNALs(b []byte, wa bool) ([][]byte, error) {
	if len(b) > maxAccessUnit {
		return nil, ErrVideo
	}
	var nals [][]byte
	start := -1
	keep := func(end int) error {
		if start < 0 {
			return nil
		}
		if wa {
			for end > start && b[end-1] == 0 {
				end--
			}
		}
		if end > start && (!wa || b[start]&31 != 9) {
			if b[start]&128 != 0 || b[start]&31 == 0 || b[start]&31 > 23 || len(nals) >= maxParts {
				return ErrVideo
			}
			nals = append(nals, b[start:end])
		}
		return nil
	}
	for i := 0; i+2 < len(b); {
		n := startSize(b, i)
		if n == 0 {
			i++
			continue
		}
		if e := keep(i); e != nil {
			return nil, e
		}
		start = i + n
		i += n
	}
	if start < 0 {
		start = 0
	}
	if e := keep(len(b)); e != nil {
		return nil, e
	}
	return nals, nil
}
func packetizeNALs(nals [][]byte, max int) ([][]byte, error) {
	if max < 3 || max > 65535 {
		return nil, ErrVideo
	}
	var out [][]byte
	for _, n := range nals {
		count := 1
		if len(n) > max {
			count = (len(n) - 1 + max - 3) / (max - 2)
		}
		if len(out)+count > maxParts {
			return nil, ErrVideo
		}
		if len(n) <= max {
			out = append(out, append([]byte{}, n...))
			continue
		}
		for i := 1; i < len(n); {
			end := min(len(n), i+max-2)
			p := make([]byte, 2+end-i)
			p[0] = (n[0] & 0xe0) | 28
			p[1] = n[0] & 31
			if i == 1 {
				p[1] |= 0x80
			}
			if end == len(n) {
				p[1] |= 0x40
			}
			copy(p[2:], n[i:end])
			out = append(out, p)
			i = end
		}
	}
	return out, nil
}

// PacketizeH264 implements RFC6184 single NAL/FU-A packetization.
func PacketizeH264(b []byte, max int) ([][]byte, error) {
	n, e := splitNALs(b, false)
	if e != nil {
		return nil, e
	}
	return packetizeNALs(n, max)
}

// PacketizeWhatsAppH264 preserves SPS/PPS/IDR in the same access unit
// before fragmentation, dropping AUD NALs as the existing video driver does.
func PacketizeWhatsAppH264(b []byte, max int) ([][]byte, error) {
	n, e := splitNALs(b, true)
	if e != nil || len(n) == 0 {
		return nil, e
	}
	var packed []byte
	for i, v := range n {
		if i != 0 {
			packed = append(packed, startCode...)
		}
		if len(packed)+len(v) > maxAccessUnit {
			return nil, ErrVideo
		}
		packed = append(packed, v...)
	}
	return packetizeNALs([][]byte{packed}, max)
}

type VideoFrame struct {
	Timestamp uint32
	Data      []byte
	KeyFrame  bool
}

// H264Receiver accepts only primary RTP sequence numbers. One instance per
// authenticated SSRC; retransmissions must be normalized to the original
// sequence before feeding it. Single-threaded by the media session.
type H264Receiver struct {
	initialized, seqInitialized, damaged, closed, fragment bool
	awaitIDR                                               bool
	timestamp                                              uint32
	lastSeq                                                uint16
	nalHeader                                              byte
	frame                                                  []byte
	parts                                                  int
}

func (r *H264Receiver) reset(ts uint32) {
	r.initialized = true
	r.timestamp = ts
	r.damaged = false
	r.closed = false
	r.fragment = false
	r.frame = nil
	r.parts = 0
}
func (r *H264Receiver) discard() {
	r.damaged = true
	r.awaitIDR = true
	r.fragment = false
	r.frame = nil
	r.parts = 0
}
func (r *H264Receiver) add(b []byte, delimiter bool) bool {
	n := len(b)
	if delimiter {
		n += 4
	}
	if n > maxAccessUnit-len(r.frame) || r.parts >= maxParts {
		r.discard()
		return false
	}
	if delimiter {
		r.frame = append(r.frame, startCode...)
	}
	r.frame = append(r.frame, b...)
	r.parts++
	return true
}
func (r *H264Receiver) flush() *VideoFrame {
	// A missing marker cannot prove the previous access unit complete.
	if !r.initialized || r.closed || r.damaged || r.fragment || len(r.frame) == 0 {
		return nil
	}
	b := r.frame
	r.frame = nil
	r.parts = 0
	key := false
	for i := 0; i < len(b); i++ {
		n := startSize(b, i)
		if n > 0 && i+n < len(b) && b[i+n]&31 == 5 {
			key = true
			break
		}
	}
	if r.awaitIDR && !key {
		return nil
	}
	if key {
		r.awaitIDR = false
	}
	return &VideoFrame{Timestamp: r.timestamp, Data: b, KeyFrame: key}
}

// Push rejects gaps/late frames and never emits a partial fragmented access
// unit. Only authenticated RTP payloads should be passed to this method.
func (r *H264Receiver) Push(payload []byte, ts uint32, marker bool, seq uint16) *VideoFrame {
	if r.initialized && ts-r.timestamp >= 0x80000000 {
		return nil
	}
	delta := uint16(1)
	if r.seqInitialized {
		delta = seq - r.lastSeq
	}
	if delta == 0 || delta >= 32768 {
		return nil
	}
	r.seqInitialized = true
	r.lastSeq = seq
	changed := !r.initialized || ts != r.timestamp
	if changed {
		r.reset(ts)
	}
	// Loss in a previous timestamp must not permanently discard a new
	// independently decodable IDR/SPS/PPS start. A gap inside this access
	// unit is always fatal; dependent frames after a gap remain rejected.
	if delta != 1 {
		r.awaitIDR = true
		if !changed || !keyH264RTPPayload(payload) {
			r.discard()
		}
	}
	if r.closed || r.damaged {
		return nil
	}
	if len(payload) == 0 || payload[0]&128 != 0 {
		r.discard()
		return nil
	}
	typ := payload[0] & 31
	switch {
	case typ >= 1 && typ <= 23 && !r.fragment:
		r.add(payload, true)
	case typ == 24 && !r.fragment:
		// Validate whole aggregate first; truncated or invalid NAL invalidates it.
		for i := 1; i < len(payload); {
			if len(payload)-i < 2 {
				r.discard()
				break
			}
			n := int(binary.BigEndian.Uint16(payload[i : i+2]))
			i += 2
			if n == 0 || n > len(payload)-i || payload[i]&128 != 0 || payload[i]&31 == 0 || payload[i]&31 > 23 {
				r.discard()
				break
			}
			if !r.add(payload[i:i+n], true) {
				break
			}
			i += n
		}
	case typ == 28:
		if len(payload) < 3 {
			r.discard()
			break
		}
		h := payload[1]
		start, end := h&128 != 0, h&64 != 0
		nt := h & 31
		if h&32 != 0 || nt == 0 || nt > 23 || start && end {
			r.discard()
			break
		}
		reconstructed := payload[0]&0xe0 | nt
		if start {
			if r.fragment {
				r.discard()
				break
			}
			r.fragment = true
			r.nalHeader = reconstructed
			if !r.add([]byte{reconstructed}, true) {
				break
			}
		} else if !r.fragment || r.nalHeader != reconstructed {
			r.discard()
			break
		}
		if !r.add(payload[2:], false) {
			break
		}
		if end {
			r.fragment = false
		}
	default:
		r.discard()
	}
	if marker {
		if r.fragment {
			r.discard()
		}
		f := r.flush()
		r.closed = true
		return f
	}
	return nil
}
