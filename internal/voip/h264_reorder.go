package voip

import (
	"bytes"
	"time"
)

// The receive queue is deliberately small: at most 32 packets / 512 KiB
// per authenticated primary, and a bounded wait for missing RTP or RTX.
// SRTP authentication and RTX SSRC/sequence normalization precede this layer.
const h264ReorderWindow = 32
const h264ReorderBytes = 512 << 10
const h264ReorderWait = 45 * time.Millisecond

type H264ReceiveStats struct {
	Gaps, Damaged, AwaitIDR, Late, ReorderBuffered, ReorderExpired uint64
	Keyframes, IncompleteFU, MalformedNAL, FragmentMismatch        uint64
}
type bufferedH264Packet struct {
	payload []byte
	ts      uint32
	marker  bool
}

func h264PayloadStart(p []byte) bool {
	if !validH264RTPPayload(p) {
		return false
	}
	if p[0]&31 != 28 {
		return true
	}
	return p[1]&0x80 != 0
}

// PushOrdered normalizes authenticated primary/RTX packet order without
// emitting an incomplete access unit. Push is kept as the strict assembler.
func (r *H264Receiver) PushOrdered(payload []byte, ts uint32, marker bool, seq uint16, now time.Time) []*VideoFrame {
	if !r.seqInitialized {
		return r.Push(payload, ts, marker, seq)
	}
	out := r.FlushReorder(now)
	delta := uint16(seq - r.lastSeq)
	if delta == 0 || delta >= 32768 {
		r.stats.Late++
		return out
	}
	if delta == 1 {
		out = append(out, r.Push(payload, ts, marker, seq)...)
		return append(out, r.drainReorder(now)...)
	}
	if _, duplicate := r.reorder[seq]; duplicate {
		r.stats.Late++
		return out
	}
	// Do not jump over buffered earlier packets: expire in order when a
	// bounded queue would overflow. Only then may a far-ahead packet advance.
	if delta > h264ReorderWindow || len(r.reorder) >= h264ReorderWindow || len(payload)+r.reorderBytes > h264ReorderBytes {
		if len(r.reorder) == 0 {
			return append(out, r.Push(payload, ts, marker, seq)...)
		}
		out = append(out, r.expireReorder(now)...)
		return append(out, r.PushOrdered(payload, ts, marker, seq, now)...)
	}
	if r.reorder == nil {
		r.reorder = make(map[uint16]bufferedH264Packet)
	}
	r.reorder[seq] = bufferedH264Packet{bytes.Clone(payload), ts, marker}
	r.reorderBytes += len(payload)
	r.stats.ReorderBuffered++
	if r.reorderDeadline.IsZero() {
		r.reorderDeadline = now.Add(h264ReorderWait)
	}
	return out
}

func (r *H264Receiver) takeReorder(seq uint16) bufferedH264Packet {
	p := r.reorder[seq]
	delete(r.reorder, seq)
	r.reorderBytes -= len(p.payload)
	return p
}

func (r *H264Receiver) drainReorder(now time.Time) []*VideoFrame {
	var out []*VideoFrame
	for {
		seq := r.lastSeq + 1
		if _, ok := r.reorder[seq]; !ok {
			break
		}
		packet := r.takeReorder(seq)
		out = append(out, r.Push(packet.payload, packet.ts, packet.marker, seq)...)
	}
	if len(r.reorder) == 0 {
		r.reorderDeadline = time.Time{}
	}
	return out
}

func (r *H264Receiver) expireReorder(now time.Time) []*VideoFrame {
	if len(r.reorder) == 0 {
		r.reorderDeadline = time.Time{}
		return nil
	}
	var first uint16
	distance := uint16(65535)
	for seq := range r.reorder {
		d := uint16(seq - r.lastSeq)
		if d > 0 && d < 32768 && d < distance {
			first = seq
			distance = d
		}
	}
	if distance == 65535 {
		clear(r.reorder)
		r.reorderBytes = 0
		r.reorderDeadline = time.Time{}
		return nil
	}
	r.stats.ReorderExpired++
	packet := r.takeReorder(first)
	out := r.Push(packet.payload, packet.ts, packet.marker, first)
	out = append(out, r.drainReorder(now)...)
	if len(r.reorder) > 0 {
		r.reorderDeadline = now.Add(h264ReorderWait)
	}
	return out
}

// FlushReorder is driven by the receive loop timer; a quiet stream cannot
// retain incomplete data forever.
func (r *H264Receiver) FlushReorder(now time.Time) []*VideoFrame {
	if r.reorderDeadline.IsZero() || now.Before(r.reorderDeadline) {
		return nil
	}
	return r.expireReorder(now)
}
