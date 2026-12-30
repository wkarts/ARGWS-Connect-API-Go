package connect

import (
	"context"
	"errors"
	"strings"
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

// A remote answer is correlated to an exact offer by the tracker before
// this parser runs. The Node reference retains the already offered video
// type and v2 key derivation even when the accept omits media descriptors.
// This is NOT used to validate incoming offers, which remain strict.
// Omission inherits the specific supported offers; explicit incompatible
// codec/keygen is rejected, and an encrypted answer must still decrypt.
type mediaStageError struct {
	code  string
	cause error
}

func (e *mediaStageError) Error() string      { return "voip: media stage " + e.code }
func (e *mediaStageError) Unwrap() error      { return e.cause }
func mediaStage(code string, err error) error { return &mediaStageError{code: code, cause: err} }
func callFailureCode(err error) string {
	var stage *mediaStageError
	if errors.As(err, &stage) {
		return stage.code
	}
	return voip.RelayFailureCode(err)
}
func inspectOutgoingAcceptMedia(n waBinary.Node, video bool) (bool, error) {
	if n.Tag != "accept" || !boundedOffer(n) {
		return false, mediaStage("accept-shape", voip.ErrSignal)
	}
	var encrypted, audioExplicit, audioOK, videoExplicit, videoOK bool
	for _, c := range n.GetChildren() {
		switch c.Tag {
		case "audio":
			audioExplicit = true
			enc, hasEnc := c.Attrs["enc"]
			rate, hasRate := c.Attrs["rate"]
			encText, _ := enc.(string)
			// Absent fields retain the offered 16k Opus path; an explicit
			// other codec/rate does not silently downgrade the session.
			codecOK := !hasEnc || enc == "" || strings.EqualFold(encText, "opus")
			rateOK := !hasRate || rate == "" || rate == "16000"
			audioOK = audioOK || (codecOK && rateOK)
		case "video":
			if !video {
				continue
			}
			// Some answers acknowledge video with a bare tag. It carries
			// no contrary selection; explicit enc must be H.264.
			if v, ok := c.Attrs["enc"]; ok && v != "" {
				videoExplicit = true
				enc, _ := v.(string)
				videoOK = videoOK || strings.EqualFold(enc, "h.264") || strings.EqualFold(enc, "h264")
			}
		case "encopt":
			if v, ok := c.Attrs["keygen"]; ok && v != "2" {
				return false, mediaStage("accept-keygen", voip.ErrSignal)
			}
		case "enc":
			encrypted = true
		case "destination":
			for _, d := range c.GetChildren() {
				for _, x := range d.GetChildren() {
					if x.Tag == "enc" {
						encrypted = true
					}
				}
			}
		}
	}
	if audioExplicit && !audioOK {
		return encrypted, mediaStage("accept-audio-codec", voip.ErrSignal)
	}
	if videoExplicit && !videoOK {
		return encrypted, mediaStage("accept-video-codec", voip.ErrSignal)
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

// verifiedVideoPeers limits expansion to the already addressed peer account
// and local PN/LID mappings. Never subscribe to another account merely because
// its JID occurred in the relay ACK. No extra network queries are required.
func verifiedVideoPeers(ctx context.Context, client *whatsmeow.Client, account, selected types.JID, candidates []types.JID) []voip.VerifiedVideoPeer {
	if client == nil || client.Store == nil {
		return nil
	}
	pn, lid := client.Store.GetJID(), client.Store.GetLID()
	seen := map[types.JID]bool{selected: true}
	list := append([]types.JID(nil), candidates...)
	// The same accepted device may have distinct verified PN and LID stream IDs.
	if client.Store.LIDs != nil {
		var mapped types.JID
		var err error
		switch selected.Server {
		case types.DefaultUserServer:
			mapped, err = client.Store.LIDs.GetLIDForPN(ctx, selected.ToNonAD())
		case types.HiddenUserServer:
			mapped, err = client.Store.LIDs.GetPNForLID(ctx, selected.ToNonAD())
		}
		if err == nil && !mapped.IsEmpty() {
			mapped.Device = selected.Device
			list = append([]types.JID{mapped}, list...)
		}
	}
	var out []voip.VerifiedVideoPeer
	for _, d := range list {
		if ctx.Err() != nil || len(out) >= 6 {
			break
		}
		if seen[d] || d.IsEmpty() || d.ToNonAD() == pn.ToNonAD() || (!lid.IsEmpty() && d.ToNonAD() == lid.ToNonAD()) {
			continue
		}
		seen[d] = true
		alias, err := authenticatedPeerAlias(ctx, client, d, account)
		if err == nil {
			out = append(out, voip.VerifiedVideoPeer{Device: d, Alias: alias})
		}
	}
	return out
}

func expandNativeVideoPlan(ctx context.Context, client *whatsmeow.Client, cfg voip.MediaConfig, hints []types.JID) (voip.MediaConfig, voip.RelayStreams) {
	if cfg.PeerVideo == 0 {
		return cfg, cfg.Streams
	}
	bounded, stop := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer stop()
	peers := verifiedVideoPeers(bounded, client, cfg.Signal.Peer, cfg.PeerDevice, hints)
	planned, streams, err := voip.WithVerifiedVideoPeers(cfg, peers)
	if err != nil {
		return cfg, cfg.Streams
	}
	return planned, streams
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
		session, err := openNativeOutgoingMedia(client, claim, func(mode, phase string, e error) { w.callRelayPhase(id, mode, phase, e) })
		w.callPhase(id, "media-initialization", err, claim.call.Snapshot().Video)
		if tracker.finishOutgoingMedia(claim, session, err) && claim.call.Snapshot().Video {
			w.watchNativeVideoMedia(id, session)
		}
	}()
}
func openNativeOutgoingMedia(client *whatsmeow.Client, claim *outgoingMediaClaim, report voip.RelayAttemptReporter) (*voip.MediaSession, error) {
	if client == nil || client.Store == nil || !client.IsLoggedIn() || !client.IsConnected() || claim.ctx.Err() != nil {
		return nil, mediaStage("media-disconnected", ErrDisconnected)
	}
	own := claim.signal.Creator
	pn, lid := client.Store.GetJID(), client.Store.GetLID()
	if own != pn && own != lid {
		return nil, mediaStage("media-own-device", voip.ErrSignal)
	}
	if claim.peer.ToNonAD() == pn.ToNonAD() || !lid.IsEmpty() && claim.peer.ToNonAD() == lid.ToNonAD() {
		return nil, mediaStage("media-peer-self", voip.ErrSignal)
	}
	ctx, stop := context.WithTimeout(claim.ctx, 10*time.Second)
	alias, err := authenticatedPeerAlias(ctx, client, claim.peer, claim.signal.Peer)
	if err != nil {
		stop()
		return nil, mediaStage("media-peer-alias", err)
	}
	// Participant hints may omit our own device or include only other
	// companions. They cannot replace the exact store/offer/accept identity.
	encrypted, err := inspectOutgoingAcceptMedia(claim.accept, claim.call.Snapshot().Video)
	if err != nil {
		stop()
		return nil, err
	}
	rx := claim.key
	if encrypted {
		if claim.acceptTime.IsZero() {
			stop()
			return nil, mediaStage("accept-key-timestamp", voip.ErrSignal)
		}
		rx, err = (waVoIPSignal{client: client}).decryptCallKey(ctx, claim.peer, claim.accept, claim.acceptTime)
		if err != nil {
			stop()
			return nil, mediaStage("accept-key-decrypt", err)
		}
	}
	stop()
	defer clear(rx[:])
	cfg, streams, err := voip.PlanMedia(claim.signal, own, claim.peer, alias, claim.key, rx, claim.call.Snapshot().Video)
	if err != nil {
		return nil, mediaStage("media-plan", err)
	}
	if claim.call.Snapshot().Video {
		hints := append(append([]types.JID(nil), claim.otherDevices...), claim.ack.Participants...)
		cfg, streams = expandNativeVideoPlan(claim.ctx, client, cfg, hints)
	}
	defer clear(cfg.SendCallKey[:])
	defer clear(cfg.ReceiveCallKey[:])
	codec, err := voipAudio.NewCodec(voipAudio.Options{})
	if err != nil {
		return nil, mediaStage("media-codec-init", err)
	}
	owned := false
	defer func() {
		if !owned {
			_ = codec.Close()
		}
	}()
	var relay voip.RegisteredMediaRelay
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
		relay, err = voip.DialCallRegisteredRelay(claim.ctx, claim.ack, streams, claim.call.Snapshot().Video, report)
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
		return nil, mediaStage("media-accepted-transport", errors.New("voip: accepted transport not confirmed for media initialization"))
	}
	if mute, e := voip.BuildMute(route, false); e == nil {
		ctx, cancel := context.WithTimeout(claim.ctx, 5*time.Second)
		_ = (waVoIPSignal{client: client}).Send(ctx, mute)
		cancel()
	}
	session, err := voip.StartRegisteredMedia(claim.ctx, claim.call, relay, cfg, codec)
	if err != nil {
		return nil, mediaStage("media-session-start", err)
	}
	owned = true
	return session, nil
}

// Report bounded coarse counters only; this never includes RTP payload,
// SSRC, phone/identity or cryptographic material. Stop with the media session.
func (w *WA) watchNativeVideoMedia(id string, session *voip.MediaSession) {
	if session == nil || w.emit == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		emit := func() {
			stats := session.Stats()
			data := Object{"callId": id, "phase": "video-receive", "outcome": "ok", "videoRTP": stats.VideoRTP, "videoAuthenticated": stats.VideoAuthenticated, "videoAuthFailed": stats.VideoAuthFailed, "videoFrames": stats.VideoReceived, "videoFramesQueued": stats.VideoFramesQueued, "videoTimestampFrames": stats.VideoTimestampFrames, "videoAssemblyGaps": stats.VideoAssemblyGaps, "videoDamagedUnits": stats.VideoDamagedUnits, "videoAwaitIDR": stats.VideoAwaitIDR, "videoLatePackets": stats.VideoLatePackets, "videoReorderBuffered": stats.VideoReorderBuffered, "videoReorderExpired": stats.VideoReorderExpired, "videoQueueDrops": stats.VideoQueueDrops, "videoStreamSwitches": stats.VideoStreamSwitches, "videoRTX": stats.VideoRTX, "videoFeedback": stats.VideoFeedback, "videoReplay": stats.VideoReplay, "registeredRelays": stats.RegisteredRelays, "videoNALSingle": stats.VideoNALSingle, "videoNALSTAP": stats.VideoNALSTAP, "videoNALFU": stats.VideoNALFU, "videoNALOther": stats.VideoNALOther, "videoKeyframeHints": stats.VideoKeyframeHints, "videoKeyframesAssembled": stats.VideoKeyframesAssembled, "videoIncompleteFU": stats.VideoIncompleteFU, "videoMalformedNAL": stats.VideoMalformedNAL, "videoFragmentMismatch": stats.VideoFragmentMismatch, "videoFeedbackTargets": stats.VideoFeedbackTargets}
			e := Event{Name: "internal.call.diagnostic", Data: data}
			if w.callEvents != nil {
				w.callEvents.diagnostic(e)
			} else {
				w.emit(e)
			}
		}
		for n := 0; n < 4; n++ {
			select {
			case <-ticker.C:
				emit()
			case <-session.Done():
				emit()
				return
			}
		}
		<-session.Done()
		emit()
	}()
}
