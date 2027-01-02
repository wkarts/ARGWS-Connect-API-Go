package voip

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"net/netip"
)

const stunCookie uint32 = 0x2112a442
const (
	BindingRequest         uint16 = 0x0001
	BindingSuccess         uint16 = 0x0101
	AllocateRequest        uint16 = 0x0003
	AllocateSuccess        uint16 = 0x0103
	RelayPing              uint16 = 0x0801
	RelayPong              uint16 = 0x0802
	AttrUsername           uint16 = 0x0006
	AttrIntegrity          uint16 = 0x0008
	AttrLifetime           uint16 = 0x000d
	AttrXORAddress         uint16 = 0x0016
	AttrRequestedTransport uint16 = 0x0019
	AttrPriority           uint16 = 0x0024
	AttrSubscriptions      uint16 = 0x4000
	AttrSSRCList           uint16 = 0x4024
	AttrICEControlled      uint16 = 0x8029
	AttrICEControlling     uint16 = 0x802a
	AttrFingerprint        uint16 = 0x8028
)

var ErrTransaction = errors.New("voip: relay transaction mismatch")

type Transaction [12]byte
type Attribute struct {
	Type  uint16
	Value []byte
}
type STUN struct {
	Type        uint16
	Transaction Transaction
	Attributes  []Attribute
}

func NewTransaction() (Transaction, error) {
	var id Transaction
	_, err := rand.Read(id[:])
	return id, err
}
func header(typ uint16, id Transaction, n int) []byte {
	b := make([]byte, 20)
	binary.BigEndian.PutUint16(b[:2], typ)
	binary.BigEndian.PutUint16(b[2:4], uint16(n))
	binary.BigEndian.PutUint32(b[4:8], stunCookie)
	copy(b[8:], id[:])
	return b
}
func appendAttr(b []byte, a Attribute) []byte {
	n := len(a.Value)
	h := make([]byte, 4+((n+3)&^3))
	binary.BigEndian.PutUint16(h[:2], a.Type)
	binary.BigEndian.PutUint16(h[2:4], uint16(n))
	copy(h[4:], a.Value)
	return append(b, h...)
}
func messageMAC(key, data []byte) []byte {
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(data)
	return mac.Sum(nil)
}

// EncodeSTUN signs attributes then computes the final fingerprint with the
// correct adjusted length. Call-specific relay tokens never appear in logs.
func EncodeSTUN(v STUN, key []byte, fingerprint bool) ([]byte, error) {
	if v.Type&0xc000 != 0 {
		return nil, ErrPacket
	}
	var body []byte
	for _, a := range v.Attributes {
		if a.Type == AttrIntegrity || a.Type == AttrFingerprint || len(a.Value) > 32768 {
			return nil, ErrPacket
		}
		if len(body)+4+((len(a.Value)+3)&^3) > 65500 {
			return nil, ErrPacket
		}
		body = appendAttr(body, a)
	}
	if len(key) > 0 {
		b := append(header(v.Type, v.Transaction, len(body)+24), body...)
		body = appendAttr(body, Attribute{AttrIntegrity, messageMAC(key, b)})
	}
	if fingerprint {
		b := append(header(v.Type, v.Transaction, len(body)+8), body...)
		var fp [4]byte
		binary.BigEndian.PutUint32(fp[:], crc32.ChecksumIEEE(b)^0x5354554e)
		body = appendAttr(body, Attribute{AttrFingerprint, fp[:]})
	}
	return append(header(v.Type, v.Transaction, len(body)), body...), nil
}

// DecodeSTUN matches transaction IDs before any relay result is acted on.
// If a key is supplied, a verified MESSAGE-INTEGRITY is required; a present
// fingerprint is always checked. No attribute after integrity except FP.
func DecodeSTUN(packet []byte, expected Transaction, key []byte) (STUN, error) {
	var v STUN
	if len(packet) < 20 || len(packet) > 65555 || packet[0]&0xc0 != 0 || binary.BigEndian.Uint32(packet[4:8]) != stunCookie || int(binary.BigEndian.Uint16(packet[2:4])) != len(packet)-20 || len(packet)%4 != 0 {
		return v, ErrPacket
	}
	v.Type = binary.BigEndian.Uint16(packet[:2])
	copy(v.Transaction[:], packet[8:20])
	if v.Transaction != expected {
		return STUN{}, ErrTransaction
	}
	verified := false
	for pos := 20; pos < len(packet); {
		if len(packet)-pos < 4 {
			return STUN{}, ErrPacket
		}
		typ := binary.BigEndian.Uint16(packet[pos : pos+2])
		n := int(binary.BigEndian.Uint16(packet[pos+2 : pos+4]))
		end := pos + 4 + ((n + 3) &^ 3)
		if end > len(packet) || pos+4+n > len(packet) {
			return STUN{}, ErrPacket
		}
		value := packet[pos+4 : pos+4+n]
		switch typ {
		case AttrIntegrity:
			if verified || n != 20 || len(key) == 0 {
				return STUN{}, ErrAuthentication
			}
			b := append([]byte{}, packet[:pos]...)
			binary.BigEndian.PutUint16(b[2:4], uint16(pos-20+24))
			if !hmac.Equal(messageMAC(key, b), value) {
				return STUN{}, ErrAuthentication
			}
			verified = true
		case AttrFingerprint:
			if n != 4 || end != len(packet) || binary.BigEndian.Uint32(value) != crc32.ChecksumIEEE(packet[:pos])^0x5354554e {
				return STUN{}, ErrAuthentication
			}
		default:
			if verified {
				return STUN{}, ErrPacket
			}
			v.Attributes = append(v.Attributes, Attribute{typ, append([]byte{}, value...)})
		}
		pos = end
	}
	if len(key) > 0 && !verified {
		return STUN{}, ErrAuthentication
	}
	return v, nil
}
func protoField(b []byte, n uint64, v uint32) []byte {
	b = binary.AppendUvarint(b, n<<3)
	return binary.AppendUvarint(b, uint64(v))
}
func protoBytes(b []byte, n uint64, p []byte) []byte {
	b = binary.AppendUvarint(b, n<<3|2)
	b = binary.AppendUvarint(b, uint64(len(p)))
	return append(b, p...)
}
func SenderSubscriptions(ssrc uint32) []byte {
	v := protoField(nil, 3, ssrc)
	v = protoField(v, 5, 0)
	v = protoField(v, 6, 0)
	return protoBytes(nil, 1, v)
}
func SSRCSubscriptions(own, peer []uint32, ownPID, peerPID uint32) []byte {
	var out []byte
	for _, side := range []struct {
		ids []uint32
		pid uint32
	}{{own, ownPID}, {peer, peerPID}} {
		for _, id := range side.ids {
			if id == 0 {
				continue
			}
			v := protoField(nil, 1, side.pid)
			v = protoField(v, 2, 1)
			v = protoField(v, 3, id)
			out = protoBytes(out, 1, v)
		}
	}
	return out
}
func XORRelayAddress(addr netip.AddrPort) ([]byte, error) {
	if !addr.IsValid() || !addr.Addr().Is4() || addr.Port() == 0 {
		return nil, ErrPacket
	}
	b := make([]byte, 8)
	b[1] = 1
	binary.BigEndian.PutUint16(b[2:4], addr.Port()^uint16(stunCookie>>16))
	ip := addr.Addr().As4()
	binary.BigEndian.PutUint32(b[4:8], binary.BigEndian.Uint32(ip[:])^stunCookie)
	return b, nil
}
