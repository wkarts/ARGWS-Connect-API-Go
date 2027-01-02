package connect

import (
	"context"
	"errors"
	"sync"

	"connect-api-go/internal/voip"
	waBinary "go.mau.fi/whatsmeow/binary"
)

var errOfferCapacity = errors.New("voip: previous offer acknowledgements still pending; reconnect or wait before calling")
var errOfferUncertain = errors.New("voip: offer outcome uncertain; do not retry automatically")

// Native WhatsMeow's CancelResponse closes a channel that receiveResponse
// can concurrently send to *after* dropping its lock. Never call it from
// this adapter. Register before sending and keep a bounded outstanding slot
// until the native waiter delivers or the owning client lifetime ends.
// Context timeouts are not permission to silently retry an offer.
type offerAckGate struct {
	mu          sync.Mutex
	outstanding map[string]struct{}
	limit       int
	ctx         context.Context
	cancel      context.CancelFunc
}

func newOfferAckGate(parent context.Context, limit int) *offerAckGate {
	ctx, cancel := context.WithCancel(parent)
	return &offerAckGate{outstanding: make(map[string]struct{}), limit: limit, ctx: ctx, cancel: cancel}
}
func (g *offerAckGate) close() { g.cancel() }

type offerAckResult struct {
	ack voip.RelayAck
	err error
}

// AwaitOffer uses only the frame built by our native Signal adapter.
// wait is registered on the owning authenticated connection; send is called
// exactly once. Late acknowledgments are drained privately, not promoted
// to a successful call after the caller received an uncertain outcome.
func (g *offerAckGate) awaitOffer(ctx context.Context, frame waBinary.Node, callID string, wait func(string) <-chan *waBinary.Node, send func(context.Context, waBinary.Node) error) (voip.RelayAck, error) {
	var zero voip.RelayAck
	id, ok := frame.Attrs["id"].(string)
	children := frame.GetChildren()
	if !ok || id == "" || callID == "" || frame.Tag != "call" || len(children) != 1 || children[0].Tag != "offer" || children[0].Attrs["call-id"] != callID {
		return zero, voip.ErrSignal
	}
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	g.mu.Lock()
	if g.ctx.Err() != nil {
		g.mu.Unlock()
		return zero, ErrDisconnected
	}
	if len(g.outstanding) >= g.limit {
		g.mu.Unlock()
		return zero, errOfferCapacity
	}
	if _, exists := g.outstanding[id]; exists {
		g.mu.Unlock()
		return zero, voip.ErrSignal
	}
	g.outstanding[id] = struct{}{}
	native := wait(id)
	if native == nil {
		delete(g.outstanding, id)
		g.mu.Unlock()
		return zero, ErrDisconnected
	}
	g.mu.Unlock()
	// One drain goroutine per bounded native waiter. The result channel is
	// private and buffered; it is never closed by the caller.
	result := make(chan offerAckResult, 1)
	go func() {
		defer func() { g.mu.Lock(); delete(g.outstanding, id); g.mu.Unlock() }()
		select {
		case node, ok := <-native:
			if !ok || node == nil || node.Tag == "xmlstreamend" || node.Tag == "stream:error" {
				result <- offerAckResult{err: errOfferUncertain}
				return
			}
			ack, err := voip.ParseOfferRelayAck(*node, id, callID)
			// Parsing includes exact stanza/class/type, optional call ID and
			// authenticated relay fields. No raw node or key is logged.
			result <- offerAckResult{ack: ack, err: err}
		case <-g.ctx.Done():
			result <- offerAckResult{err: errOfferUncertain}
		}
	}()
	// Even a signaling error may occur after bytes reached the socket.
	// Leave its native waiter retained; never invoke CancelResponse.
	if err := send(ctx, frame); err != nil {
		return zero, errOfferUncertain
	}
	select {
	case r := <-result:
		if ctx.Err() != nil || g.ctx.Err() != nil {
			return zero, errOfferUncertain
		}
		return r.ack, r.err
	case <-ctx.Done():
		return zero, errOfferUncertain
	case <-g.ctx.Done():
		return zero, errOfferUncertain
	}
}

// A call-control ACK confirms that the WhatsApp signaling server accepted
// this exact stanza, not that the remote phone has displayed the new state.
// Reuse the bounded native waiter lifetime; no CancelResponse race and no
// automatic duplicate termination on an uncertain outcome.
var errEndUnconfirmed = errors.New("voip: remote termination signaling unconfirmed")

func (g *offerAckGate) awaitEnd(ctx context.Context, frame waBinary.Node, wait func(string) <-chan *waBinary.Node, send func(context.Context, waBinary.Node) error) error {
	id, ok := frame.Attrs["id"].(string)
	children := frame.GetChildren()
	if !ok || id == "" || frame.Tag != "call" || len(children) != 1 || (children[0].Tag != "terminate" && children[0].Tag != "reject") {
		return voip.ErrSignal
	}
	callID, ok := children[0].Attrs["call-id"].(string)
	if !ok || callID == "" {
		return voip.ErrSignal
	}
	kind := children[0].Tag
	if ctx.Err() != nil {
		return errEndUnconfirmed
	}
	g.mu.Lock()
	if g.ctx.Err() != nil {
		g.mu.Unlock()
		return errEndUnconfirmed
	}
	// Termination must not be suppressed merely by a saturated ACK budget.
	// Send this exact safe control once without a waiter and report uncertainty.
	if len(g.outstanding) >= g.limit {
		g.mu.Unlock()
		_ = send(ctx, frame)
		return errEndUnconfirmed
	}
	if _, exists := g.outstanding[id]; exists {
		g.mu.Unlock()
		return voip.ErrSignal
	}
	g.outstanding[id] = struct{}{}
	native := wait(id)
	if native == nil {
		delete(g.outstanding, id)
		g.mu.Unlock()
		return errEndUnconfirmed
	}
	g.mu.Unlock()
	result := make(chan error, 1)
	go func() {
		defer func() { g.mu.Lock(); delete(g.outstanding, id); g.mu.Unlock() }()
		select {
		case n, ok := <-native:
			if !ok || n == nil || n.Tag != "ack" || n.Attrs["id"] != id || n.Attrs["class"] != "call" {
				result <- errEndUnconfirmed
				return
			}
			// Some call control ACKs omit type. Exact fresh ID on owning
			// socket + class is sufficient; a present contrary type is not.
			if v, exists := n.Attrs["type"]; exists && v != kind {
				result <- errEndUnconfirmed
				return
			}
			if v, exists := n.Attrs["call-id"]; exists && v != callID {
				result <- errEndUnconfirmed
				return
			}
			if _, exists := n.Attrs["error"]; exists {
				result <- errEndUnconfirmed
				return
			}
			result <- nil
		case <-g.ctx.Done():
			result <- errEndUnconfirmed
		}
	}()
	if send(ctx, frame) != nil {
		return errEndUnconfirmed
	}
	select {
	case e := <-result:
		if ctx.Err() != nil || g.ctx.Err() != nil {
			return errEndUnconfirmed
		}
		return e
	case <-ctx.Done():
		return errEndUnconfirmed
	case <-g.ctx.Done():
		return errEndUnconfirmed
	}
}
