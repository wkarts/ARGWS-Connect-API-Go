package connect

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// The existing Node REST cancellation contract accepts a one-use session
// proof. Native Go uses this contract only to cancel its own pending
// enrollment: it neither opens nor controls a Google browser session.
func (s *Server) nativeFindHubAuthCancel(w http.ResponseWriter, r *http.Request, i Instance, a nativeFindHubAccount, cipher string) {
	if !s.admin(r) || !secureNativeFindHubRequest(r) {
		writeError(w, &ResponseError{403, "Native account enrollment requires administrator and TLS or direct loopback"})
		return
	}
	var b struct {
		SessionID   string `json:"sessionId"`
		BridgeToken string `json:"bridgeToken"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(&b) != nil || d.Decode(new(any)) != io.EOF || len(b.SessionID) != 36 || len(b.BridgeToken) < 32 || len(b.BridgeToken) > 128 {
		writeError(w, bad("Invalid enrollment cancellation proof"))
		return
	}
	c := a.Challenge
	if c == nil || a.State != "WAITING_AUTH" || c.Expires <= time.Now().Unix() || c.ID != b.SessionID || !eq(c.TokenHash, digest(b.BridgeToken)) {
		writeError(w, unauthorized())
		return
	}
	// Cancellation cannot remove a prior authorized account. A previously
	// verified but stale catalogue is explicitly stale, not refreshed.
	a.Challenge = nil
	switch {
	case a.AccountToken != "":
		a.State = "CATALOGUE_STALE"
	case a.VerifiedAt != "":
		a.State = "AUTH_REQUIRED"
	default:
		a.State = "WAITING_AUTH"
	}
	if _, e := s.store.nativeFindHubCAS(i.ID, cipher, a); e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, Object{"state": "CANCELLED", "adapter": nativeFindHubMode})
}

// Native protocol-state parity is intentionally limited to current facts.
// The catalogue's authorized account does not prove a live push connection,
// possession of owner encryption keys, or capability to locate a device.
func nativeFindHubProtocolState(a nativeFindHubAccount) Object {
	return Object{
		"generatedAt": nowISO(), "connected": false, "adapter": nativeFindHubMode,
		"auth":      Object{"aasAvailable": a.AccountToken != "", "sharedKeyAvailable": false, "ownerKeyCached": false},
		"e2ee":      Object{"available": false},
		"push":      Object{"ready": false, "registered": false, "checkinReady": false, "gcmRegistered": false, "firebaseInstallationReady": false, "webPushRegistered": false, "hasRefreshToken": false},
		"catalogue": Object{"state": a.State, "ready": a.State == "CATALOGUE_READY" && a.AccountToken != "", "partial": a.Partial, "verifiedAt": a.VerifiedAt, "lastAttemptAt": nativeCatalogueAttemptAt(a.LastAttempt), "failureCode": a.FailureCode},
	}
}
