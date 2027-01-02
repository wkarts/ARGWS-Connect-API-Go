package connect

import (
	"context"
	"errors"

	"go.mau.fi/libsignal/session"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
)

// bufferJSON preserves the public Baileys Buffer JSON envelope without
// serializing the private WhatsMeow store or any private key.
func bufferJSON(b []byte) Object {
	v := make([]int, len(b))
	for i, x := range b {
		v[i] = int(x)
	}
	return Object{"type": "Buffer", "data": v}
}
func nativeAuthState(d *store.Device) (Object, error) {
	if d == nil || d.GetJID().IsEmpty() || d.Account == nil {
		return nil, ErrDisconnected
	}
	me := Object{"id": d.GetJID().String(), "name": d.PushName}
	if !d.GetLID().IsEmpty() {
		me["lid"] = d.GetLID().String()
	}
	a := d.Account
	// ADVSignedDeviceIdentity fields are public signed device-identity data;
	// never marshal Device, NoiseKey, IdentityKey, AdvSecretKey or sessions.
	account := Object{"details": bufferJSON(a.GetDetails()), "accountSignature": bufferJSON(a.GetAccountSignature()), "accountSignatureKey": bufferJSON(a.GetAccountSignatureKey()), "deviceSignature": bufferJSON(a.GetDeviceSignature())}
	return Object{"me": me, "account": account}, nil
}

func individualSignalJIDs(b Object) ([]types.JID, error) {
	raw := list(b, "jids")
	if len(raw) == 0 || len(raw) > 100 {
		return nil, bad("jids must contain 1–100 individual devices")
	}
	// The existing list helper ignores nonstrings; reject them instead.
	if xs, ok := b["jids"].([]any); ok && len(xs) != len(raw) {
		return nil, bad("jids must contain strings")
	}
	seen := map[types.JID]bool{}
	out := make([]types.JID, 0, len(raw))
	for _, x := range raw {
		j, e := jid(x)
		if e != nil || j.User == "" || (j.Server != types.DefaultUserServer && j.Server != types.HiddenUserServer) {
			return nil, bad("Individual phone or LID required")
		}
		if seen[j] {
			continue
		}
		seen[j] = true
		out = append(out, j)
	}
	return out, nil
}

// assertNativeSessions follows the native prekey builder. Existing sessions
// are retained, not reset. The original Baileys controller ignored force;
// here an explicit force request is rejected instead of discarding state.
func assertNativeSessions(ctx context.Context, c *whatsmeow.Client, b Object) (bool, error) {
	if boolv(b, "force") {
		return false, bad("Forcing Signal session replacement is not supported")
	}
	requested, e := individualSignalJIDs(b)
	if e != nil {
		return false, e
	}
	if c == nil || c.Store == nil || !c.IsLoggedIn() {
		return false, ErrDisconnected
	}
	type target struct{ wire, signal types.JID }
	var missing []target
	for _, j := range requested {
		actual := j
		if j == c.Store.GetJID() || j == c.Store.GetLID() {
			continue
		}
		if j.Server == types.DefaultUserServer {
			alt, e := c.Store.GetAltJID(ctx, j)
			if e != nil {
				return false, e
			}
			if !alt.IsEmpty() {
				c.DangerousInternals().MigrateSessionStore(ctx, j, alt)
				actual = alt
			}
		}
		has, e := c.Store.ContainsSession(ctx, actual.SignalAddress())
		if e != nil {
			return false, e
		}
		if !has {
			missing = append(missing, target{j, actual})
		}
	}
	if len(missing) == 0 {
		return false, nil
	}
	wire := make([]types.JID, len(missing))
	for i, t := range missing {
		wire[i] = t.wire
	}
	bundles := c.DangerousInternals().FetchPreKeysNoError(ctx, wire)
	// First confirm every requested bundle was returned, without pretending
	// success for a partial or unregistered destination set.
	for _, t := range missing {
		if bundles[t.wire] == nil {
			return false, errors.New("Signal prekey bundle unavailable")
		}
	}
	for _, t := range missing {
		if e = ctx.Err(); e != nil {
			return false, e
		}
		builder := session.NewBuilderFromSignal(c.Store, t.signal.SignalAddress(), store.SignalProtobufSerializer)
		if e = builder.ProcessBundle(ctx, bundles[t.wire]); e != nil {
			return false, errors.New("Signal session establishment failed")
		}
	}
	return true, nil
}
