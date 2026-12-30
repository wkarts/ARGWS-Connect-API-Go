package voip

import (
	"errors"
	"sync"
	"time"
)

type State string

const (
	Initiating      State = "initiating"
	Ringing         State = "ringing"
	IncomingRinging State = "incoming-ringing"
	Connecting      State = "connecting"
	Active          State = "active"
	Ended           State = "ended"
)

var ErrTransition = errors.New("voip: invalid call transition")

type Snapshot struct {
	ID                                          string
	State                                       State
	Incoming, Video, Muted                      bool
	CreatedAt, AcceptedAt, ConnectedAt, EndedAt time.Time
	Reason                                      string
}
type Call struct {
	mu           sync.Mutex
	id           SignalID
	view         Snapshot
	mediaClaimed bool
	observer     func(Snapshot)
}

func NewOutgoing(id SignalID, video bool) (*Call, error) { return newCall(id, false, video) }
func NewIncoming(id SignalID, video bool) (*Call, error) { return newCall(id, true, video) }
func newCall(id SignalID, incoming, video bool) (*Call, error) {
	if !id.valid() {
		return nil, ErrSignal
	}
	state := Initiating
	if incoming {
		state = IncomingRinging
	}
	return &Call{id: id, view: Snapshot{ID: id.Call, State: state, Incoming: incoming, Video: video, CreatedAt: time.Now().UTC()}}, nil
}
func (c *Call) Snapshot() Snapshot { c.mu.Lock(); defer c.mu.Unlock(); return c.view }

// Observe registers the single lifecycle observer before the call is exposed.
// The observer receives immutable snapshots in transition order and must only enqueue, never block on I/O or reenter Call.
func (c *Call) Observe(observer func(Snapshot), initial bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.observer != nil || observer == nil {
		return
	}
	c.observer = observer
	if initial {
		observer(c.view)
	}
}

// Transition only updates success states after actual matching signaling or
// authenticated media evidence; a request to accept is never itself active.
func (c *Call) Transition(event string, remote SignalID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.id.Call != remote.Call || c.id.Creator.ToNonAD() != remote.Creator.ToNonAD() || c.id.Peer.ToNonAD() != remote.Peer.ToNonAD() {
		return ErrSignal
	}
	before := c.view
	v := &c.view
	if v.State == Ended {
		return ErrTransition
	}
	switch event {
	case "offer-sent":
		if v.Incoming || v.State != Initiating {
			return ErrTransition
		}
		v.State = Ringing
	case "remote-accepted":
		if v.Incoming || v.State != Ringing {
			return ErrTransition
		}
		v.State = Connecting
		v.AcceptedAt = time.Now().UTC()
	case "local-accepted":
		if !v.Incoming || v.State != IncomingRinging {
			return ErrTransition
		}
		v.State = Connecting
		v.AcceptedAt = time.Now().UTC()
	case "authenticated-media":
		if v.State != Connecting {
			return ErrTransition
		}
		v.State = Active
		v.ConnectedAt = time.Now().UTC()
	case "rejected", "busy", "unavailable":
		if v.State != IncomingRinging && v.State != Ringing && (v.State != Initiating || v.Incoming) {
			return ErrTransition
		}
		v.State = Ended
		v.Reason = event
		v.EndedAt = time.Now().UTC()
	case "answered-elsewhere":
		if !v.Incoming || v.State != IncomingRinging {
			return ErrTransition
		}
		v.State = Ended
		v.Reason = "answered-elsewhere"
		v.EndedAt = time.Now().UTC()
	case "terminated", "termination-unconfirmed", "connection-lost", "media-failed", "timeout":
		v.State = Ended
		v.Reason = event
		v.EndedAt = time.Now().UTC()
	case "mute", "unmute":
		if v.State != Active {
			return ErrTransition
		}
		v.Muted = event == "mute"
	default:
		return ErrTransition
	}
	if c.observer != nil && before != c.view {
		c.observer(c.view)
	}
	return nil
}

// claimMedia transfers ownership exactly once after actual call acceptance.
func (c *Call) claimMedia(id SignalID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.id != id || c.view.State != Connecting || c.mediaClaimed {
		return ErrTransition
	}
	c.mediaClaimed = true
	return nil
}
