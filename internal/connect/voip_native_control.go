package connect

import (
	"context"
	"errors"
	"fmt"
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
	client, tracker, closed := w.client, w.voipCalls, w.closed
	w.mu.RUnlock()
	if closed || tracker == nil {
		return ErrDisconnected
	}
	claim, err := tracker.beginNativeEnd(id, decline)
	if err != nil {
		return err
	}
	if client == nil || !client.IsConnected() || !client.IsLoggedIn() {
		return errors.New("voip: ended locally; remote signaling unavailable")
	}
	job, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return sendNativeEnd(job, claim, reason, (waVoIPSignal{client: client}).Send)
}
func sendNativeEnd(ctx context.Context, claim nativeEndClaim, reason string, send func(context.Context, waBinary.Node) error) error {
	failures := 0
	for _, peer := range claim.targets {
		route := claim.signal
		route.Peer = peer
		var frame waBinary.Node
		var err error
		if claim.reject {
			frame, err = voip.BuildReject(route)
		} else {
			frame, err = voip.BuildTerminate(route, reason)
		}
		if err != nil || ctx.Err() != nil {
			failures++
			continue
		}
		if err = send(ctx, frame); err != nil {
			failures++
		}
	}
	if failures > 0 {
		return fmt.Errorf("voip: ended locally; %d remote termination writes unconfirmed", failures)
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
