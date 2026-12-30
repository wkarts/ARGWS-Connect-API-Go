// Package voip implements the native Go media transport for Connect API.
// It deliberately separates authenticated transport from WhatsMeow signaling.
package voip

import (
	"encoding/binary"
	"errors"
	"time"
)

const maxPacket = 65536

var ErrPacket = errors.New("voip: malformed media packet")

// RTPHeader parses the clear wire header, including CSRCs and extensions.
// Payload and padding validation happen after SRTP authentication/decryption.
type RTPHeader struct {
	Sequence        uint16
	Timestamp, SSRC uint32
	PayloadType     uint8
	Marker, Padding bool
	Size            int
}

func ParseRTPHeader(packet []byte) (RTPHeader, error) {
	if len(packet) < 12 || len(packet) > maxPacket || packet[0]>>6 != 2 {
		return RTPHeader{}, ErrPacket
	}
	n := 12 + 4*int(packet[0]&15)
	if n > len(packet) {
		return RTPHeader{}, ErrPacket
	}
	if packet[0]&0x10 != 0 {
		if n+4 > len(packet) {
			return RTPHeader{}, ErrPacket
		}
		ext := int(binary.BigEndian.Uint16(packet[n+2:n+4])) * 4
		if ext > len(packet)-n-4 {
			return RTPHeader{}, ErrPacket
		}
		n += 4 + ext
	}
	return RTPHeader{Sequence: binary.BigEndian.Uint16(packet[2:4]), Timestamp: binary.BigEndian.Uint32(packet[4:8]), SSRC: binary.BigEndian.Uint32(packet[8:12]), PayloadType: packet[1] & 127, Marker: packet[1]&128 != 0, Padding: packet[0]&32 != 0, Size: n}, nil
}

func validateRTPPayload(h RTPHeader, packet []byte) error {
	if len(packet) <= h.Size {
		return ErrPacket
	}
	if h.Padding {
		p := int(packet[len(packet)-1])
		if p < 1 || p > len(packet)-h.Size {
			return ErrPacket
		}
	}
	return nil
}

// BuildRTP serializes an RTP v2 packet without extensions. The caller owns
// sequence numbers/clock and must not reuse a sequence under an SRTP key.
func BuildRTP(h RTPHeader, payload []byte) ([]byte, error) {
	if len(payload) == 0 || len(payload) > maxPacket-12 || h.PayloadType > 127 || h.Padding {
		return nil, ErrPacket
	}
	b := make([]byte, 12+len(payload))
	b[0] = 0x80
	b[1] = h.PayloadType
	if h.Marker {
		b[1] |= 128
	}
	binary.BigEndian.PutUint16(b[2:4], h.Sequence)
	binary.BigEndian.PutUint32(b[4:8], h.Timestamp)
	binary.BigEndian.PutUint32(b[8:12], h.SSRC)
	copy(b[12:], payload)
	return b, nil
}

// ValidateRTCP checks compound packet boundaries and padding before feedback
// can be acted on. Reduced-size RTCP (e.g. PLI) is supported.
func ValidateRTCP(packet []byte) error {
	if len(packet) < 8 || len(packet) > maxPacket || len(packet)%4 != 0 {
		return ErrPacket
	}
	for pos := 0; pos < len(packet); {
		if len(packet)-pos < 4 || packet[pos]>>6 != 2 || packet[pos+1] < 192 || packet[pos+1] > 223 {
			return ErrPacket
		}
		length := (int(binary.BigEndian.Uint16(packet[pos+2:pos+4])) + 1) * 4
		if length < 4 || length > len(packet)-pos {
			return ErrPacket
		}
		if packet[pos]&0x20 != 0 {
			padding := int(packet[pos+length-1])
			if pos+length != len(packet) || padding == 0 || padding > length-4 {
				return ErrPacket
			}
		}
		pos += length
	}
	return nil
}

func PictureLossIndication(sender, media uint32) []byte {
	b := make([]byte, 12)
	b[0] = 0x81
	b[1] = 206
	binary.BigEndian.PutUint16(b[2:4], 2)
	binary.BigEndian.PutUint32(b[4:8], sender)
	binary.BigEndian.PutUint32(b[8:12], media)
	return b
}

