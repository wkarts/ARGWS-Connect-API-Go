package connect

import (
	"context"
	"sort"
	"time"

	"connect-api-go/internal/voip"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// The reference Node driver starts relay registration and caller-preaccept
// on the matched offer ACK, not after the phone has answered. Keep this
// provisional relay scoped to this call and never start media before accept.
type outgoingEarlyRelay struct {
	ctx    context.Context
	cancel context.CancelFunc
	ready  chan struct{}
	relay  voip.RegisteredMediaRelay // written once before ready is closed
}

func (t *waCallTracker) reserveEarly(ctx context.Context, id string) (*outgoingEarlyRelay, []types.JID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[id]
	if r == nil || r.early != nil || r.call.Snapshot().State != voip.Initiating {
		return nil, nil
	}
	job, cancel := context.WithCancel(ctx)
	e := &outgoingEarlyRelay{ctx: job, cancel: cancel, ready: make(chan struct{})}
	r.early = e
	offered := []types.JID{}
	for d := range r.allowedDevices {
		offered = append(offered, d)
	}
	sort.Slice(offered, func(i, j int) bool { return offered[i].String() < offered[j].String() })
	return e, offered
}
func (t *waCallTracker) takeInitialSignal(id string) (voip.SignalID, voip.RelayAck, []types.JID, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[id]
	if r == nil || r.initialSignalSent || r.relay == nil || len(r.preaccepted) == 0 || r.call.Snapshot().Incoming || r.call.Snapshot().State != voip.Ringing {
		return voip.SignalID{}, voip.RelayAck{}, nil, false
	}
	r.initialSignalSent = true
	ack := r.relay.Clone()
	destinations := []types.JID{}
	for _, d := range ack.Participants {
		if r.allowedDevices[d] || r.creatorAliases[d.ToNonAD()] {
			destinations = append(destinations, d)
		}
	}
	return r.signal, ack, destinations, true
}
func (w *WA) sendInitialSignal(client *whatsmeow.Client, t *waCallTracker, id string) {
	signal, ack, destinations, ok := t.takeInitialSignal(id)
	if !ok {
		return
	}
	go func() {
		defer ack.ClearSecrets()
		t.mu.Lock()
		r := t.calls[id]
		var parent context.Context
		if r != nil && r.early != nil && r.call.Snapshot().State == voip.Ringing {
			parent = r.early.ctx
		}
		t.mu.Unlock()
		if parent == nil || parent.Err() != nil {
			return
		}
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		adapter := waVoIPSignal{client: client}
		if frame, e := voip.BuildRelayLatency(signal, ack, destinations); e == nil {
			e = adapter.Send(ctx, frame)
			w.callPhase(id, "relay-latency", e)
		}
		if frame, e := voip.BuildInitialTransport(signal); e == nil {
			e = adapter.Send(ctx, frame)
			w.callPhase(id, "initial-transport", e)
		}
	}()
}
func (w *WA) startOutgoingEarly(client *whatsmeow.Client, t *waCallTracker, signal voip.SignalID, ack voip.RelayAck, key [32]byte, job *outgoingEarlyRelay, offered []types.JID, video bool) {
	if job == nil {
		ack.ClearSecrets()
		clear(key[:])
		return
	}
	go func() {
		defer close(job.ready)
		defer clear(key[:])
		defer ack.ClearSecrets()
		if job.ctx.Err() != nil {
			return
		}
		adapter := waVoIPSignal{client: client}
		ctx, cancel := context.WithTimeout(job.ctx, 5*time.Second)
		frame, e := voip.BuildPreaccept(signal)
		if e == nil {
			e = adapter.Send(ctx, frame)
		}
		cancel()
		w.callPhase(signal.Call, "caller-preaccept", e)
		w.sendInitialSignal(client, t, signal.Call)
		var peer types.JID
		for _, d := range ack.Participants {
			for _, v := range offered {
				if d == v {
					peer = d
					break
				}
			}
			if !peer.IsEmpty() {
				break
			}
		}
		if peer.IsEmpty() && len(offered) > 0 {
			peer = offered[0]
		}
		if peer.IsEmpty() || job.ctx.Err() != nil {
			return
		}
		cfg, streams, e := voip.PlanMedia(signal, signal.Creator, peer, types.JID{}, key, key, video)
		if e == nil && video {
			cfg, streams = expandNativeVideoPlan(job.ctx, client, cfg, offered)
		}
		clear(cfg.SendCallKey[:])
		clear(cfg.ReceiveCallKey[:])
		if e != nil {
			w.callPhase(signal.Call, "relay-plan", e)
			return
		}
		relay, e := voip.DialCallRegisteredRelay(job.ctx, ack, streams, video, func(mode, phase string, err error) { w.callRelayPhase(signal.Call, mode, phase, err) })
		if e != nil {
			return
		}
		if job.ctx.Err() != nil {
			_ = relay.Close()
			return
		}
		job.relay = relay
	}()
}
func (w *WA) callPhase(id, phase string, err error, video ...bool) {
	if w.emit == nil {
		return
	}
	// No error string, raw protocol, credentials or telephone number.
	outcome := "ok"
	if err != nil {
		outcome = "failed"
	}
	data := Object{"callId": id, "phase": phase, "outcome": outcome, "failureCode": callFailureCode(err)}
	if len(video) == 1 && phase == "media-initialization" {
		data["video"] = video[0]
	}
	e := Event{Name: "internal.call.diagnostic", Data: data}
	if w.callEvents != nil {
		w.callEvents.diagnostic(e)
	} else {
		w.emit(e)
	}
}

func (w *WA) remoteTerminateDiagnostic(id, reason string) {
	switch reason {
	case "", "busy", "declined", "rejected", "unavailable", "timeout", "failed", "accepted_elsewhere", "hangup", "user_ended", "normal", "call-ended":
	default:
		reason = "other"
	}
	if w.callEvents != nil {
		w.callEvents.diagnostic(Event{Name: "internal.call.diagnostic", Data: Object{"callId": id, "phase": "remote-terminate", "outcome": "ok", "reason": reason}})
	}
}

func (w *WA) callRelayPhase(id, mode, phase string, err error) {
	if w.emit == nil || (mode != "sctp" && mode != "udp-fna") || (phase != "dial" && phase != "registration") {
		return
	}
	outcome := "ok"
	if err != nil {
		outcome = "failed"
	}
	e := Event{Name: "internal.call.diagnostic", Data: Object{"callId": id, "phase": "relay-" + phase, "outcome": outcome, "mode": mode, "failureCode": voip.RelayFailureCode(err)}}
	if w.callEvents != nil {
		w.callEvents.diagnostic(e)
	} else {
		w.emit(e)
	}
}

func (w *WA) callRelaySummary(id string, ack voip.RelayAck) {
	if w.emit == nil {
		return
	}
	sctp, fna := 0, 0
	for _, c := range ack.Candidates {
		if c.FNA {
			fna++
		} else {
			sctp++
		}
	}
	e := Event{Name: "internal.call.diagnostic", Data: Object{"callId": id, "phase": "relay-candidates", "outcome": "ok", "sctp": sctp, "fna": fna, "hasSelfPID": ack.SelfPID != nil, "hasPeerPID": ack.PeerPID != nil}}
	if w.callEvents != nil {
		w.callEvents.diagnostic(e)
	} else {
		w.emit(e)
	}
}
func (w *WA) callRejectReason(id, reason string) {
	switch reason {
	case "", "busy", "declined", "rejected", "unavailable", "timeout", "failed", "accepted_elsewhere", "hangup", "user_ended", "normal", "call-ended":
	default:
		reason = "other"
	}
	if w.callEvents != nil {
		w.callEvents.diagnostic(Event{Name: "internal.call.diagnostic", Data: Object{"callId": id, "phase": "remote-reject", "outcome": "ok", "reason": reason}})
	}
}
