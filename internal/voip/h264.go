// Packetization follows the video transport described in vinikjkkj/zapo PR
// #274 (MIT) and the Connect API video driver. The native Go implementation
// keeps bounded buffers, sequence/loss validation and no partial frame output.
package voip

import (
	"bytes"
	"encoding/binary"
	"errors"
	"time"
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
	Timestamp         uint32
	Data              []byte
	KeyFrame          bool
	TimestampBoundary bool // complete access unit ended by contiguous next timestamp
	Discontinuity     bool // an independently decodable frame after loss/restart
	StreamChanged     bool // different authenticated primary; reset receiver metadata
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
	sps, pps                                               []byte
	spsID, ppsID, ppsSPSID                                 uint32
	reorder                                                map[uint16]bufferedH264Packet
	reorderBytes                                           int
	reorderDeadline                                        time.Time
	stats                                                  H264ReceiveStats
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
	if !r.damaged {
		r.stats.Damaged++
	}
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
	// Caller establishes a marker or contiguous next-timestamp boundary.
	if !r.initialized || r.closed || r.damaged || r.fragment || len(r.frame) == 0 {
		return nil
	}
	b := r.frame
	r.frame = nil
	r.parts = 0
	// Parameter sets can be separate authenticated access units. The
	// gateway filters non-key frames before the first IDR, so cache complete
	// bounded SPS/PPS on this exact receiver (never across streams).
	key, hasSPS, hasPPS := false, false, false
	idrValid := true
	var idrPPS uint32
	nals, err := splitNALs(b, false)
	if err != nil {
		r.stats.MalformedNAL++
		r.awaitIDR = true
		return nil
	}
	for _, nal := range nals {
		switch nal[0] & 31 {
		case 5:
			id, ok := sliceParameterSetID(nal)
			if !ok || (key && id != idrPPS) {
				idrValid = false
			}
			idrPPS = id
			key = true
		case 7:
			hasSPS = true
			if id, ok := sequenceParameterSetID(nal); ok && len(nal) <= 32<<10 {
				if !bytes.Equal(r.sps, nal) {
					r.pps = nil
				}
				r.sps = bytes.Clone(nal)
				r.spsID = id
			} else {
				r.sps = nil
				r.pps = nil
			}
		case 8:
			hasPPS = true
			if pps, sps, ok := pictureParameterSetIDs(nal); ok && len(nal) <= 32<<10 {
				r.pps = bytes.Clone(nal)
				r.ppsID = pps
				r.ppsSPSID = sps
			} else {
				r.pps = nil
			}
		}
	}
	// Never attach a parameter set from an unrelated ID or a different SSRC.
	if key && idrValid && len(r.sps) > 0 && len(r.pps) > 0 && r.ppsSPSID == r.spsID && idrPPS == r.ppsID && (!hasSPS || !hasPPS) {
		if len(b)+len(r.sps)+len(r.pps)+8 <= maxAccessUnit {
			withSets := make([]byte, 0, len(b)+len(r.sps)+len(r.pps)+8)
			withSets = append(withSets, startCode...)
			withSets = append(withSets, r.sps...)
			withSets = append(withSets, startCode...)
			withSets = append(withSets, r.pps...)
			b = append(withSets, b...)
		}
	}
	if r.awaitIDR && !key {
		r.stats.AwaitIDR++
		return nil
	}
	recovery := r.awaitIDR && key
	if key {
		r.stats.Keyframes++
		r.awaitIDR = false
	}
	return &VideoFrame{Timestamp: r.timestamp, Data: b, KeyFrame: key, Discontinuity: recovery}
}

