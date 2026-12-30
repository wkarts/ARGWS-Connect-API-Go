package connect

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"connect-api-go/internal/findhub"
)

func TestNativeFindHubEnrollmentCancellation(t *testing.T) {
	t.Setenv("FINDHUB_UPSTREAM_URL", "")
	s, _ := setup(t)
	s.nativeCatalogue = func(context.Context, string, string, string) (findhub.CatalogueResult, error) {
		t.Fatal("cancellation contacted provider")
		return findhub.CatalogueResult{}, nil
	}
	for _, name := range []string{"cancel-one", "cancel-two"} {
		b, _ := json.Marshal(Object{"instanceName": name, "token": name + "-fixture-token", "integration": findHubProvider, "findHubMode": "native"})
		nativeWant(t, s, "POST", "/instance/create", adminKey, string(b), 201)
	}
	start := func() Object {
		b := nativeWant(t, s, "POST", "/findhub/auth/start/cancel-one", adminKey, `{"email":"fixture@example.invalid"}`, 201)
		var result Object
		if json.Unmarshal(b, &result) != nil {
			t.Fatal("invalid challenge")
		}
		return result
	}
	challenge := start()
	proof, _ := json.Marshal(Object{"sessionId": str(challenge, "sessionId"), "bridgeToken": str(challenge, "bridgeToken")})
	path := "/findhub/auth/browser/cancel/cancel-one"
	nativeWant(t, s, "POST", path, "cancel-one-fixture-token", string(proof), 403)
	nativeWant(t, s, "POST", "/findhub/auth/browser/cancel/cancel-two", adminKey, string(proof), 401)
	if b := nativeWant(t, s, "POST", path, adminKey, string(proof), 200); !strings.Contains(string(b), `"state":"CANCELLED"`) || strings.Contains(string(b), str(challenge, "bridgeToken")) {
		t.Fatal("cancel not confirmed or proof exposed")
	}
	nativeWant(t, s, "POST", path, adminKey, string(proof), 401)
	b := nativeWant(t, s, "GET", "/findhub/auth/status/cancel-one", "cancel-one-fixture-token", "", 200)
	if !strings.Contains(string(b), `"enrollmentPending":false`) || strings.Contains(string(b), str(challenge, "sessionId")) {
		t.Fatal("cancelled enrollment still present")
	}
	importBody, _ := json.Marshal(Object{"sessionId": str(challenge, "sessionId"), "bridgeToken": str(challenge, "bridgeToken"), "email": "fixture@example.invalid", "androidId": "12345", "accountToken": "fixture-only", "authorizedAccount": true})
	nativeWant(t, s, "POST", "/findhub/auth/import/cancel-one", adminKey, string(importBody), 401)

	// Renewal cancellation preserves the earlier account, but cannot promote
	// stale catalogue state to fresh or fabricate ownership.
	i, _ := s.store.Get("cancel-one")
	a, c, e := s.store.nativeFindHubRead(i.ID)
	if e != nil {
		t.Fatal(e)
	}
	a.State = "CATALOGUE_STALE"
	a.Email = "fixture@example.invalid"
	a.VerifiedAt = nowISO()
	a.AccountToken = "previous-fixture-only"
	a.AndroidID = "12345"
	a.LastAttempt = time.Now().Add(-3 * time.Minute).Unix()
	if _, e = s.store.nativeFindHubCAS(i.ID, c, a); e != nil {
		t.Fatal(e)
	}
	challenge = start()
	proof, _ = json.Marshal(Object{"sessionId": str(challenge, "sessionId"), "bridgeToken": str(challenge, "bridgeToken")})
	nativeWant(t, s, "POST", path, adminKey, string(proof), 200)
	a, _, e = s.store.nativeFindHubRead(i.ID)
	if e != nil || a.State != "CATALOGUE_STALE" || a.AccountToken != "previous-fixture-only" || a.Challenge != nil {
		t.Fatal("renewal cancellation modified previous account")
	}
}

func TestNativeFindHubProtocolStateIsScopedAndTruthful(t *testing.T) {
	t.Setenv("FINDHUB_UPSTREAM_URL", "")
	s, _ := setup(t)
	for _, name := range []string{"status-one", "status-two"} {
		b, _ := json.Marshal(Object{"instanceName": name, "token": name + "-fixture-token", "integration": findHubProvider, "findHubMode": "native"})
		nativeWant(t, s, "POST", "/instance/create", adminKey, string(b), 201)
	}
	path := "/findhub/protocol/state/status-one"
	nativeWant(t, s, "GET", path, "status-two-fixture-token", "", 401)
	b := nativeWant(t, s, "GET", path, "status-one-fixture-token", "", 200)
	if !strings.Contains(string(b), `"aasAvailable":false`) || !strings.Contains(string(b), `"connected":false`) || !strings.Contains(string(b), `"available":false`) {
		t.Fatal("initial state misreported")
	}
	i, _ := s.store.Get("status-one")
	a, c, e := s.store.nativeFindHubRead(i.ID)
	if e != nil {
		t.Fatal(e)
	}
	a.State = "CATALOGUE_READY"
	a.AccountToken = "not-exported-fixture-secret"
	a.AndroidID = "999111"
	a.Email = "fixture@example.invalid"
	a.VerifiedAt = nowISO()
	if _, e = s.store.nativeFindHubCAS(i.ID, c, a); e != nil {
		t.Fatal(e)
	}
	b = nativeWant(t, s, "GET", path, "status-one-fixture-token", "", 200)
	raw := string(b)
	for _, forbidden := range []string{a.AccountToken, a.AndroidID, a.Email, `"connected":true`, `"available":true`, `"registered":true`, `"ownerKeyCached":true`} {
		if strings.Contains(raw, forbidden) {
			t.Fatal("protocol state leaked account details or fabricated readiness")
		}
	}
	if !strings.Contains(raw, `"aasAvailable":true`) || !strings.Contains(raw, `"state":"CATALOGUE_READY"`) {
		t.Fatal("verified catalogue missing")
	}
}
