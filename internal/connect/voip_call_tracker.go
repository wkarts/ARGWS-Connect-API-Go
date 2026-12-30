package connect

import (
	"context"
	"errors"
	"sort"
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
	deviceAliases     map[types.JID]types.JID
	incomingOffer     *waBinary.Node
	incomingTime      time.Time
	selectedDevice    types.JID
	preaccepted       map[types.JID]bool
	rejected          map[types.JID]bool
	acceptedBeforeAck types.JID
	offerUncertain    bool
	relay             *voip.RelayAck
	offerKey          [32]byte
	hasOfferKey       bool
	acceptNode        *waBinary.Node
	acceptTime        time.Time
	mediaStarting     bool
	ending            bool
	remoteEnded       bool
	early             *outgoingEarlyRelay
	initialSignalSent bool
	mediaCancel       context.CancelFunc
	mediaExpiry       *time.Timer
	autoEnd           *time.Timer
	media             *voip.MediaSession
	created           time.Time
}
type waCallTracker struct {
	mu            sync.Mutex
	calls         map[string]*trackedVoIPCall
	now           func() time.Time
	limit         int
	retired       bool
	finished      map[string]time.Time
	terminalViews map[string]Object
	observeEvent  func(voip.SignalID, voip.Snapshot, bool)
}

