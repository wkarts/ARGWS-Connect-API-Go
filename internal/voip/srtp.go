package voip

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"sync"
)

const maxSSRC = 32

var (
	ErrAuthentication = errors.New("voip: media authentication failed")
	ErrReplay         = errors.New("voip: replay or reused media index")
	ErrKey            = errors.New("voip: invalid SRTP key material")
	ErrCapacity       = errors.New("voip: media SSRC capacity exceeded")
	ErrExhausted      = errors.New("voip: media key lifetime exhausted")
)

// Keying is AES-CM 128/HMAC-SHA1 media key material. Separate instances
// are required for send and receive directions; never log key bytes.
type Keying struct {
	MasterKey  [16]byte
	MasterSalt [14]byte
}
type trafficKeys struct {
	block cipher.Block
	auth  []byte
	salt  []byte
}

func derive(k Keying, label byte, n int) []byte {
	var iv [16]byte
	copy(iv[:], k.MasterSalt[:])
	iv[7] ^= label
	block, _ := aes.NewCipher(k.MasterKey[:])
	out := make([]byte, n)
	cipher.NewCTR(block, iv[:]).XORKeyStream(out, out)
	return out
}
func keys(k Keying, first byte) trafficKeys {
	k0 := derive(k, first, 16)
	block, _ := aes.NewCipher(k0)
	return trafficKeys{block: block, auth: derive(k, first+1, 20), salt: derive(k, first+2, 14)}
}
func (k trafficKeys) crypt(ssrc uint32, index uint64, p []byte) []byte {
	var iv [16]byte
	copy(iv[:], k.salt)
	var t [8]byte
	binary.BigEndian.PutUint32(t[:4], ssrc)
	for i := 0; i < 4; i++ {
		iv[4+i] ^= t[i]
	}
	binary.BigEndian.PutUint64(t[:], index)
	for i := 0; i < 6; i++ {
		iv[8+i] ^= t[2+i]
	}
	out := make([]byte, len(p))
	cipher.NewCTR(k.block, iv[:]).XORKeyStream(out, p)
	return out
}
func (k trafficKeys) tag(data []byte, roc *uint32, length int) []byte {
	m := hmac.New(sha1.New, k.auth)
	_, _ = m.Write(data)
	if roc != nil {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], *roc)
		_, _ = m.Write(b[:])
	}
	return m.Sum(nil)[:length]
}

type replayWindow struct {
	initialized   bool
	highest, mask uint64
}

func (w replayWindow) seen(index uint64) bool {
	if !w.initialized || index > w.highest {
		return false
	}
	off := w.highest - index
	return off >= 64 || w.mask&(uint64(1)<<off) != 0
}
func (w *replayWindow) advance(index uint64) {
	if !w.initialized {
		w.initialized = true
		w.highest = index
		w.mask = 1
		return
	}
	if index > w.highest {
		shift := index - w.highest
		if shift >= 64 {
			w.mask = 1
		} else {
			w.mask = (w.mask << shift) | 1
		}
		w.highest = index
		return
	}
	w.mask |= 1 << (w.highest - index)
}
func (w replayWindow) estimate(seq uint16) (uint64, error) {
	if !w.initialized {
		return uint64(seq), nil
	}
	roc := w.highest >> 16
	last := uint16(w.highest)
	if last < 32768 && int(seq)-int(last) > 32768 {
		if roc == 0 {
			return 0, ErrReplay
		}
		roc--
	} else if last >= 32768 && int(last)-int(seq) > 32768 {
		roc++
		if roc > 0xffffffff {
			return 0, ErrExhausted
		}
	}
	return roc<<16 | uint64(seq), nil
}

// SRTP implements AES-CM/HMAC-SHA1 for multiple independent audio/video
// SSRCs with replay protection. Failed authentication never allocates a new
// receiver context or advances its window. Sender also rejects index reuse.
type SRTP struct {
	mu               sync.Mutex
	send, recv       trafficKeys
	sendTag, recvTag int
	tx, rx           map[uint32]replayWindow
}