// Push rejects gaps/late frames and never emits a partial fragmented access
// unit. Only authenticated RTP payloads should be passed to this method.
func (r *H264Receiver) Push(payload []byte, ts uint32, marker bool, seq uint16) []*VideoFrame {
	if r.initialized && ts-r.timestamp >= 0x80000000 {
		r.stats.Late++
		return nil
	}
	delta := uint16(1)
	if r.seqInitialized {
		delta = seq - r.lastSeq
	}
	if delta == 0 || delta >= 32768 {
		r.stats.Late++
		return nil
	}
	r.seqInitialized = true
	r.lastSeq = seq
	changed := !r.initialized || ts != r.timestamp
	var completed []*VideoFrame
	if changed {
		// Match the Node receiver: a contiguous authenticated next timestamp
		// closes a complete NAL/access unit even if its marker was omitted.
		// Never flush across a gap, a damaged unit or an unfinished FU-A.
		if r.initialized && !r.closed {
			if delta == 1 && !r.damaged && !r.fragment {
				if f := r.flush(); f != nil {
					f.TimestampBoundary = true
					completed = append(completed, f)
				}
			} else {
				if r.fragment {
					r.stats.IncompleteFU++
				}
				r.awaitIDR = true
			}
		}
		r.reset(ts)
	}
	// Loss in a previous timestamp must not permanently discard a new
	// independently decodable IDR/SPS/PPS start. A gap inside this access
	// unit is always fatal; dependent frames after a gap remain rejected.
	if delta != 1 {
		r.stats.Gaps++
		r.awaitIDR = true
		// First NAL may be AUD, SEI, SPS or a slice preceding an IDR. Retain a new
		// timestamp only from a valid NAL/FU start; flush still rejects dependent
		// pictures until an IDR. Never recover mid-FU.
		if !changed || !h264PayloadStart(payload) {
			r.discard()
		}
	}
	if r.closed || r.damaged {
		return completed
	}
	if len(payload) == 0 || payload[0]&128 != 0 {
		r.stats.MalformedNAL++
		r.discard()
		return completed
	}
	typ := payload[0] & 31
	switch {
	case typ >= 1 && typ <= 23 && !r.fragment:
		r.add(payload, true)
	case typ == 24 && !r.fragment:
		if len(payload) < 4 {
			r.stats.MalformedNAL++
			r.discard()
			break
		}
		// Validate whole aggregate first; truncated or invalid NAL invalidates it.
		for i := 1; i < len(payload); {
			if len(payload)-i < 2 {
				r.stats.MalformedNAL++
				r.discard()
				break
			}
			n := int(binary.BigEndian.Uint16(payload[i : i+2]))
			i += 2
			if n == 0 || n > len(payload)-i || payload[i]&128 != 0 || payload[i]&31 == 0 || payload[i]&31 > 23 {
				r.stats.MalformedNAL++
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
			r.stats.MalformedNAL++
			r.discard()
			break
		}
		h := payload[1]
		start, end := h&128 != 0, h&64 != 0
		nt := h & 31
		if h&32 != 0 || nt == 0 || nt > 23 || start && end {
			r.stats.MalformedNAL++
			r.discard()
			break
		}
		reconstructed := payload[0]&0xe0 | nt
		if start {
			if r.fragment {
				r.stats.FragmentMismatch++
				r.discard()
				break
			}
			r.fragment = true
			r.nalHeader = reconstructed
			if !r.add([]byte{reconstructed}, true) {
				break
			}
		} else if !r.fragment || r.nalHeader != reconstructed {
			r.stats.FragmentMismatch++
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
		r.stats.MalformedNAL++
		r.discard()
	}
	if marker {
		if r.fragment {
			r.stats.IncompleteFU++
			r.discard()
		}
		if f := r.flush(); f != nil {
			completed = append(completed, f)
		}
		r.closed = true
	}
	return completed
}

// Read only the bounded RBSP prefix required to match parameter-set IDs.
// Exp-Golomb fields cannot allocate memory or scan the complete frame.
type h264Bits struct {
	data []byte
	bit  int
}

func h264RBSP(nal []byte) h264Bits {
	var buf []byte
	zero := 0
	for _, b := range nal[1:] {
		if len(buf) >= 64 {
			break
		}
		if zero >= 2 && b == 3 {
			zero = 0
			continue
		}
		buf = append(buf, b)
		if b == 0 {
			zero++
		} else {
			zero = 0
		}
	}
	return h264Bits{data: buf}
}
func (r *h264Bits) next() (uint32, bool) {
	if r.bit < 0 || r.bit >= len(r.data)*8 {
		return 0, false
	}
	b := (r.data[r.bit/8] >> uint(7-r.bit%8)) & 1
	r.bit++
	return uint32(b), true
}
func (r *h264Bits) ue() (uint32, bool) {
	zeros := 0
	for {
		b, ok := r.next()
		if !ok {
			return 0, false
		}
		if b != 0 {
			break
		}
		zeros++
		if zeros > 31 {
			return 0, false
		}
	}
	var value uint32
	for i := 0; i < zeros; i++ {
		b, ok := r.next()
		if !ok {
			return 0, false
		}
		value = value<<1 | b
	}
	return (uint32(1) << uint(zeros)) - 1 + value, true
}
func sequenceParameterSetID(nal []byte) (uint32, bool) {
	if len(nal) < 5 {
		return 0, false
	}
	r := h264RBSP(nal)
	r.bit = 24
	id, ok := r.ue()
	return id, ok && id <= 31
}
func pictureParameterSetIDs(nal []byte) (uint32, uint32, bool) {
	if len(nal) < 2 {
		return 0, 0, false
	}
	r := h264RBSP(nal)
	p, ok := r.ue()
	if !ok {
		return 0, 0, false
	}
	s, ok := r.ue()
	return p, s, ok && p <= 255 && s <= 31
}
func sliceParameterSetID(nal []byte) (uint32, bool) {
	if len(nal) < 2 {
		return 0, false
	}
	r := h264RBSP(nal)
	if _, ok := r.ue(); !ok {
		return 0, false
	}
	if _, ok := r.ue(); !ok {
		return 0, false
	}
	p, ok := r.ue()
	return p, ok && p <= 255
}