func newWACallTracker() *waCallTracker {
	return &waCallTracker{calls: map[string]*trackedVoIPCall{}, now: time.Now, limit: maxTrackedVoIPCalls}
}
func (t *waCallTracker) rememberFinished(id string) {
	if t.observeEvent == nil {
		return
	}
	if t.finished == nil {
		t.finished = map[string]time.Time{}
	}
	t.finished[id] = t.now().Add(voipOfferRetention)
}
func (t *waCallTracker) prune() {
	now := t.now()
	for id, until := range t.finished {
		if !now.Before(until) {
			delete(t.finished, id)
			delete(t.terminalViews, id)
		}
	}
	for id, r := range t.calls {
		view := r.call.Snapshot()
		if view.State == voip.Ended || ((view.State == voip.Initiating || view.State == voip.Ringing || view.State == voip.IncomingRinging) && t.now().Sub(r.created) > voipOfferRetention) {
			if view.State != voip.Ended {
				_ = r.call.Transition("timeout", r.signal)
			}
			r.releasePrivate()
			if t.observeEvent != nil {
				if t.terminalViews == nil {
					t.terminalViews = map[string]Object{}
				}
				if len(t.terminalViews) >= 64 {
					for k := range t.terminalViews {
						delete(t.terminalViews, k)
						break
					}
				}
				t.terminalViews[id] = nativeCallSnapshot(r)
			}
			t.rememberFinished(id)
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
	if t.retired {
		return nil, voip.ErrTransition
	}
	t.prune()
	if old := t.calls[meta.CallID]; old != nil || !t.finished[meta.CallID].IsZero() {
		return nil, errors.New("voip: duplicate call offer")
	}
	if len(t.calls) >= t.limit {
		return nil, errors.New("voip: call capacity reached")
	}
	copy := cloneCallNode(*offer)
	entry := &trackedVoIPCall{signal: signal, call: call, creatorAliases: creators, allowedDevices: map[types.JID]bool{meta.From: true}, incomingOffer: &copy, incomingTime: meta.Timestamp, selectedDevice: meta.From, created: t.now(), preaccepted: map[types.JID]bool{}, rejected: map[types.JID]bool{}}
	if relay, err := voip.ParseIncomingRelayEnvelope(copy, meta.CallID, meta.CallCreator); err == nil {
		entry.relay = &relay
	}
	t.calls[meta.CallID] = entry
	t.watch(entry, true)
	t.scheduleOfferExpiry(entry)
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
	if t.retired {
		return nil, voip.ErrTransition
	}
	t.prune()
	if t.calls[signal.Call] != nil || !t.finished[signal.Call].IsZero() || len(t.calls) >= t.limit {
		return nil, errors.New("voip: call capacity reached or duplicate")
	}
	entry := &trackedVoIPCall{signal: signal, call: call, creatorAliases: creatorSet(signal.Creator, verifiedOwnAlt), allowedDevices: allowed, created: t.now(), preaccepted: map[types.JID]bool{}, rejected: map[types.JID]bool{}}
	t.calls[signal.Call] = entry
	t.watch(entry, false)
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
		r.releasePrivate()
		return
	}
	if r.call.Transition("offer-sent", r.signal) != nil {
		return
	}
	copy := ack.Clone()
	r.relay = &copy
	if !r.acceptedBeforeAck.IsEmpty() {
		if r.call.Transition("remote-accepted", r.signal) == nil {
			r.selectedDevice = r.acceptedBeforeAck
		}
	}
}
func (t *waCallTracker) observe(event string, meta types.BasicCallMeta) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.observeLocked(event, meta)
}
func (t *waCallTracker) observeLocked(event string, meta types.BasicCallMeta) bool {
	t.prune()
	r := t.calls[meta.CallID]
	if r == nil || !meta.GroupJID.IsEmpty() || !r.creatorAliases[meta.CallCreator.ToNonAD()] || r.canonicalDevice(meta.From).IsEmpty() {
		return false
	}
	state := r.call.Snapshot()
	if r.ending && event != "terminate" && event != "reject" && event != "reject-busy" && event != "reject-unavailable" {
		return false
	}
	selected := r.selectedDevice
	if selected.IsEmpty() {
		selected = r.acceptedBeforeAck
	}
	if !selected.IsEmpty() && r.canonicalDevice(meta.From) != r.canonicalDevice(selected) {
		return false
	}
	switch event {
	case "preaccept":
		if state.Incoming || (state.State != voip.Initiating && state.State != voip.Ringing) {
			return false
		}
		r.preaccepted[r.canonicalDevice(meta.From)] = true
		return true // deliberately not Active or Connecting
	case "accept":
		if state.Incoming {
			return false
		}
		if state.State == voip.Initiating {
			if r.offerUncertain || (!r.acceptedBeforeAck.IsEmpty() && r.canonicalDevice(r.acceptedBeforeAck) != r.canonicalDevice(meta.From)) {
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
	case "reject", "reject-busy", "reject-unavailable":
		r.rejected[r.canonicalDevice(meta.From)] = true
		// Node reference: only busy/unavailable is per-device. A verified
		// explicit decline (including the provider's empty reason) ends the
		// outgoing call, otherwise the API keeps ringing after the phone
		// has declined. The selected-device guard above remains unchanged.
		if (event == "reject-busy" || event == "reject-unavailable") && len(r.rejected) != len(r.allowedDevices) && selected.IsEmpty() {
			return true
		}
		if state.State == voip.Connecting || state.State == voip.Active {
			if r.call.Transition("terminated", r.signal) != nil {
				return false
			}
		} else {
			why := "rejected"
			if event == "reject-busy" {
				why = "busy"
			} else if event == "reject-unavailable" {
				why = "unavailable"
			}
			if r.call.Transition(why, r.signal) != nil {
				return false
			}
		}
		r.releasePrivate()
		return true
	case "terminate":
		r.remoteEnded = true
		if r.call.Transition("terminated", r.signal) != nil {
			return false
		}
		r.releasePrivate()
		return true
	case "transport", "relaylatency":
		// Authenticated event belongs to the call; media is not accepted merely
		// because a transport or relay-latency node was received.
		return true
	}
	return false
}
func (t *waCallTracker) watch(r *trackedVoIPCall, initial bool) {
	if t.observeEvent == nil {
		return
	}
	emit := t.observeEvent
	first := initial
	r.call.Observe(func(v voip.Snapshot) {
		emit(r.signal, v, first)
		first = false
	}, initial)
}
func (t *waCallTracker) hasCall(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.calls[id] != nil || t.now().Before(t.finished[id])
}
func (t *waCallTracker) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.resetLocked()
}
func (t *waCallTracker) retire() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.retired = true
	t.resetLocked()
}
func (t *waCallTracker) resetLocked() {
	for id, r := range t.calls {
		_ = r.call.Transition("connection-lost", r.signal)
		t.rememberFinished(id)
		r.releasePrivate()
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

// releasePrivate is called under the tracker mutex. Cancellation never waits
// for the media worker while holding that mutex.
func (r *trackedVoIPCall) releasePrivate() {
	if r.early != nil {
		r.early.cancel()
		r.early = nil
	}
	if r.autoEnd != nil {
		r.autoEnd.Stop()
		r.autoEnd = nil
	}
	if r.mediaExpiry != nil {
		r.mediaExpiry.Stop()
		r.mediaExpiry = nil
	}
	clear(r.offerKey[:])
	r.hasOfferKey = false
	r.incomingOffer = nil
	r.acceptNode = nil
	if r.relay != nil {
		r.relay.ClearSecrets()
		r.relay = nil
	}
	if r.mediaCancel != nil {
		r.mediaCancel()
		r.mediaCancel = nil
	}
	r.media = nil
}
func cloneCallNode(n waBinary.Node) waBinary.Node {
	out := waBinary.Node{Tag: n.Tag, Attrs: waBinary.Attrs{}}
	for k, v := range n.Attrs {
		out.Attrs[k] = v
	}
	switch v := n.Content.(type) {
	case []byte:
		out.Content = append([]byte{}, v...)
	case []waBinary.Node:
		children := make([]waBinary.Node, len(v))
		for i, child := range v {
			children[i] = cloneCallNode(child)
		}
		out.Content = children
	default:
		out.Content = v
	}
	return out
}
func (t *waCallTracker) bindOfferKey(id voip.SignalID, key [32]byte) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[id.Call]
	if r == nil || r.signal != id || r.hasOfferKey || r.call.Snapshot().State != voip.Initiating || key == ([32]byte{}) {
		return false
	}
	r.offerKey = key
	r.hasOfferKey = true
	t.scheduleOfferExpiry(r)
	return true
}
func (t *waCallTracker) scheduleOfferExpiry(r *trackedVoIPCall) {
	// Expire private offer material even if no later event arrives.
	// Pointer identity prevents touching a later reused ID.
	if r.mediaExpiry != nil {
		r.mediaExpiry.Stop()
	}
	r.mediaExpiry = time.AfterFunc(voipOfferRetention, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.calls[r.signal.Call] != r || r.media != nil {
			return
		}
		_ = r.call.Transition("timeout", r.signal)
		r.releasePrivate()
	})
}
func (t *waCallTracker) observeAccept(meta types.BasicCallMeta, node *waBinary.Node) bool {
	if node == nil || node.Tag != "accept" || !boundedOffer(*node) || node.Attrs["call-id"] != meta.CallID || node.Attrs["call-creator"] != meta.CallCreator {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[meta.CallID]
	if r == nil || r.acceptNode != nil || r.mediaStarting || r.media != nil || !t.observeLocked("accept", meta) {
		return false
	}
	copy := cloneCallNode(*node)
	r.acceptNode = &copy
	r.acceptTime = meta.Timestamp
	return true
}

type outgoingMediaClaim struct {
	early        *outgoingEarlyRelay
	entry        *trackedVoIPCall
	call         *voip.Call
	signal       voip.SignalID
	peer         types.JID
	key          [32]byte
	otherDevices []types.JID
	accept       waBinary.Node
	acceptTime   time.Time
	ack          voip.RelayAck
	ctx          context.Context
	cancel       context.CancelFunc
}

// takeOutgoingMedia transfers each accepted offer's material at most once.
// The claim is cancelled on terminate/reject/disconnect even while dialing.
func (t *waCallTracker) takeOutgoingMedia(ctx context.Context, id string) (*outgoingMediaClaim, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	r := t.calls[id]
	if ctx == nil || ctx.Err() != nil || r == nil || r.ending || r.mediaStarting || r.media != nil || !r.hasOfferKey || r.relay == nil || r.acceptNode == nil || r.offerUncertain || r.selectedDevice.IsEmpty() || r.call.Snapshot().State != voip.Connecting || r.call.Snapshot().Incoming {
		return nil, false
	}
	job, cancel := context.WithCancel(ctx)
	claim := &outgoingMediaClaim{early: r.early, entry: r, call: r.call, signal: r.signal, peer: r.selectedDevice, key: r.offerKey, accept: *r.acceptNode, acceptTime: r.acceptTime, ack: *r.relay, ctx: job, cancel: cancel}
	for d := range r.allowedDevices {
		if d != r.canonicalDevice(r.selectedDevice) {
			claim.otherDevices = append(claim.otherDevices, d)
		}
	}
	sort.Slice(claim.otherDevices, func(i, j int) bool { return claim.otherDevices[i].String() < claim.otherDevices[j].String() })
	r.mediaStarting = true
	r.mediaCancel = cancel
	clear(r.offerKey[:])
	r.hasOfferKey = false
	r.acceptNode = nil
	r.relay = nil
	return claim, true
}
func (t *waCallTracker) finishOutgoingMedia(claim *outgoingMediaClaim, session *voip.MediaSession, err error) bool {
	t.mu.Lock()
	r := t.calls[claim.signal.Call]
	valid := r == claim.entry && !r.ending && r.mediaStarting && claim.ctx.Err() == nil && r.call.Snapshot().State != voip.Ended
	if valid && err == nil && session != nil {
		r.media = session
		r.mediaStarting = false
		if r.mediaExpiry != nil {
			r.mediaExpiry.Stop()
			r.mediaExpiry = nil
		}
		t.mu.Unlock()
		return true
	}
	if r == claim.entry && r.ending {
		r.mediaStarting = false
		if session != nil && r.call.Snapshot().State != voip.Ended {
			r.media = session
			t.mu.Unlock()
			session.PrepareEnd()
			return false
		}
		t.mu.Unlock()
		claim.cancel()
		if session != nil {
			_ = session.Close()
		}
		return false
	}
	if r == claim.entry {
		_ = r.call.Transition("media-failed", r.signal)
		r.releasePrivate()
		r.mediaStarting = false
	}
	t.mu.Unlock()
	claim.cancel()
	if session != nil {
		_ = session.Close()
	}
	return false
}

// Incoming relay data is accepted only from the selected caller device and
// correlated metadata. It must be complete in a single authenticated node;
// a latency-only packet never upgrades to relay credentials.
func (t *waCallTracker) observeIncomingRelay(meta types.BasicCallMeta, n *waBinary.Node) bool {
	if n == nil || !boundedOffer(*n) || (n.Tag != "transport" && n.Tag != "relaylatency") {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	r := t.calls[meta.CallID]
	if r == nil || !r.call.Snapshot().Incoming || r.call.Snapshot().State != voip.IncomingRinging || r.mediaStarting || r.relay != nil || r.selectedDevice != meta.From || !meta.GroupJID.IsEmpty() || !r.creatorAliases[meta.CallCreator.ToNonAD()] {
		return false
	}
	ack, err := voip.ParseIncomingRelayEnvelope(*n, meta.CallID, meta.CallCreator)
	if err != nil {
		return false
	}
	r.relay = &ack
	return true
}

type incomingMediaClaim struct {
	entry     *trackedVoIPCall
	call      *voip.Call
	signal    voip.SignalID
	peer      types.JID
	offer     waBinary.Node
	offerTime time.Time
	ack       voip.RelayAck
	ctx       context.Context
	cancel    context.CancelFunc
}

// This can only be called by an explicit user/API acceptance command. Event
// handling can register a ringing offer but never claim or decrypt it.
func (t *waCallTracker) takeIncomingMedia(ctx context.Context, id string) (*incomingMediaClaim, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	r := t.calls[id]
	if ctx == nil || ctx.Err() != nil || r == nil || !r.call.Snapshot().Incoming || r.call.Snapshot().State != voip.IncomingRinging || r.ending || r.mediaStarting || r.media != nil || r.selectedDevice.IsEmpty() || r.incomingOffer == nil {
		return nil, voip.ErrTransition
	}
	if r.relay == nil {
		return nil, voip.ErrRelayUnavailable
	}
	job, cancel := context.WithCancel(ctx)
	claim := &incomingMediaClaim{entry: r, call: r.call, signal: r.signal, peer: r.selectedDevice, offer: *r.incomingOffer, offerTime: r.incomingTime, ack: *r.relay, ctx: job, cancel: cancel}
	r.mediaStarting = true
	r.mediaCancel = cancel
	r.incomingOffer = nil
	r.relay = nil
	return claim, nil
}
func (t *waCallTracker) incomingAvailable(c *incomingMediaClaim) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[c.signal.Call]
	return r == c.entry && !r.ending && r.mediaStarting && r.call.Snapshot().State == voip.IncomingRinging && c.ctx.Err() == nil
}
func (t *waCallTracker) markIncomingAccepted(c *incomingMediaClaim) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[c.signal.Call]
	if r != c.entry || r.ending || !r.mediaStarting || c.ctx.Err() != nil {
		return voip.ErrTransition
	}
	return r.call.Transition("local-accepted", r.signal)
}
func (t *waCallTracker) finishIncomingMedia(c *incomingMediaClaim, session *voip.MediaSession, err error) bool {
	t.mu.Lock()
	r := t.calls[c.signal.Call]
	valid := r == c.entry && !r.ending && r.mediaStarting && c.ctx.Err() == nil && (r.call.Snapshot().State == voip.Connecting || r.call.Snapshot().State == voip.Active)
	if valid && err == nil && session != nil {
		r.media = session
		r.mediaStarting = false
		if r.mediaExpiry != nil {
			r.mediaExpiry.Stop()
			r.mediaExpiry = nil
		}
		t.mu.Unlock()
		return true
	}
	if r == c.entry && r.ending {
		r.mediaStarting = false
		if session != nil && r.call.Snapshot().State != voip.Ended {
			r.media = session
			t.mu.Unlock()
			session.PrepareEnd()
			return false
		}
		t.mu.Unlock()
		c.cancel()
		if session != nil {
			_ = session.Close()
		}
		return false
	}
	if r == c.entry {
		_ = r.call.Transition("media-failed", r.signal)
		r.releasePrivate()
		r.mediaStarting = false
	}
	t.mu.Unlock()
	c.cancel()
	if session != nil {
		_ = session.Close()
	}
	return false
}

