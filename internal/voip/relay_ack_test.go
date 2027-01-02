package voip

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"net/netip"
	"strings"
	"testing"
)

func ackFixture() waBinary.Node {
	key := []byte("012345678901234567890123456789")
	n := func(tag string, attrs waBinary.Attrs, content any) waBinary.Node {
		return waBinary.Node{Tag: tag, Attrs: attrs, Content: content}
	}
	return n("ack", waBinary.Attrs{"id": "request1", "class": "call", "type": "offer", "call-id": "call1"}, []waBinary.Node{
		n("user", nil, []waBinary.Node{n("device", waBinary.Attrs{"jid": "12345:1@s.whatsapp.net"}, nil)}),
		n("relay", waBinary.Attrs{"uuid": "fixture", "self_pid": "12", "peer_pid": "34"}, []waBinary.Node{
			n("key", nil, "fixture-ice-password-for-test"), n("hbh_key", nil, base64.StdEncoding.EncodeToString(key)),
			n("token", waBinary.Attrs{"id": "0"}, []byte("fixture-raw-token")),
			n("auth_token", waBinary.Attrs{"id": "1"}, []byte("fixture-raw-auth")),
			n("participant", waBinary.Attrs{"jid": types.NewJID("54321", types.DefaultUserServer)}, nil),
			n("te2", waBinary.Attrs{"token_id": "0", "is_fna": "1", "relay_id": "2", "c2r_rtt": "1"}, []byte{8, 8, 8, 8, 13, 150}),
			n("te2", waBinary.Attrs{"token_id": "0", "auth_token_id": "1", "relay_id": "3", "c2r_rtt": "20"}, []byte{1, 1, 1, 1, 13, 151}),
			n("te2", waBinary.Attrs{"token_id": "0", "relay_id": "4", "c2r_rtt": "10"}, []byte{9, 9, 9, 9, 13, 152}),
			n("te2", waBinary.Attrs{"token_id": "0", "relay_id": "5"}, []byte{127, 0, 0, 1, 13, 150}),
			n("te2", waBinary.Attrs{"token_id": "0", "relay_id": "6"}, []byte{100, 64, 0, 1, 13, 150}),
			n("te2", waBinary.Attrs{"token_id": "0", "relay_id": "7"}, []byte{192, 0, 2, 1, 13, 150}),
		})})
}
func TestParseOfferRelayAck(t *testing.T) {
	x, e := ParseOfferRelayAck(ackFixture(), "request1", "call1")
	if e != nil {
		t.Fatal(e)
	}
	if len(x.Candidates) != 3 || len(x.Participants) != 2 || *x.SelfPID != 12 || *x.PeerPID != 34 || len(x.HBHKey()) != 30 {
		t.Fatal("candidate or participant data lost")
	}
	if x.Candidates[0].RelayID != 4 || x.Candidates[1].RelayID != 3 || !x.Candidates[2].FNA {
		t.Fatal("relay ordering")
	}
	c, e := x.Candidates[1].SCTPConfig()
	if e != nil || c.Address != netip.MustParseAddrPort("1.1.1.1:3478") {
		t.Fatalf("relay dial config: %v", e)
	}
	raw, auth := x.Candidates[1].RegistrationSecrets()
	if string(raw) != "fixture-raw-token" || string(auth) != "fixture-raw-auth" {
		t.Fatal("registration bytes")
	}
	raw[0] = 0
	raw2, _ := x.Candidates[1].RegistrationSecrets()
	if bytes.Equal(raw, raw2) {
		t.Fatal("credential buffer alias")
	}
	if strings.Contains(fmt.Sprintf("%#v %+v", x, x.Candidates[1]), "fixture-raw-token") {
		t.Fatal("credentials logged")
	}
}
func TestOfferRelayAckRejectsMismatch(t *testing.T) {
	for _, m := range []waBinary.Attrs{{"id": "wrong"}, {"class": "message"}, {"type": "accept"}, {"call-id": "other"}, {"error": "1"}} {
		a := ackFixture()
		for k, v := range m {
			a.Attrs[k] = v
		}
		if _, e := ParseOfferRelayAck(a, "request1", "call1"); e == nil {
			t.Fatal("uncorrelated ack accepted")
		}
	}
	a := ackFixture()
	delete(a.Attrs, "call-id")
	if _, e := ParseOfferRelayAck(a, "request1", "call1"); e != nil {
		t.Fatal("exact request ack without optional call ID rejected")
	}
}
func TestRelayAddressRejectsUnsafe(t *testing.T) {
	for _, raw := range [][]byte{{10, 0, 0, 1, 1, 1}, {169, 254, 169, 254, 1, 1}, {100, 64, 1, 2, 1, 1}, {203, 0, 113, 1, 1, 1}, {8, 8, 8, 8, 0, 0}, {1, 2, 3}} {
		if _, ok := relayAddress(raw); ok {
			t.Fatal("unsafe relay endpoint")
		}
	}
	ip := netip.MustParseAddr("2606:4700:4700::1111").As16()
	a, ok := relayAddress(append(ip[:], 13, 150))
	if !ok || a.Port() != 3478 {
		t.Fatal("IPv6 endpoint parsing")
	}
}

