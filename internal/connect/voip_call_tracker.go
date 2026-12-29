package connect

import (
	"errors"
	"sync"
	"time"

	"connect-api-go/internal/voip"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

const maxTrackedVoIPCalls = 8
const voipOfferRetention = 2 * time.Minute

// Runtime state is per WA client generation, not global across tenants.
// Only the actual authenticated WhatsMeow event path may call observe.
// Raw keys, offers/ACK and relay candidates never become REST/event fields.
type trackedVoIPCall struct {
	signal            voip.SignalID
	call              *voip.Call
	creatorAliases    map[types.JID]bool
	allowedDevices    map[types.JID]bool
	incomingOffer     *waBinary.Node
	selectedDevice    types.JID
	preaccepted       map[types.JID]bool
	rejected          map[types.JID]bool
	acceptedBeforeAck types.JID
	offerUncertain    bool
	relay             *voip.RelayAck
	created           time.Time
}
type waCallTracker struct {
	mu    sync.Mutex
	calls map[string]*trackedVoIPCall
	now   func() time.Time
}

func newWACallTracker() *waCallTracker {
	return &waCallTracker{calls: map[string]*trackedVoIPCall{}, now: time.Now}
}
func (t *waCallTracker) prune() {
	for id, r := range t.calls {
		view := r.call.Snapshot()
		if view.State == voip.Ended || ((view.State == voip.Initiating || view.State == voip.Ringing || view.State == voip.IncomingRinging) && t.now().Sub(r.created) > voipOfferRetention) {
			delete(t.calls, id)
		}
	}
}
func creatorSet(primary types.JID, verifiedAlt types.JID) map[types.JID]bool {
	result := map[types.JID]bool{primary.ToNonAD(): true}
	if !verifiedAlt.IsEmpty() {
		result[verifiedAlt.ToNonAD()] = true
	}
	return result
}
func (t *waCallTracker) incoming(meta types.BasicCallMeta, offer *waBinary.Node, verifiedCreatorAlt types.JID) (*trackedVoIPCall, error) {
	if offer == nil || !boundedOffer(*offer) || offer.Tag != "offer" || !meta.GroupJID.IsEmpty() || meta.CallID == "" || meta.From.IsEmpty() || meta.CallCreator.IsEmpty() || offer.Attrs["call-id"] != meta.CallID || offer.Attrs["call-creator"] != meta.CallCreator {
		return nil, voip.ErrSignal
	}
	creators := creatorSet(meta.CallCreator, verifiedCreatorAlt)
	if !creators[meta.From.ToNonAD()] {
		return nil, voip.ErrSignal
	}
	video := false
	for _, child := range offer.GetChildren() {
		if child.Tag == "video" {
			video = true
		}
	}
	signal := voip.SignalID{Call: meta.CallID, Creator: meta.CallCreator, Peer: meta.From.ToNonAD()}
	call, err := voip.NewIncoming(signal, video)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	if old := t.calls[meta.CallID]; old != nil {
		return nil, errors.New("voip: duplicate call offer")
	}
	if len(t.calls) >= maxTrackedVoIPCalls {
		return nil, errors.New("voip: call capacity reached")
	}
	entry := &trackedVoIPCall{signal: signal, call: call, creatorAliases: creators, allowedDevices: map[types.JID]bool{meta.From: true}, incomingOffer: offer, selectedDevice: meta.From, created: t.now(), preaccepted: map[types.JID]bool{}, rejected: map[types.JID]bool{}}
	t.calls[meta.CallID] = entry
	return entry, nil
}
func (t *waCallTracker) outgoing(signal voip.SignalID, frame waBinary.Node, video bool, verifiedOwnAlt types.JID) (*trackedVoIPCall, error) {
	children := frame.GetChildren()
	if frame.Tag != "call" || len(children) != 1 || children[0].Tag != "offer" || children[0].Attrs["call-id"] != signal.Call || children[0].Attrs["call-creator"] != signal.Creator || frame.Attrs["to"] != signal.Peer {
		return nil, voip.ErrSignal
	}
	allowed := map[types.JID]bool{}
	for _, n := range children[0].GetChildren() {
		if n.Tag != "destination" {
			continue
		}
		for _, d := range n.GetChildren() {
			jid, ok := d.Attrs["jid"].(types.JID)
			if !ok || jid.IsEmpty() || (jid.Server != types.DefaultUserServer && jid.Server != types.HiddenUserServer) || allowed[jid] {
				return nil, voip.ErrSignal
			}
			allowed[jid] = true
		}
	}
	if len(allowed) == 0 || len(allowed) > 100 {
		return nil, voip.ErrSignal
	}
	call, err := voip.NewOutgoing(signal, video)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	if t.calls[signal.Call] != nil || len(t.calls) >= maxTrackedVoIPCalls {
		return nil, errors.New("voip: call capacity reached or duplicate")
	}
	entry := &trackedVoIPCall{signal: signal, call: call, creatorAliases: creatorSet(signal.Creator, verifiedOwnAlt), allowedDevices: allowed, created: t.now(), preaccepted: map[types.JID]bool{}, rejected: map[types.JID]bool{}}
	t.calls[signal.Call] = entry
	return entry, nil
}
func (t *waCallTracker) acknowledge(callID string, ack voip.RelayAck, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[callID]
	if r == nil || r.call.Snapshot().State != voip.Initiating {
		return
	}
	if err != nil {
		r.offerUncertain = true
		return
	}
	if r.call.Transition("offer-sent", r.signal) != nil {
		return
	}
	r.relay = &ack
	if !r.acceptedBeforeAck.IsEmpty() {
		if r.call.Transition("remote-accepted", r.signal) == nil {
			r.selectedDevice = r.acceptedBeforeAck
		}
	}
}
func (t *waCallTracker) observe(event string, meta types.BasicCallMeta) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	r := t.calls[meta.CallID]
	if r == nil || !meta.GroupJID.IsEmpty() || !r.creatorAliases[meta.CallCreator.ToNonAD()] || !r.allowedDevices[meta.From] {
		return false
	}
	state := r.call.Snapshot()
	if !r.selectedDevice.IsEmpty() && meta.From != r.selectedDevice {
		return false
	}
	switch event {
	case "preaccept":
		if state.Incoming || (state.State != voip.Initiating && state.State != voip.Ringing) {
			return false
		}
		r.preaccepted[meta.From] = true
		return true // deliberately not Active or Connecting
	case "accept":
		if state.Incoming {
			return false
		}
		if state.State == voip.Initiating {
			if r.offerUncertain || (!r.acceptedBeforeAck.IsEmpty() && r.acceptedBeforeAck != meta.From) {
				return false
			}
			r.acceptedBeforeAck = meta.From
			return true
		}
		if r.call.Transition("remote-accepted", r.signal) != nil {
			return false
		}
		r.selectedDevice = meta.From
		return true
	case "reject":
		r.rejected[meta.From] = true
		if len(r.rejected) != len(r.allowedDevices) && r.selectedDevice.IsEmpty() {
			return true
		}
		if state.State == voip.Initiating {
			if r.call.Transition("terminated", r.signal) != nil {
				return false
			}
		} else if r.call.Transition("rejected", r.signal) != nil {
			return false
		}
		r.incomingOffer = nil
		r.relay = nil
		return true
	case "terminate":
		if r.call.Transition("terminated", r.signal) != nil {
			return false
		}
		r.incomingOffer = nil
		r.relay = nil
		return true
	case "transport", "relaylatency":
		// Authenticated event belongs to the call; media is not accepted merely
		// because a transport or relay-latency node was received.
		return true
	}
	return false
}
func (t *waCallTracker) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range t.calls {
		_ = r.call.Transition("connection-lost", r.signal)
		r.incomingOffer = nil
		r.relay = nil
	}
	t.calls = map[string]*trackedVoIPCall{}
}

// A tracked incoming offer has bounded private material even if a
// malformed authenticated call stanza is excessively nested.
func boundedOffer(root waBinary.Node) bool {
	count, total := 0, 0
	var walk func(waBinary.Node, int) bool
	walk = func(n waBinary.Node, depth int) bool {
		count++
		if count > 512 || depth > 12 || len(n.Tag) > 128 || len(n.Attrs) > 64 {
			return false
		}
		total += len(n.Tag)
		for k, v := range n.Attrs {
			if len(k) > 128 {
				return false
			}
			total += len(k)
			switch v := v.(type) {
			case string:
				total += len(v)
			case types.JID:
				total += len(v.String())
			default:
				total += 16
			}
		}
		switch x := n.Content.(type) {
		case []byte:
			total += len(x)
		case string:
			total += len(x)
		case []waBinary.Node:
			for _, c := range x {
				if !walk(c, depth+1) {
					return false
				}
			}
		}
		return total <= 1<<20
	}
	return walk(root, 0)
}
