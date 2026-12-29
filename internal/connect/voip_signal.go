package connect

// This adapter uses exactly the versioned WhatsMeow session and its internal
// Signal implementation. It is intentionally not exposed as an arbitrary
// protocol-node or decryption HTTP endpoint. Call media never gets a second
// WhatsApp client, nor access to the account's private credentials.
import (
	"context"
	"errors"
	"time"

	"connect-api-go/internal/voip"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

type waVoIPSignal struct{ client *whatsmeow.Client }

func (v waVoIPSignal) BuildOffer(ctx context.Context, peer types.JID, video bool, key [32]byte) (voip.SignalID, waBinary.Node, error) {
	var signal voip.SignalID
	c := v.client
	if c == nil || !c.IsLoggedIn() || c.Store == nil {
		return signal, waBinary.Node{}, ErrDisconnected
	}
	if peer.IsEmpty() || (peer.Server != types.DefaultUserServer && peer.Server != types.HiddenUserServer) {
		return signal, waBinary.Node{}, bad("Individual phone or LID required")
	}
	own, ownLID := c.Store.GetJID(), c.Store.GetLID()
	if peer.ToNonAD() == own.ToNonAD() || (!ownLID.IsEmpty() && peer.ToNonAD() == ownLID.ToNonAD()) {
		return signal, waBinary.Node{}, bad("Cannot call own account")
	}
	creator := ownLID
	if creator.IsEmpty() {
		creator = own
	}
	if creator.IsEmpty() {
		return signal, waBinary.Node{}, ErrDisconnected
	}
	id, e := voip.NewCallID()
	if e != nil {
		return signal, waBinary.Node{}, e
	}
	signal = voip.SignalID{Call: id, Creator: creator, Peer: peer.ToNonAD()}
	devices, e := c.GetUserDevices(ctx, []types.JID{peer.ToNonAD()})
	if e != nil {
		return signal, waBinary.Node{}, e
	}
	unique := map[types.JID]bool{}
	filtered := make([]types.JID, 0, len(devices))
	for _, d := range devices {
		if d != own && d != ownLID && !unique[d] {
			unique[d] = true
			filtered = append(filtered, d)
		}
	}
	if len(filtered) == 0 || len(filtered) > 100 {
		return signal, waBinary.Node{}, errors.New("voip: device resolution unavailable")
	}
	// The native Signal method applies its own protocol padding and persists
	// ratchet progress. Do not pre-pad or emit keys/ciphertext in logs.
	plaintext, e := proto.Marshal(&waE2E.Message{Call: &waE2E.Call{CallKey: append([]byte{}, key[:]...)}})
	if e != nil {
		return signal, waBinary.Node{}, e
	}
	defer clear(plaintext)
	nodes, identityNeeded, e := c.DangerousInternals().EncryptMessageForDevices(ctx, filtered, id, plaintext, nil, waBinary.Attrs{"count": "0"})
	if e != nil {
		return signal, waBinary.Node{}, e
	}
	if len(nodes) != len(filtered) {
		return signal, waBinary.Node{}, errors.New("voip: not all peer devices could be encrypted")
	}
	var identity []byte
	if identityNeeded {
		if c.Store.Account == nil {
			return signal, waBinary.Node{}, errors.New("voip: public device identity unavailable")
		}
		identity, e = proto.Marshal(c.Store.Account)
		if e != nil {
			return signal, waBinary.Node{}, e
		}
	}
	// WhatsMeow has the privacy token in the native device store. A missing
	// token must not be fabricated. The retrieved bytes are used only by the call.
	var privacy []byte
	token, e := c.Store.PrivacyTokens.GetPrivacyToken(ctx, peer.ToNonAD())
	if e != nil {
		return signal, waBinary.Node{}, e
	}
	if token != nil {
		privacy = token.Token
	}
	frame, e := voip.BuildOffer(signal, video, nodes, identity, privacy)
	return signal, frame, e
}

func (v waVoIPSignal) Send(ctx context.Context, frame waBinary.Node) error {
	if v.client == nil || !v.client.IsConnected() || !v.client.IsLoggedIn() {
		return ErrDisconnected
	}
	if frame.Tag != "call" || len(frame.GetChildren()) != 1 {
		return voip.ErrSignal
	}
	return v.client.DangerousInternals().SendNode(ctx, frame)
}

// decryptOfferKey limits nested encrypted destinations to this exact paired
// device and delegates Signal authentication, replay buffering and unpadding
// to WhatsMeow. It never returns other message plaintext or session keys.
func (v waVoIPSignal) decryptOfferKey(ctx context.Context, peer types.JID, offer waBinary.Node, serverTime time.Time) ([32]byte, error) {
	var key [32]byte
	c := v.client
	if c == nil || c.Store == nil || !c.IsLoggedIn() {
		return key, ErrDisconnected
	}
	if offer.Tag != "offer" || peer.IsEmpty() {
		return key, voip.ErrSignal
	}
	own, lid := c.Store.GetJID(), c.Store.GetLID()
	var candidates []waBinary.Node
	for _, n := range offer.GetChildren() {
		if n.Tag == "enc" {
			candidates = append(candidates, n)
		}
		if n.Tag == "destination" {
			for _, to := range n.GetChildren() {
				if to.Tag != "to" {
					continue
				}
				dest, ok := to.Attrs["jid"].(types.JID)
				if !ok || (dest != own && (lid.IsEmpty() || dest != lid)) {
					continue
				}
				for _, enc := range to.GetChildren() {
					if enc.Tag == "enc" {
						candidates = append(candidates, enc)
					}
				}
			}
		}
	}
	if len(candidates) == 0 || len(candidates) > 8 {
		return key, errors.New("voip: call-key destination not found")
	}
	for _, enc := range candidates {
		typ, _ := enc.Attrs["type"].(string)
		raw, ok := enc.Content.([]byte)
		if !ok || len(raw) == 0 || len(raw) > 1<<16 || (typ != "msg" && typ != "pkmsg") {
			continue
		}
		plain, _, e := c.DangerousInternals().DecryptDM(ctx, &enc, peer, typ == "pkmsg", serverTime)
		if e != nil {
			continue
		}
		var msg waE2E.Message
		e = proto.Unmarshal(plain, &msg)
		clear(plain)
		if e == nil && msg.GetCall() != nil && len(msg.GetCall().GetCallKey()) == 32 {
			copy(key[:], msg.GetCall().GetCallKey())
			clear(msg.GetCall().CallKey)
			return key, nil
		}
	}
	return key, errors.New("voip: call key could not be authenticated")
}