func TestIncomingRelayEnvelopeRequiresExactCompleteMaterial(t *testing.T) {
	creator := types.NewJID("54321", types.DefaultUserServer)
	fixture := ackFixture()
	n := waBinary.Node{Tag: "offer", Attrs: waBinary.Attrs{"call-id": "call1", "call-creator": creator}, Content: fixture.GetChildren()}
	r, e := ParseIncomingRelayEnvelope(n, "call1", creator)
	if e != nil || r.SelfPID == nil || r.PeerPID == nil || len(r.Candidates) != 3 {
		t.Fatalf("complete offer relay: %v", e)
	}
	r.ClearSecrets()
	if _, e = ParseIncomingRelayEnvelope(n, "wrong", creator); e == nil {
		t.Fatal("wrong call accepted")
	}
	if _, e = ParseIncomingRelayEnvelope(n, "call1", types.NewJID("11111", types.DefaultUserServer)); e == nil {
		t.Fatal("wrong creator accepted")
	}
	n.Tag = "transport"
	if _, e = ParseIncomingRelayEnvelope(n, "call1", creator); e != nil {
		t.Fatal("complete transport rejected")
	}
	children := n.GetChildren()
	for i := range children {
		if children[i].Tag == "relay" {
			delete(children[i].Attrs, "self_pid")
		}
	}
	n.Content = children
	if r, e = ParseIncomingRelayEnvelope(n, "call1", creator); e != nil || r.SelfPID != nil {
		t.Fatal("optional PID lost reference default")
	}
	r.ClearSecrets()
	n.Content = []waBinary.Node{{Tag: "te", Attrs: waBinary.Attrs{"latency": "1", "relay_name": "fixture"}, Content: []byte{1, 1, 1, 1, 13, 150}}}
	n.Tag = "relaylatency"
	if _, e = ParseIncomingRelayEnvelope(n, "call1", creator); e == nil {
		t.Fatal("latency only treated as credentials")
	}
}

func TestOfferAckReportsOnlyBoundedProviderRejection(t *testing.T) {
	a := ackFixture()
	a.Attrs["error"] = "401"
	_, err := ParseOfferRelayAck(a, "request1", "call1")
	var rejected *OfferRejected
	if !errors.As(err, &rejected) || rejected.Code != 401 || !errors.Is(err, ErrRelayAck) {
		t.Fatal("provider rejection was not classified")
	}
	a.Attrs["error"] = "fixture-private-token"
	_, err = ParseOfferRelayAck(a, "request1", "call1")
	if !errors.As(err, &rejected) || rejected.Code != 0 || strings.Contains(err.Error(), "fixture-private-token") {
		t.Fatal("raw provider data exposed")
	}
}
