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
		return signal, waBinary.Node{}, safeCallPreparationError("devices", e)
	}
	filtered, e := selectCallDevices(peer, own, ownLID, devices)
	if e != nil {
		return signal, waBinary.Node{}, safeCallPreparationError("devices", e)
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
		return signal, waBinary.Node{}, safeCallPreparationError("encryption", e)
	}
	if len(nodes) != len(filtered) {
		return signal, waBinary.Node{}, safeCallPreparationError("encryption", errors.New("incomplete call encryption"))
	}
	var identity []byte
	if identityNeeded {
		if c.Store.Account == nil {
			return signal, waBinary.Node{}, safeCallPreparationError("identity", errors.New("device identity unavailable"))
		}
		identity, e = proto.Marshal(c.Store.Account)
		if e != nil {
			return signal, waBinary.Node{}, safeCallPreparationError("identity", e)
		}
	}
	// WhatsMeow has the privacy token in the native device store. A missing
	// token must not be fabricated. The retrieved bytes are used only by the call.
	var privacy []byte
	token, e := c.Store.PrivacyTokens.GetPrivacyToken(ctx, peer.ToNonAD())
	if e != nil {
		return signal, waBinary.Node{}, safeCallPreparationError("privacy", e)
	}
	if token != nil {
		privacy = token.Token
	}
	frame, e := voip.BuildOffer(signal, video, nodes, identity, privacy)
	if e != nil {
		return signal, waBinary.Node{}, safeCallPreparationError("offer", e)
	}
	return signal, frame, nil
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

// decryptCallKey limits nested encrypted destinations to this exact paired
// device and delegates Signal authentication, replay buffering and unpadding
// to WhatsMeow. It never returns other message plaintext or session keys.
func (v waVoIPSignal) decryptCallKey(ctx context.Context, peer types.JID, offer waBinary.Node, serverTime time.Time) ([32]byte, error) {
	var key [32]byte
	c := v.client
	if c == nil || c.Store == nil || !c.IsLoggedIn() {
		return key, ErrDisconnected
	}
	if (offer.Tag != "offer" && offer.Tag != "accept") || peer.IsEmpty() {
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

// SendOffer binds the acknowledgment to this instance's owning native client.
// It only reports relay configuration after the matching ACK; actual media is
// still a separate authenticated stage and is never implied by this result.
func (v waVoIPSignal) SendOffer(ctx context.Context, gate *offerAckGate, signal voip.SignalID, frame waBinary.Node) (voip.RelayAck, error) {
	if gate == nil || v.client == nil || !v.client.IsConnected() || !v.client.IsLoggedIn() {
		return voip.RelayAck{}, ErrDisconnected
	}
	if peer, ok := frame.Attrs["to"].(types.JID); !ok || peer != signal.Peer {
		return voip.RelayAck{}, voip.ErrSignal
	}
	internals := v.client.DangerousInternals()
	return gate.awaitOffer(ctx, frame, signal.Call, func(id string) <-chan *waBinary.Node { return internals.WaitResponse(id) }, v.Send)
}

// Only a mapping already present in the paired device's native store can
// establish an alias. A caller-supplied alternative phone/LID never extends
// the allowed set by itself.
func verifiedCallAlias(ctx context.Context, c *whatsmeow.Client, meta types.BasicCallMeta) types.JID {
	if c == nil || c.Store == nil || c.Store.LIDs == nil {
		return types.JID{}
	}
	creator, alternate := meta.CallCreator.ToNonAD(), meta.CallCreatorAlt.ToNonAD()
	if creator.IsEmpty() || alternate.IsEmpty() {
		return types.JID{}
	}
	var actual types.JID
	var err error
	switch creator.Server {
	case types.DefaultUserServer:
		actual, err = c.Store.LIDs.GetLIDForPN(ctx, creator)
	case types.HiddenUserServer:
		actual, err = c.Store.LIDs.GetPNForLID(ctx, creator)
	default:
		return types.JID{}
	}
	if err != nil || actual.ToNonAD() != alternate {
		return types.JID{}
	}
	return alternate
}

// Internal entry point for the forthcoming media driver. The public call
// routes remain unsupported until authenticated media is ready; no network
// signaling is started simply by constructing a server or receiving an event.
func (w *WA) prepareNativeOffer(ctx context.Context, peer types.JID, video bool, key [32]byte, expectedGeneration uint64) (voip.SignalID, voip.RelayAck, error) {
	var signal voip.SignalID
	var ack voip.RelayAck
	w.mu.RLock()
	client, gate, tracker := w.client, w.offerAcks, w.voipCalls
	closed := w.closed || w.generation != expectedGeneration
	w.mu.RUnlock()
	if closed || client == nil || gate == nil || tracker == nil {
		return signal, ack, ErrDisconnected
	}
	if client.Store == nil || client.Store.LIDs == nil {
		return signal, ack, ErrDisconnected
	}
	resolved, err := resolveCallRecipient(ctx, peer, client.Store.LIDs.GetLIDForPN, client.IsOnWhatsApp, client.GetUserInfo)
	if err != nil {
		w.callPhase("", "recipient", err)
		return signal, ack, err
	}
	adapter := waVoIPSignal{client: client}
	signal, frame, err := adapter.BuildOffer(ctx, resolved, video, key)
	if err != nil {
		w.callPhase(signal.Call, "offer-build", err)
		return signal, ack, err
	}
	var alt types.JID
	own, lid := client.Store.GetJID(), client.Store.GetLID()
	if signal.Creator.ToNonAD() == own.ToNonAD() {
		alt = lid
	} else if signal.Creator.ToNonAD() == lid.ToNonAD() {
		alt = own
	}
	w.mu.RLock()
	stillCurrent := !w.closed && w.generation == expectedGeneration && w.client == client && w.voipCalls == tracker
	w.mu.RUnlock()
	if !stillCurrent {
		return signal, ack, ErrDisconnected
	}
	if _, err = tracker.outgoing(signal, frame, video, alt); err != nil {
		return signal, ack, err
	}
	if !tracker.bindOfferKey(signal, key) {
		return signal, ack, voip.ErrSignal
	}
	job, offered := tracker.reserveEarly(w.ctx, signal.Call)
	w.callPhase(signal.Call, "offer-prepared", nil)
	ack, err = adapter.SendOffer(ctx, gate, signal, frame)
	w.callPhase(signal.Call, "offer-ack", err)
	if err == nil {
		w.callRelaySummary(signal.Call, ack)
	}
	tracker.acknowledge(signal.Call, ack, err)
	if err == nil {
		w.startOutgoingEarly(client, tracker, signal, ack.Clone(), key, job, offered, video)
		w.maybeStartNativeOutgoingMedia(client, tracker, signal.Call)
	}
	return signal, ack, err
}
