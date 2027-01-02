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

// inspectIncomingMedia requires the exact v2 16k codec path and an encrypted
// offer key. The offer is not decrypted or accepted from an event callback.
func inspectIncomingMedia(n waBinary.Node, video bool) error {
	if n.Tag != "offer" || !boundedOffer(n) {
		return voip.ErrSignal
	}
	copy := cloneCallNode(n)
	copy.Tag = "accept"
	encrypted, err := inspectAcceptMedia(copy, video)
	if err != nil || !encrypted {
		return voip.ErrSignal
	}
	return nil
}

// sendIncomingControl serializes explicit acceptance. Every send is once
// only, and local Connecting is committed only after the actual accept write
// succeeds and this claim is still current. Tests inject a local sender.
func sendIncomingControl(ctx context.Context, route voip.SignalID, ack voip.RelayAck, own types.JID, video bool, available func() bool, accepted func() error, send func(context.Context, waBinary.Node) error) error {
	if ctx == nil || ctx.Err() != nil || !available() {
		return voip.ErrTransition
	}
	pre, err := voip.BuildPreaccept(route)
	if err != nil {
		return err
	}
	mute, err := voip.BuildMute(route, false)
	if err != nil {
		return err
	}
	transport, err := voip.BuildAcceptedTransport(route)
	if err != nil {
		return err
	}
	accept, err := voip.BuildAccept(route, video)
	if err != nil {
		return err
	}
	frames := []waBinary.Node{pre}
	latency, err := voip.BuildRelayLatency(route, ack, []types.JID{own, route.Peer})
	if err == nil {
		frames = append(frames, latency)
	} else if !errors.Is(err, voip.ErrRelayUnavailable) {
		return err
	}
	frames = append(frames, mute, transport, accept)
	for _, frame := range frames {
		if ctx.Err() != nil || !available() {
			return voip.ErrTransition
		}
		if err = send(ctx, frame); err != nil {
			return errors.New("voip: incoming signaling write not confirmed; no retry")
		}
	}
	if ctx.Err() != nil || !available() {
		return voip.ErrTransition
	}
	return accepted()
}

// acceptNativeIncoming is a private explicit command, not invoked by event
// handling. HTTP media routes remain disabled pending end-to-end parity.
func (w *WA) acceptNativeIncoming(ctx context.Context, id string) (*voip.MediaSession, error) {
	if ctx == nil || ctx.Err() != nil || w.setting("rejectCall") {
		return nil, voip.ErrTransition
	}
	w.mu.RLock()
	client, tracker, closed := w.client, w.voipCalls, w.closed
	w.mu.RUnlock()
	if closed || client == nil || tracker == nil {
		return nil, ErrDisconnected
	}
	claim, err := tracker.takeIncomingMedia(w.ctx, id)
	if err != nil {
		return nil, err
	}
	// Cancel setup if the explicit request is cancelled, but don't bind the
	// successful ongoing media to the request's lifetime.
	stop := context.AfterFunc(ctx, claim.cancel)
	defer stop()
	defer claim.ack.ClearSecrets()
	session, err := openNativeIncomingMedia(client, tracker, claim, func(mode, phase string, e error) { w.callRelayPhase(id, mode, phase, e) })
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if !tracker.finishIncomingMedia(claim, session, err) {
		if err == nil {
			err = voip.ErrTransition
		}
		return nil, err
	}
	if claim.call.Snapshot().Video {
		w.watchNativeVideoMedia(id, session)
	}
	return session, nil
}

func openNativeIncomingMedia(client *whatsmeow.Client, tracker *waCallTracker, claim *incomingMediaClaim, report voip.RelayAttemptReporter) (*voip.MediaSession, error) {
	if client == nil || client.Store == nil || !client.IsLoggedIn() || !client.IsConnected() || !tracker.incomingAvailable(claim) {
		return nil, ErrDisconnected
	}
	pn, lid := client.Store.GetJID(), client.Store.GetLID()
	own := lid
	if own.IsEmpty() {
		own = pn
	}
	if own.IsEmpty() || claim.peer.ToNonAD() == pn.ToNonAD() || (!lid.IsEmpty() && claim.peer.ToNonAD() == lid.ToNonAD()) {
		return nil, voip.ErrSignal
	}
	if claim.offerTime.IsZero() {
		return nil, voip.ErrSignal
	}
	video := claim.call.Snapshot().Video
	if err := inspectIncomingMedia(claim.offer, video); err != nil {
		return nil, err
	}
	setup, stop := context.WithTimeout(claim.ctx, 10*time.Second)
	// The selected caller and paired native credentials determine the
	// devices even when the authenticated relay omits participants.
	// An announcement never authorizes replacing either device.
	key, err := (waVoIPSignal{client: client}).decryptCallKey(setup, claim.peer, claim.offer, claim.offerTime)
	stop()
	if err != nil {
		return nil, err
	}
	defer clear(key[:])
	cfg, streams, err := voip.PlanMedia(claim.signal, own, claim.peer, types.JID{}, key, key, video)
	if err != nil {
		return nil, err
	}
	if video {
		cfg, streams = expandNativeVideoPlan(claim.ctx, client, cfg, claim.ack.Participants)
	}
	defer clear(cfg.SendCallKey[:])
	defer clear(cfg.ReceiveCallKey[:])
	// Prepare all resources that can fail locally before answering.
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
	route := claim.signal
	route.Peer = claim.peer
	adapter := waVoIPSignal{client: client}
	sigCtx, cancelSig := context.WithTimeout(claim.ctx, 10*time.Second)
	err = sendIncomingControl(sigCtx, route, claim.ack, own, video,
		func() bool { return tracker.incomingAvailable(claim) },
		func() error { return tracker.markIncomingAccepted(claim) },
		adapter.Send)
	cancelSig()
	if err != nil {
		return nil, err
	}
	// The wire accept was sent once. If media setup fails, make exactly
	// one best-effort termination (only while this claim is still alive).
	defer func() {
		if !owned && claim.ctx.Err() == nil && claim.call.Snapshot().State == voip.Connecting {
			if frame, e := voip.BuildTerminate(route, "failed"); e == nil {
				ctx, cancel := context.WithTimeout(claim.ctx, 3*time.Second)
				_ = adapter.Send(ctx, frame)
				cancel()
			}
		}
	}()
	relay, err := voip.DialCallRegisteredRelay(claim.ctx, claim.ack, streams, video, report)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !owned {
			_ = relay.Close()
		}
	}()
	reg, stopReg := context.WithTimeout(claim.ctx, 8*time.Second)
	err = relay.WaitAuthenticatedRegistration(reg)
	stopReg()
	if err != nil {
		return nil, err
	}
	session, err := voip.StartRegisteredMedia(claim.ctx, claim.call, relay, cfg, codec)
	if err != nil {
		return nil, err
	}
	owned = true
	return session, nil
}