// WhatsAppVideoPictureLossIndication follows the established mobile video
// profile: FMT 1 plus profile bit 0x10. Standard FMT 1 can be authenticated
// successfully but ignored by a mobile decoder.
func WhatsAppVideoPictureLossIndication(sender, media uint32) []byte {
	b := PictureLossIndication(sender, media)
	b[0] = 0x91
	return b
}

func FullIntraRequest(sender, media uint32, seq uint8) []byte {
	b := make([]byte, 20)
	b[0] = 0x84
	b[1] = 206
	binary.BigEndian.PutUint16(b[2:4], 4)
	binary.BigEndian.PutUint32(b[4:8], sender)
	binary.BigEndian.PutUint32(b[12:16], media)
	b[16] = seq
	return b
}

// SenderReportSDES emits the standard RTCP compound SR+CNAME used by the
// reference video driver. NTP and RTP clocks describe the same instant.
// The caller protects the entire compound with the existing SRTCP context.
func SenderReportSDES(sender, rtpTimestamp, packets, octets uint32, now time.Time, cname []byte) ([]byte, error) {
	if sender == 0 || len(cname) == 0 || len(cname) > 255 || now.Unix() < 0 {
		return nil, ErrPacket
	}
	sr := make([]byte, 28)
	sr[0] = 0x80
	sr[1] = 200
	binary.BigEndian.PutUint16(sr[2:4], 6)
	binary.BigEndian.PutUint32(sr[4:8], sender)
	binary.BigEndian.PutUint32(sr[8:12], uint32(now.Unix()+2208988800))
	binary.BigEndian.PutUint32(sr[12:16], uint32((uint64(now.Nanosecond())<<32)/1000000000))
	binary.BigEndian.PutUint32(sr[16:20], rtpTimestamp)
	binary.BigEndian.PutUint32(sr[20:24], packets)
	binary.BigEndian.PutUint32(sr[24:28], octets)
	// SDES chunk: SSRC, CNAME item, END then zero padding.
	n := 8 + 2 + len(cname) + 1
	n = (n + 3) &^ 3
	sdes := make([]byte, n)
	sdes[0] = 0x81
	sdes[1] = 202
	binary.BigEndian.PutUint16(sdes[2:4], uint16(n/4-1))
	binary.BigEndian.PutUint32(sdes[4:8], sender)
	sdes[8] = 1
	sdes[9] = byte(len(cname))
	copy(sdes[10:], cname)
	return append(sr, sdes...), nil
}

// WhatsAppVideoSenderReportSDES reproduces the 60-byte compound packet
// emitted by the original Connect API video driver. The 18-byte random
// seed stays stable for the call and carries no account identifier.
func WhatsAppVideoSenderReportSDES(sender, rtpTimestamp, packets, octets uint32, now time.Time, seed []byte) ([]byte, error) {
	if len(seed) != 18 {
		return nil, ErrPacket
	}
	cname := make([]byte, 18)
	const hex = "0123456789abcdef"
	for i := 0; i < 11; i++ {
		v := seed[6+i/2]
		if i%2 == 0 {
			v >>= 4
		}
		pos := i
		if i >= 5 {
			pos += 3
		}
		cname[pos] = hex[v&15]
	}
	copy(cname[5:], "@pj")
	copy(cname[14:], ".org")
	b, err := SenderReportSDES(sender, rtpTimestamp, packets, octets, now, cname)
	if err != nil {
		return nil, err
	}
	b[0], b[28] = 0x90, 0x91
	binary.BigEndian.PutUint16(b[30:32], 7)
	return b, nil
}

// BuildRTPWithExtension adds an authenticated clear RTP extension. The
// WhatsApp driver uses profile 0xdebe, including the zero-word audio form.
func BuildRTPWithExtension(h RTPHeader, payload []byte, profile uint16, ext []byte) ([]byte, error) {
	if len(ext)%4 != 0 || len(ext) > 1024 || len(payload) > maxPacket-16-len(ext) {
		return nil, ErrPacket
	}
	b, err := BuildRTP(h, payload)
	if err != nil {
		return nil, err
	}
	result := make([]byte, len(b)+4+len(ext))
	copy(result, b[:12])
	result[0] |= 0x10
	binary.BigEndian.PutUint16(result[12:14], profile)
	binary.BigEndian.PutUint16(result[14:16], uint16(len(ext)/4))
	copy(result[16:], ext)
	copy(result[16+len(ext):], b[12:])
	return result, nil
}
