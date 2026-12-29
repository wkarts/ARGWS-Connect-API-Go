package voip

import (
	"bytes"
	"errors"
	"net/netip"
	"testing"
)

func TestAuthenticatedRelaySTUN(t *testing.T) {
	id := Transaction{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	key := []byte("synthetic relay key only")
	v := STUN{BindingRequest, id, []Attribute{{AttrUsername, []byte("fixture")}, {AttrSubscriptions, SenderSubscriptions(1234)}}}
	b, e := EncodeSTUN(v, key, true)
	if e != nil {
		t.Fatal(e)
	}
	out, e := DecodeSTUN(b, id, key)
	if e != nil || len(out.Attributes) != 2 || !bytes.Equal(out.Attributes[1].Value, v.Attributes[1].Value) {
		t.Fatal(out, e)
	}
	wrong := id
	wrong[0] ^= 1
	if _, e = DecodeSTUN(b, wrong, key); !errors.Is(e, ErrTransaction) {
		t.Fatal(e)
	}
	if _, e = DecodeSTUN(b, id, []byte("wrong")); !errors.Is(e, ErrAuthentication) {
		t.Fatal(e)
	}
	b[len(b)-1] ^= 1
	if _, e = DecodeSTUN(b, id, key); !errors.Is(e, ErrAuthentication) {
		t.Fatal(e)
	}
}
func TestRfc5769STUN(t *testing.T) {
	b := fromHex(t, "000100582112a442b7e7a701bc34d686fa87dfae802200105354554e207465737420636c69656e74002400046e0001ff80290008932ff9b151263b36000600096576746a3a68367659202020000800149aeaa70cbfd8cb56781ef2b5b2d3f249c1b571a280280004e57a3bcf")
	var id Transaction
	copy(id[:], b[8:20])
	if _, e := DecodeSTUN(b, id, []byte("VOkJxbRl1RmTxUk/WvJxBt")); e != nil {
		t.Fatal(e)
	}
}
func TestRelaySubscriptions(t *testing.T) {
	if got := SenderSubscriptions(300); !bytes.Equal(got, []byte{10, 7, 24, 172, 2, 40, 0, 48, 0}) {
		t.Fatalf("subscription: %x", got)
	}
	a, e := XORRelayAddress(netip.MustParseAddrPort("192.0.2.1:3480"))
	if e != nil || len(a) != 8 {
		t.Fatal(a, e)
	}
}