// An acceptance by a different companion of this exact paired account ends
// the waiting incoming offer only, never an outgoing or already accepted call.
func (t *waCallTracker) observeOwnCompanionAccept(meta types.BasicCallMeta, pn, lid types.JID) bool {
	if meta.From.IsEmpty() || !meta.GroupJID.IsEmpty() {
		return false
	}
	own := types.JID{}
	if !pn.IsEmpty() && meta.From.ToNonAD() == pn.ToNonAD() {
		own = pn
	}
	if !lid.IsEmpty() && meta.From.ToNonAD() == lid.ToNonAD() {
		own = lid
	}
	if own.IsEmpty() || own.Device == meta.From.Device || own.RawAgent != meta.From.RawAgent || own.Integrator != meta.From.Integrator {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[meta.CallID]
	if r == nil || !r.creatorAliases[meta.CallCreator.ToNonAD()] || !r.call.Snapshot().Incoming || r.call.Snapshot().State != voip.IncomingRinging {
		return false
	}
	if r.call.Transition("answered-elsewhere", r.signal) != nil {
		return false
	}
	r.releasePrivate()
	return true
}

type nativeEndClaim struct {
	signal     voip.SignalID
	targets    []types.JID
	reject     bool
	entry      *trackedVoIPCall
	media      *voip.MediaSession
	durationMS *int64
}

// Claim exactly once; retain authenticated connection until termination has
// been attempted and confirmed or timed out. Local capture is stopped at
// once by the controller without tearing down the signaling context.
func (t *waCallTracker) beginNativeEnd(id string, decline bool) (nativeEndClaim, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	r := t.calls[id]
	if r == nil || r.ending || r.call.Snapshot().State == voip.Ended {
		return nativeEndClaim{}, voip.ErrTransition
	}
	state := r.call.Snapshot()
	if decline && (!state.Incoming || state.State != voip.IncomingRinging) {
		return nativeEndClaim{}, voip.ErrTransition
	}
	result := nativeEndClaim{signal: r.signal, reject: state.Incoming && state.State == voip.IncomingRinging, entry: r, media: r.media}
	if !state.ConnectedAt.IsZero() {
		d := t.now().Sub(state.ConnectedAt).Milliseconds()
		if d < 0 {
			d = 0
		}
		result.durationMS = &d
	}
	if !r.selectedDevice.IsEmpty() {
		result.targets = []types.JID{r.selectedDevice}
	} else if !r.acceptedBeforeAck.IsEmpty() {
		result.targets = []types.JID{r.acceptedBeforeAck}
	} else {
		// The reference sends to the verified peer account and offered
		// devices before any winner has accepted; never unverified hints.
		seen := map[types.JID]bool{}
		if !state.Incoming {
			seen[r.signal.Peer] = true
			result.targets = append(result.targets, r.signal.Peer)
		}
		for d := range r.allowedDevices {
			if !seen[d] {
				seen[d] = true
				result.targets = append(result.targets, d)
			}
		}
		sort.Slice(result.targets, func(i, j int) bool { return result.targets[i].String() < result.targets[j].String() })
	}
	if len(result.targets) == 0 {
		return nativeEndClaim{}, voip.ErrSignal
	}
	r.ending = true
	if r.autoEnd != nil {
		r.autoEnd.Stop()
		r.autoEnd = nil
	}
	return result, nil
}
func (t *waCallTracker) finishNativeEnd(claim nativeEndClaim, confirmed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[claim.signal.Call]
	if r != claim.entry || r == nil || !r.ending {
		return
	}
	if r.call.Snapshot().State != voip.Ended {
		reason := "termination-unconfirmed"
		if confirmed || r.remoteEnded {
			reason = "terminated"
		}
		_ = r.call.Transition(reason, r.signal)
	}
	r.releasePrivate()
}
func (t *waCallTracker) remoteEndObserved(claim nativeEndClaim) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return claim.entry != nil && claim.entry.remoteEnded
}
func (t *waCallTracker) activeNativeMedia(id string) (voip.SignalID, *voip.MediaSession, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	r := t.calls[id]
	if r == nil || r.ending || r.media == nil || r.selectedDevice.IsEmpty() || r.call.Snapshot().State != voip.Active {
		return voip.SignalID{}, nil, voip.ErrMediaNotReady
	}
	route := r.signal
	route.Peer = r.selectedDevice
	return route, r.media, nil
}