func NewSRTP(send, recv Keying, sendTag, recvTag int) (*SRTP, error) {
	if sendTag < 4 || sendTag > 20 || recvTag < 4 || recvTag > 20 {
		return nil, ErrKey
	}
	return &SRTP{send: keys(send, 0), recv: keys(recv, 0), sendTag: sendTag, recvTag: recvTag, tx: map[uint32]replayWindow{}, rx: map[uint32]replayWindow{}}, nil
}
func (s *SRTP) Protect(plain []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, e := ParseRTPHeader(plain)
	if e != nil {
		return nil, e
	}
	if e = validateRTPPayload(h, plain); e != nil {
		return nil, e
	}
	if len(plain) > maxPacket-s.sendTag {
		return nil, ErrPacket
	}
	w, exists := s.tx[h.SSRC]
	if !exists && len(s.tx) >= maxSSRC {
		return nil, ErrCapacity
	}
	index, e := w.estimate(h.Sequence)
	if e != nil {
		return nil, e
	}
	if w.seen(index) {
		return nil, ErrReplay
	}
	out := append([]byte{}, plain[:h.Size]...)
	out = append(out, s.send.crypt(h.SSRC, index, plain[h.Size:])...)
	roc := uint32(index >> 16)
	out = append(out, s.send.tag(out, &roc, s.sendTag)...)
	w.advance(index)
	s.tx[h.SSRC] = w
	return out, nil
}
func (s *SRTP) Unprotect(packet []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, e := ParseRTPHeader(packet)
	if e != nil {
		return nil, e
	}
	end := len(packet) - s.recvTag
	if end <= h.Size {
		return nil, ErrPacket
	}
	w, exists := s.rx[h.SSRC]
	if !exists && len(s.rx) >= maxSSRC {
		return nil, ErrCapacity
	}
	index, e := w.estimate(h.Sequence)
	if e != nil {
		return nil, e
	}
	if w.seen(index) {
		return nil, ErrReplay
	}
	roc := uint32(index >> 16)
	if !hmac.Equal(s.recv.tag(packet[:end], &roc, s.recvTag), packet[end:]) {
		return nil, ErrAuthentication
	}
	out := append([]byte{}, packet[:h.Size]...)
	out = append(out, s.recv.crypt(h.SSRC, index, packet[h.Size:end])...)
	if e = validateRTPPayload(h, out); e != nil {
		return nil, e
	}
	w.advance(index)
	s.rx[h.SSRC] = w
	return out, nil
}

// SRTCP uses separate RFC3711 labels and a 31-bit non-wrapping send index.
// Authentication covers the E-bit and index. No feedback is exposed until
// the full RTCP compound is authenticated and validated.
type SRTCP struct {
	mu         sync.Mutex
	send, recv trafficKeys
	tagLen     int
	next       uint64
	rx         map[uint32]replayWindow
}

func NewSRTCP(send, recv Keying, tagLen int) (*SRTCP, error) {
	if tagLen < 4 || tagLen > 20 {
		return nil, ErrKey
	}
	return &SRTCP{send: keys(send, 3), recv: keys(recv, 3), tagLen: tagLen, rx: map[uint32]replayWindow{}}, nil
}
func (s *SRTCP) Protect(plain []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := ValidateRTCP(plain); e != nil {
		return nil, e
	}
	if len(plain) > maxPacket-4-s.tagLen {
		return nil, ErrPacket
	}
	if s.next > 0x7fffffff {
		return nil, ErrExhausted
	}
	ssrc := binary.BigEndian.Uint32(plain[4:8])
	out := append([]byte{}, plain[:8]...)
	out = append(out, s.send.crypt(ssrc, s.next, plain[8:])...)
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(s.next)|0x80000000)
	out = append(out, b[:]...)
	out = append(out, s.send.tag(out, nil, s.tagLen)...)
	s.next++
	return out, nil
}
func (s *SRTCP) Unprotect(packet []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(packet) < 12+s.tagLen || len(packet) > maxPacket {
		return nil, ErrPacket
	}
	end := len(packet) - s.tagLen
	offset := end - 4
	if offset%4 != 0 {
		return nil, ErrPacket
	}
	if !hmac.Equal(s.recv.tag(packet[:end], nil, s.tagLen), packet[end:]) {
		return nil, ErrAuthentication
	}
	ssrc := binary.BigEndian.Uint32(packet[4:8])
	word := binary.BigEndian.Uint32(packet[offset:end])
	index := uint64(word & 0x7fffffff)
	w, exists := s.rx[ssrc]
	if !exists && len(s.rx) >= maxSSRC {
		return nil, ErrCapacity
	}
	if w.seen(index) {
		return nil, ErrReplay
	}
	out := append([]byte{}, packet[:8]...)
	if word&0x80000000 != 0 {
		out = append(out, s.recv.crypt(ssrc, index, packet[8:offset])...)
	} else {
		out = append(out, packet[8:offset]...)
	}
	if e := ValidateRTCP(out); e != nil {
		return nil, e
	}
	w.advance(index)
	s.rx[ssrc] = w
	return out, nil
}
