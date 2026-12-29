package voip

import (
	"errors"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"testing"
)

func fixtureSignal() SignalID {
	return SignalID{Call: "Fixture123", Creator: types.NewJID("12025550123", types.DefaultUserServer), Peer: types.NewJID("12025550124", types.DefaultUserServer)}
}
func TestNativeOfferAndAccept(t *testing.T) {
	s := fixtureSignal()
	destination := waBinary.Node{Tag: "to", Attrs: waBinary.Attrs{"jid": s.Peer}, Content: []waBinary.Node{{Tag: "enc", Attrs: waBinary.Attrs{"type": "pkmsg", "v": "2"}, Content: []byte{1, 2, 3}}}}
	if _, e := BuildOffer(s, true, []waBinary.Node{destination}, nil, nil); e == nil {
		t.Fatal("prekey offer without public identity")
	}
	n, e := BuildOffer(s, true, []waBinary.Node{destination}, []byte{4}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if n.Tag != "call" || n.Attrs["to"] != s.Peer || n.GetChildren()[0].Tag != "offer" {
		t.Fatal("incorrect offer")
	}
	offer := n.GetChildren()[0]
	if _, ok := offer.GetOptionalChildByTag("video"); !ok {
		t.Fatal("no video signaling")
	}
	accept, e := BuildAccept(s, true)
	if e != nil {
		t.Fatal(e)
	}
	child := accept.GetChildren()[0]
	if _, ok := child.GetOptionalChildByTag("enc"); ok {
		t.Fatal("accept retransmits existing call key")
	}
	if _, ok := child.GetOptionalChildByTag("video"); !ok {
		t.Fatal("missing selected video")
	}
}
func TestCallRequiresAuthenticatedMediaAndCorrectPeer(t *testing.T) {
	id := fixtureSignal()
	c, e := NewOutgoing(id, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Transition("offer-sent", id); e != nil {
		t.Fatal(e)
	}
	if e = c.Transition("authenticated-media", id); !errors.Is(e, ErrTransition) {
		t.Fatal("premature active", e)
	}
	wrong := id
	wrong.Peer = types.NewJID("12025550199", types.DefaultUserServer)
	if e = c.Transition("remote-accepted", wrong); !errors.Is(e, ErrSignal) {
		t.Fatal("cross-peer transition", e)
	}
	if e = c.Transition("remote-accepted", id); e != nil || c.Snapshot().State != Connecting {
		t.Fatal(e)
	}
	if e = c.Transition("authenticated-media", id); e != nil || c.Snapshot().State != Active {
		t.Fatal(e)
	}
	if e = c.Transition("terminated", id); e != nil {
		t.Fatal(e)
	}
	if e = c.Transition("authenticated-media", id); !errors.Is(e, ErrTransition) {
		t.Fatal("resurrected call", e)
	}
}
