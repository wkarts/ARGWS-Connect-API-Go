package connect

import (
	"context"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// The Node reference compares account aliases AND exact device ordinal. A PN
// event must not be ignored when the offer used the provider-mapped LID. Nor
// may an unrelated companion claim a call by sharing a device number.
func (t *waCallTracker) eventDevice(id string, actual types.JID) (types.JID, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[id]
	if r == nil {
		return types.EmptyJID, false
	}
	v := r.canonicalDevice(actual)
	return v, !v.IsEmpty()
}
func (r *trackedVoIPCall) canonicalDevice(actual types.JID) types.JID {
	if r.allowedDevices[actual] {
		return actual
	}
	return r.deviceAliases[actual]
}
func (t *waCallTracker) bindVerifiedEventAlias(id string, actual, mapped types.JID) bool {
	if actual.IsEmpty() || mapped.IsEmpty() || actual.Server == mapped.Server || mapped.Device != 0 || mapped.RawAgent != 0 {
		return false
	}
	if !(actual.Server == types.DefaultUserServer && mapped.Server == types.HiddenUserServer || actual.Server == types.HiddenUserServer && mapped.Server == types.DefaultUserServer) {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.calls[id]
	if r == nil || r.call.Snapshot().Incoming || r.call.Snapshot().State == "ended" {
		return false
	}
	if !r.canonicalDevice(actual).IsEmpty() {
		return true
	}
	var canonical types.JID
	for d := range r.allowedDevices {
		if d.ToNonAD() == mapped && d.Device == actual.Device {
			if !canonical.IsEmpty() {
				return false
			}
			canonical = d
		}
	}
	if canonical.IsEmpty() {
		return false
	}
	if r.deviceAliases == nil {
		r.deviceAliases = map[types.JID]types.JID{}
	}
	// Bounded by the offered device list; no expansion of permitted identities.
	if len(r.deviceAliases) >= len(r.allowedDevices) {
		return false
	}
	r.deviceAliases[actual] = canonical
	return true
}
func (w *WA) verifyCallEventDevice(client *whatsmeow.Client, tracker *waCallTracker, meta types.BasicCallMeta) bool {
	if tracker == nil {
		return false
	}
	if _, ok := tracker.eventDevice(meta.CallID, meta.From); ok {
		return true
	}
	if !tracker.hasCall(meta.CallID) || client == nil || client.Store == nil || client.Store.LIDs == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
	defer cancel()
	actual := meta.From.ToNonAD()
	var mapped types.JID
	var err error
	switch actual.Server {
	case types.DefaultUserServer:
		mapped, err = client.Store.LIDs.GetLIDForPN(ctx, actual)
	case types.HiddenUserServer:
		mapped, err = client.Store.LIDs.GetPNForLID(ctx, actual)
	default:
		return false
	}
	if err != nil || mapped.IsEmpty() {
		return false
	}
	// Confirm the stored reverse relation too; no mapping from caller input.
	var reverse types.JID
	if mapped.Server == types.HiddenUserServer {
		reverse, err = client.Store.LIDs.GetPNForLID(ctx, mapped)
	} else if mapped.Server == types.DefaultUserServer {
		reverse, err = client.Store.LIDs.GetLIDForPN(ctx, mapped)
	} else {
		return false
	}
	return err == nil && reverse == actual && tracker.bindVerifiedEventAlias(meta.CallID, meta.From, mapped)
}
