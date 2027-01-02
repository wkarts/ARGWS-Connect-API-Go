package voip

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"
)

func fromHex(t *testing.T, s string) []byte {
	t.Helper()
	b, e := hex.DecodeString(s)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func testKey(t *testing.T) Keying {
	var k Keying
	copy(k.MasterKey[:], fromHex(t, "E1F97A0D3E018BE0D64FA32C06DE4139"))
	copy(k.MasterSalt[:], fromHex(t, "0EC675AD498AFEEBB6960B3AABE6"))
	return k
}
func TestRFC3711KeyDerivation(t *testing.T) {
	k := testKey(t)
	for _, v := range []struct {
		label byte
		n     int
		hex   string
	}{{0, 16, "C61E7A93744F39EE10734AFE3FF7A087"}, {1, 20, "CEBE321F6FF7716B6FD4AB49AF256A156D38BAA4"}, {2, 14, "30CBBC08863D8C85D49DB34A9AE1"}} {
		if !bytes.Equal(derive(k, v.label, v.n), fromHex(t, v.hex)) {
			t.Fatalf("RFC3711 derivation label %d", v.label)
		}
	}
}
func TestSRTPEpochAndReplay(t *testing.T) {
	k := testKey(t)
	send, _ := NewSRTP(k, k, 4, 4)
	recv, _ := NewSRTP(k, k, 4, 4)
	var first []byte
	for _, seq := range []uint16{65534, 65535, 0, 1} {
		p, _ := BuildRTP(RTPHeader{Sequence: seq, SSRC: 1, PayloadType: 111}, []byte("fixture"))
		enc, e := send.Protect(p)
		if e != nil {
			t.Fatal(e)
		}
		tampered := append([]byte{}, enc...)
		tampered[len(tampered)-1] ^= 1
		if _, e = recv.Unprotect(tampered); !errors.Is(e, ErrAuthentication) {
			t.Fatalf("tamper: %v", e)
		}
		dec, e := recv.Unprotect(enc)
		if e != nil || !bytes.Equal(dec, p) {
			t.Fatalf("roundtrip %d: %v", seq, e)
		}
		if _, e = recv.Unprotect(enc); !errors.Is(e, ErrReplay) {
			t.Fatalf("replay: %v", e)
		}
		if _, e = send.Protect(p); !errors.Is(e, ErrReplay) {
			t.Fatalf("sender index reuse: %v", e)
		}
		if first == nil {
			first = enc
		}
	}
	if _, e := recv.Unprotect(first); !errors.Is(e, ErrReplay) {
		t.Fatalf("previous epoch replay: %v", e)
	}
	p, _ := BuildRTP(RTPHeader{Sequence: 1, SSRC: 2, PayloadType: 96}, []byte("video"))
	enc, _ := send.Protect(p)
	dec, e := recv.Unprotect(enc)
	if e != nil || !bytes.Equal(dec, p) {
		t.Fatal("SSRC isolation", e)
	}
}
func TestRTPHeaderExtensionsAndBounds(t *testing.T) {
	p := []byte{0x91, 96, 0, 1, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 3, 0xbe, 0xde, 0, 1, 1, 2, 3, 4, 5}
	h, e := ParseRTPHeader(p)
	if e != nil || h.Size != 24 {
		t.Fatal(h, e)
	}
	for n := 0; n < 24; n++ {
		if _, e = ParseRTPHeader(p[:n]); e == nil {
			t.Fatalf("truncated header %d", n)
		}
	}
	k := testKey(t)
	s, _ := NewSRTP(k, k, 4, 4)
	enc, e := s.Protect(p)
	if e != nil {
		t.Fatal(e)
	}
	dec, e := s.Unprotect(enc)
	if e != nil || !bytes.Equal(dec, p) {
		t.Fatal(e)
	}
}
func TestSRTCPFeedbackAuthentication(t *testing.T) {
	k := testKey(t)
	s, _ := NewSRTCP(k, k, 4)
	p := append(PictureLossIndication(1, 2), FullIntraRequest(1, 2, 9)...)
	if e := ValidateRTCP(p); e != nil {
		t.Fatal(e)
	}
	enc, e := s.Protect(p)
	if e != nil {
		t.Fatal(e)
	}
	broken := append([]byte{}, enc...)
	broken[8] ^= 1
	if _, e = s.Unprotect(broken); !errors.Is(e, ErrAuthentication) {
		t.Fatal(e)
	}
	dec, e := s.Unprotect(enc)
	if e != nil || !bytes.Equal(dec, p) {
		t.Fatal(e)
	}
	if _, e = s.Unprotect(enc); !errors.Is(e, ErrReplay) {
		t.Fatal(e)
	}
	if e = ValidateRTCP(p[:len(p)-1]); e == nil {
		t.Fatal("truncated compound accepted")
	}
	s.next = 0x80000000
	if _, e = s.Protect(p); !errors.Is(e, ErrExhausted) {
		t.Fatal(e)
	}
}
