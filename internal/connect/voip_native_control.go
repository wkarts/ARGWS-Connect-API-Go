package connect

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"connect-api-go/internal/voip"
	waBinary "go.mau.fi/whatsmeow/binary"
)

// Native controls are instance-scoped through the owning WA object and are
// not public routes yet. They retain local safety if signaling is uncertain.
func (w *WA) endNativeCall(ctx context.Context, id, reason string, decline bool) error {
	if ctx == nil || ctx.Err() != nil {
		return voip.ErrTransition
	}
	// Validate the requested reason before any local side effects.
	switch reason {
	case "", "hangup", "timeout", "busy", "rejected", "failed":
	default:
		return voip.ErrSignal
	}
	w.mu.RLock()
	client, tracker, gate, closed := w.client, w.voipCalls, w.offerAcks, w.closed
	w.mu.RUnlock()
	if closed || tracker == nil {
		return ErrDisconnected
	}
	claim, err := tracker.beginNativeEnd(id, decline)
	if err != nil {
		return err
	}
	confirmed := false
	defer func() { tracker.finishNativeEnd(claim, confirmed) }()
	if claim.media != nil {
		claim.media.PrepareEnd()
	}
	if client == nil || gate == nil || !client.IsConnected() || !client.IsLoggedIn() {
		w.callPhase(id, "end-signal", mediaStage("end-unconfirmed", errEndUnconfirmed))
		return errEndUnconfirmed
	}
	// Closing the Manager capture or its HTTP request cannot cancel an
	// already accepted hangup. Use only the owning client generation and
	// bounded signaling lifetime, never a new or unrelated connection.
	job, cancel := context.WithTimeout(w.ctx, 8*time.Second)
	defer cancel()
	adapter := waVoIPSignal{client: client}
	err = sendNativeEnd(job, claim, reason, func(ctx context.Context, frame waBinary.Node) error {
		w.mu.RLock()
		current := !w.closed && w.client == client && w.voipCalls == tracker && w.offerAcks == gate
		w.mu.RUnlock()
		if !current {
			return errEndUnconfirmed
		}
		return gate.awaitEnd(ctx, frame, func(id string) <-chan *waBinary.Node { return client.DangerousInternals().WaitResponse(id) }, adapter.Send)
	})
	if err != nil && !tracker.remoteEndObserved(claim) {
		w.callPhase(id, "end-signal", mediaStage("end-unconfirmed", err))
		return err
	}
	confirmed = true
	w.callPhase(id, "end-signal", nil)
	return nil
}
func sendNativeEnd(ctx context.Context, claim nativeEndClaim, reason string, send func(context.Context, waBinary.Node) error) error {
	// Each exact route receives precisely one stanza. Normal end matches the
	// original Node format (duration fields and no "hangup" reason attribute).
	// A silent/slow companion must not delay signaling to other offered devices.
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	results := make(chan error, len(claim.targets))
	for _, peer := range claim.targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				results <- errEndUnconfirmed
				return
			}
			defer func() { <-sem }()
			route := claim.signal
			route.Peer = peer
			var frame waBinary.Node
			var err error
			if claim.reject {
				frame, err = voip.BuildReject(route)
			} else {
				frame, err = voip.BuildNormalTerminate(route, claim.durationMS)
			}
			if err == nil {
				target, stop := context.WithTimeout(ctx, 3*time.Second)
				err = send(target, frame)
				stop()
			}
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	failures := 0
	for e := range results {
		if e != nil {
			failures++
		}
	}
	if failures > 0 {
		return fmt.Errorf("%w: %d remote termination acknowledgements missing", errEndUnconfirmed, failures)
	}
	return nil
}
func (w *WA) muteNativeCall(ctx context.Context, id string, muted bool) error {
	if ctx == nil || ctx.Err() != nil {
		return voip.ErrTransition
	}
	w.mu.RLock()
	client, tracker, closed := w.client, w.voipCalls, w.closed
	w.mu.RUnlock()
	if closed || tracker == nil || client == nil {
		return ErrDisconnected
	}
	route, media, err := tracker.activeNativeMedia(id)
	if err != nil {
		return err
	}
	frame, err := voip.BuildMute(route, muted)
	if err != nil {
		return err
	}
	// The local capture state is authoritative for privacy. Never unmute
	// automatically because the remote signaling write failed.
	if err = media.SetMuted(muted); err != nil {
		return err
	}
	job, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err = (waVoIPSignal{client: client}).Send(job, frame); err != nil {
		return errors.New("voip: local mute state applied; remote signaling unconfirmed")
	}
	return nil
}
