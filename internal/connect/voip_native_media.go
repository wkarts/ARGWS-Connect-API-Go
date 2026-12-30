package connect

import (
	"context"
	"errors"
	"time"

	"connect-api-go/internal/voip"
	voipAudio "connect-api-go/internal/voip/audio"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

// inspectAcceptMedia accepts the v2, 16 kHz negotiated format of the
// reference driver. An encrypted accept must be authenticated by Signal;
// an invalid or other-device envelope never silently falls back to the offer.
func inspectAcceptMedia(n waBinary.Node, video bool) (encrypted bool, err error) {
	if n.Tag != "accept" || !boundedOffer(n) {
		return false, voip.ErrSignal
	}
	var audioOK, videoOK, encoptOK bool
	for _, c := range n.GetChildren() {
		switch c.Tag {
		case "audio":
			audioOK = audioOK || (c.Attrs["enc"] == "opus" && c.Attrs["rate"] == "16000")
		case "video":
			videoOK = videoOK || c.Attrs["enc"] == "h.264"
		case "encopt":
			encoptOK = encoptOK || c.Attrs["keygen"] == "2"
		case "enc":
			encrypted = true
		case "destination":
			for _, d := range c.GetChildren() {
				if d.Tag != "to" {
					continue
				}
				for _, x := range d.GetChildren() {
					if x.Tag == "enc" {
						encrypted = true
					}
				}
			}
		}
	}
	if !audioOK || !encoptOK || video && !videoOK {
		return encrypted, voip.ErrSignal
	}
	return encrypted, nil
}
func authenticatedPeerAlias(ctx context.Context, c *whatsmeow.Client, device, account types.JID) (types.JID, error) {
	if device.ToNonAD() == account.ToNonAD() {
		return types.JID{}, nil
	}
	if c == nil || c.Store == nil || c.Store.LIDs == nil || device.Server == account.Server {
		return types.JID{}, voip.ErrSignal
	}
	var mapped types.JID
	var err error
	switch device.Server {
	case types.DefaultUserServer:
		mapped, err = c.Store.LIDs.GetLIDForPN(ctx, device.ToNonAD())
	case types.HiddenUserServer:
		mapped, err = c.Store.LIDs.GetPNForLID(ctx, device.ToNonAD())
	default:
		return types.JID{}, voip.ErrSignal
	}
	if err != nil || mapped.ToNonAD() != account.ToNonAD() {
		return types.JID{}, voip.ErrSignal
	}
	return account.ToNonAD(), nil
}

// maybeStartNativeOutgoingMedia is reachable only from an explicit internal
// offer followed by a correlated remote accept and authenticated relay ACK.
// No incoming call is auto-accepted; no HTTP call route is enabled here.
func (w *WA) maybeStartNativeOutgoingMedia(client *whatsmeow.Client, tracker *waCallTracker, id string) {
	if tracker == nil || client == nil {
		return
	}
	w.mu.RLock()
	current := !w.closed && w.client == client && w.voipCalls == tracker
	w.mu.RUnlock()
	if !current {
		return
	}
	claim, ok := tracker.takeOutgoingMedia(w.ctx, id)
	if !ok {
		return
	}
	go func() {
		defer clear(claim.key[:])
		defer claim.ack.ClearSecrets()
		session, err := openNativeOutgoingMedia(client, claim)
		w.callPhase(id, "media-initialization", err)
		tracker.finishOutgoingMedia(claim, session, err)
	}()
}
func openNativeOutgoingMedia(client *whatsmeow.Client, claim *outgoingMediaClaim) (*voip.MediaSession, error) {
	if client == nil || client.Store == nil || !client.IsLoggedIn() || !client.IsConnected() || claim.ctx.Err() != nil {
		return nil, ErrDisconnected
	}
	own := claim.signal.Creator
	pn, lid := client.Store.GetJID(), client.Store.GetLID()
	if own != pn && own != lid {
		return nil, voip.ErrSignal
	}
	if claim.peer.ToNonAD() == pn.ToNonAD() || !lid.IsEmpty() && claim.peer.ToNonAD() == lid.ToNonAD() {
		return nil, voip.ErrSignal
	}
	ctx, stop := context.WithTimeout(claim.ctx, 10*time.Second)
	alias, err := authenticatedPeerAlias(ctx, client, claim.peer, claim.signal.Peer)
	if err != nil {
		stop()
		return nil, err
	}
	// Participant hints may omit our own device or include only other
	// companions. They cannot replace the exact store/offer/accept identity.
	encrypted, err := inspectAcceptMedia(claim.accept, claim.call.Snapshot().Video)
	if err != nil {
		stop()
		return nil, err
	}
	rx := claim.key
	if encrypted {
		if claim.acceptTime.IsZero() {
			stop()
			return nil, voip.ErrSignal
		}
		rx, err = (waVoIPSignal{client: client}).decryptCallKey(ctx, claim.peer, claim.accept, claim.acceptTime)
		if err != nil {
			stop()
			return nil, err
		}
	}
	stop()
	defer clear(rx[:])
	cfg, streams, err := voip.PlanMedia(claim.signal, own, claim.peer, alias, claim.key, rx, claim.call.Snapshot().Video)
	if err != nil {
		return nil, err
	}
	defer clear(cfg.SendCallKey[:])
	defer clear(cfg.ReceiveCallKey[:])
	// Select one usable authenticated candidate; do not replay the offer
	// or fabricate a candidate when FNA-only/unsupported endpoints arrive.
	var candidate *voip.RelayCandidate
	for i := range claim.ack.Candidates {
		c := &claim.ack.Candidates[i]
		if _, e := c.SCTPConfig(); e == nil && c.Address.Addr().Is4() {
			candidate = c
			break
		}
	}
	if candidate == nil {
		return nil, voip.ErrRelayUnavailable
	}
	codec, err := voipAudio.NewCodec(voipAudio.Options{})
	if err != nil {
		return nil, err
	}
	owned := false
	defer func() {
		if !owned {
			_ = codec.Close()
		}
	}()
	var relay *voip.RegisteredRelay
	if claim.early != nil {
		// Prefer the relay already registered while the phone rang. Updates are
		// scoped to the verified accepted device before media ownership transfers.
		select {
		case <-claim.ctx.Done():
			return nil, claim.ctx.Err()
		case <-claim.early.ready:
			relay = claim.early.relay
		case <-time.After(12 * time.Second):
			claim.early.cancel()
		}
		if relay != nil {
			if e := relay.UpdateStreams(streams); e != nil {
				_ = relay.Close()
				relay = nil
			}
		}
	}
	if relay == nil {
		relay, err = voip.DialRegisteredSCTPRelay(claim.ctx, *candidate, claim.ack, streams)
		if err != nil {
			return nil, err
		}
	}
	defer func() {
		if !owned {
			_ = relay.Close()
		}
	}()
	setup, cancel := context.WithTimeout(claim.ctx, 8*time.Second)
	err = relay.WaitAuthenticatedRegistration(setup)
	cancel()
	if err != nil {
		return nil, err
	}
	if claim.ctx.Err() != nil || claim.call.Snapshot().State != voip.Connecting {
		return nil, voip.ErrTransition
	}
	route := claim.signal
	route.Peer = claim.peer // route to accepted device, not the account-level alias
	// Stop ringing other devices only when their account mapping is already
	// verified. A same device under another PN/LID is never terminated.
	othersCtx, othersCancel := context.WithTimeout(claim.ctx, 4*time.Second)
	for _, other := range claim.otherDevices {
		if othersCtx.Err() != nil || other.Device == claim.peer.Device || other.ToNonAD() == pn.ToNonAD() || (!lid.IsEmpty() && other.ToNonAD() == lid.ToNonAD()) {
			continue
		}
		if _, e := authenticatedPeerAlias(othersCtx, client, other, claim.signal.Peer); e != nil {
			continue
		}
		loser := claim.signal
		loser.Peer = other
		if frame, e := voip.BuildTerminate(loser, "accepted_elsewhere"); e == nil {
			_ = (waVoIPSignal{client: client}).Send(othersCtx, frame)
		}
	}
	othersCancel()
	if claim.ctx.Err() != nil || claim.call.Snapshot().State != voip.Connecting {
		return nil, voip.ErrTransition
	}
	transport, err := voip.BuildAcceptedTransport(route)
	if err != nil {
		return nil, err
	}
	send, sendCancel := context.WithTimeout(claim.ctx, 5*time.Second)
	// Write exactly once. A transport error is not evidence of success.
	err = (waVoIPSignal{client: client}).Send(send, transport)
	sendCancel()
	if err != nil {
		return nil, errors.New("voip: accepted transport not confirmed for media initialization")
	}
	if mute, e := voip.BuildMute(route, false); e == nil {
		ctx, cancel := context.WithTimeout(claim.ctx, 5*time.Second)
		_ = (waVoIPSignal{client: client}).Send(ctx, mute)
		cancel()
	}
	session, err := voip.StartRegisteredMedia(claim.ctx, claim.call, relay, cfg, codec)
	if err != nil {
		return nil, err
	}
	owned = true
	return session, nil
}