func (t *waCallTracker) callEntry(id string) *trackedVoIPCall {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.calls[id]
}
func (t *waCallTracker) listNativeCalls() []*trackedVoIPCall {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	out := make([]*trackedVoIPCall, 0, len(t.calls))
	for _, r := range t.calls {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].signal.Call < out[j].signal.Call })
	return out
}
func (t *waCallTracker) recentTerminal() []Object {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	out := []Object{}
	for _, v := range t.terminalViews {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return str(out[i], "callId") < str(out[j], "callId") })
	return out
}
func (t *waCallTracker) mediaBinding(id string, video bool) (callMediaStream, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	r := t.calls[id]
	if r == nil || r.ending || r.media == nil {
		return nil, voip.ErrMediaNotReady
	}
	state := r.call.Snapshot()
	if (state.State != voip.Active && state.State != voip.Connecting) || (video && !state.Video) {
		return nil, voip.ErrMediaNotReady
	}
	select {
	case <-r.media.Done():
		return nil, voip.ErrMediaNotReady
	default:
	}
	return r.media, nil
}
func (t *waCallTracker) setCallDuration(id string, delay time.Duration, fn func()) bool {
	if delay <= 0 || fn == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[id]
	if r == nil || r.ending || r.autoEnd != nil || r.call.Snapshot().State == voip.Ended {
		return false
	}
	r.autoEnd = time.AfterFunc(delay, func() {
		t.mu.Lock()
		active := t.calls[id] == r && r.call.Snapshot().State != voip.Ended
		t.mu.Unlock()
		if active {
			fn()
		}
	})
	return true
}
