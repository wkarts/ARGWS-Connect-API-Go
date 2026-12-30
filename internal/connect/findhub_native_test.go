package connect

import (
	"connect-api-go/internal/findhub"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func nativeWant(t *testing.T, s *Server, method, path, token, body string, status int) []byte {
	t.Helper()
	req := httptest.NewRequest(method, "https://fixture.invalid"+path, strings.NewReader(body))
	req.Header.Set("apikey", token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	return w.Body.Bytes()
}
func TestNativeFindHubCatalogueAccountBoundary(t *testing.T) {
	t.Setenv("FINDHUB_NATIVE_ENABLED", "")
	t.Setenv("FINDHUB_UPSTREAM_URL", "")
	s, _ := setup(t)
	count := 0
	s.nativeCatalogue = func(_ context.Context, email, id, token string) (findhub.CatalogueResult, error) {
		if email != "fixture@example.invalid" || id != "123456" || token != "synthetic-aas-account-token" {
			t.Fatal("credential scope mismatch")
		}
		count++
		if count == 1 {
			return findhub.CatalogueResult{Devices: []findhub.Device{{GoogleDeviceID: "fixture-one", Name: "Meu telefone", DeviceType: "PHONE", DeviceCodename: "fixture-codename", ProductName: "fixture-product", AndroidSDKVersion: 36, BatteryTier: "HIGH", LocateSupported: true, IMEI: "never-expose-fixture", AccessInformation: []findhub.Access{{Email: "another@example.invalid", IsOwner: true, HasAccess: true}, {ThisAccount: true, IsOwner: true, HasAccess: true}}}}}, nil
		}
		return findhub.CatalogueResult{Devices: []findhub.Device{{GoogleDeviceID: "fixture-two", Name: "Outro dispositivo", DeviceType: "KEYS"}}, Failures: []findhub.CatalogueFailure{{Selector: findhub.CatalogFastPair, StatusCode: 429}}}, nil
	}
	b := nativeWant(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"native","token":"native-fixture-token","integration":"GOOGLE-FIND-HUB"}`, 201)
	if !strings.Contains(string(b), nativeFindHubMode) || count != 0 {
		t.Fatal("native creation attempted provider call")
	}
	nativeWant(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"other","token":"other-fixture-token","integration":"GOOGLE-FIND-HUB","findHubMode":"native"}`, 201)
	nativeWant(t, s, "GET", "/findhub/devices/native", "native-fixture-token", "", 409)
	nativeWant(t, s, "POST", "/findhub/auth/start/native", "native-fixture-token", `{"email":"fixture@example.invalid"}`, 403)
	// A spoofed proxy header on clear-text transport must not authorize enrollment.
	req := httptest.NewRequest("POST", "http://localhost/findhub/auth/start/native", strings.NewReader(`{"email":"fixture@example.invalid"}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("apikey", adminKey)
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatal("forwarded TLS accepted")
	}
	b = nativeWant(t, s, "POST", "/findhub/auth/start/native", adminKey, `{"email":"fixture@example.invalid"}`, 201)
	var challenge Object
	if json.Unmarshal(b, &challenge) != nil {
		t.Fatal("challenge malformed")
	}
	body := Object{"sessionId": str(challenge, "sessionId"), "bridgeToken": str(challenge, "bridgeToken"), "email": "fixture@example.invalid", "androidId": "123456", "accountToken": "synthetic-aas-account-token", "authorizedAccount": true}
	raw, _ := json.Marshal(body)
	nativeWant(t, s, "POST", "/findhub/auth/import/other", adminKey, string(raw), 401)
	nativeWant(t, s, "POST", "/findhub/auth/import/native", "native-fixture-token", string(raw), 403)
	if count != 0 {
		t.Fatal("unauthorized provider call")
	}
	b = nativeWant(t, s, "POST", "/findhub/auth/import/native", adminKey, string(raw), 200)
	if strings.Contains(string(b), "synthetic-aas-account-token") || !strings.Contains(string(b), `"ready":false`) {
		t.Fatal("secret or false live-ready")
	}
	nativeWant(t, s, "POST", "/findhub/auth/import/native", adminKey, string(raw), 401)
	if count != 1 {
		t.Fatal("challenge replay")
	}
	i, _ := s.store.Get("native")
	a, c, e := s.store.nativeFindHubRead(i.ID)
	if e != nil || a.AccountToken != "synthetic-aas-account-token" || strings.Contains(c, a.AccountToken) || strings.Contains(c, a.Email) {
		t.Fatal("account encryption failed")
	}
	b = nativeWant(t, s, "GET", "/findhub/devices/native", "native-fixture-token", "", 200)
	if strings.Contains(string(b), "never-expose-fixture") || strings.Contains(string(b), "another@example.invalid") || !strings.Contains(string(b), `"locateSupported":false`) || !strings.Contains(string(b), `"ownerVerified":true`) || !strings.Contains(string(b), `"deviceCodename":"fixture-codename"`) || !strings.Contains(string(b), `"androidSdkVersion":36`) {
		t.Fatal("privacy or capability violation")
	}
	nativeWant(t, s, "GET", "/findhub/devices/native", "other-fixture-token", "", 401)
	nativeWant(t, s, "POST", "/findhub/devices/refresh/native", "native-fixture-token", "", 429)
	a.LastAttempt = time.Now().Add(-2 * time.Minute).Unix()
	if _, e = s.store.nativeFindHubCAS(i.ID, c, a); e != nil {
		t.Fatal(e)
	}
	b = nativeWant(t, s, "POST", "/findhub/devices/refresh/native", "native-fixture-token", "", 200)
	if !strings.Contains(string(b), "fixture-one") || !strings.Contains(string(b), "fixture-two") {
		t.Fatal("partial catalogue discarded prior metadata")
	}
	nativeWant(t, s, "POST", "/findhub/disconnect/native", "native-fixture-token", "", 200)
	nativeWant(t, s, "GET", "/findhub/devices/native", "native-fixture-token", "", 409)
	nativeWant(t, s, "POST", "/findhub/auth/start/native", adminKey, `{"email":"different@example.invalid"}`, 409)
	if count != 2 {
		t.Fatal("unexpected provider traffic")
	}
}

func TestNativeFindHubOwnerVerification(t *testing.T) {
	for _, access := range []findhub.Access{{ThisAccount: true, HasAccess: true}, {IsOwner: true, HasAccess: true}, {ThisAccount: true, IsOwner: true}} {
		devices, err := projectNativeCatalogue("fixture", findhub.CatalogueResult{Devices: []findhub.Device{{GoogleDeviceID: "fixture", AccessInformation: []findhub.Access{access}}}}, nil)
		if err != nil || len(devices) != 1 || devices[0].OwnerVerified {
			t.Fatal("unverified ownership")
		}
	}
}

func TestNativeFindHubEmailIntentAndEnrollment(t *testing.T) {
	t.Setenv("FINDHUB_UPSTREAM_URL", "")
	s, _ := setup(t)
	count := 0
	s.nativeCatalogue = func(_ context.Context, email, id, token string) (findhub.CatalogueResult, error) {
		count++
		if email != "owner@example.invalid" || id != "123456" || token != "synthetic-authorized-account-token" {
			t.Fatal("invalid synthetic account scope")
		}
		return findhub.CatalogueResult{Devices: []findhub.Device{}}, nil
	}
	nativeWant(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"bad-email","integration":"GOOGLE-FIND-HUB","findHubMode":"native","findHubEmail":"invalid"}`, 400)
	req := httptest.NewRequest("POST", "http://not-local.invalid/instance/create", strings.NewReader(`{"instanceName":"insecure","integration":"GOOGLE-FIND-HUB","findHubMode":"native","findHubEmail":"owner@example.invalid"}`))
	req.Header.Set("apikey", adminKey)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("unsafe email creation accepted")
	}
	nativeWant(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"email-intent","token":"email-intent-local-token","integration":"GOOGLE-FIND-HUB","findHubMode":"native","findHubEmail":" Owner@Example.Invalid "}`, 201)
	statusPath := "/findhub/auth/status/email-intent"
	token := "email-intent-local-token"
	raw := nativeWant(t, s, "GET", statusPath, token, "", 200)
	if !strings.Contains(string(raw), `"email":"owner@example.invalid"`) || !strings.Contains(string(raw), `"linked":false`) || !strings.Contains(string(raw), `"enrollmentAvailable":true`) || !strings.Contains(string(raw), `"enrollmentPending":false`) || count != 0 {
		t.Fatal("email intent incorrectly authorized")
	}
	i, _ := s.store.Get("email-intent")
	a, cipher, e := s.store.nativeFindHubRead(i.ID)
	if e != nil || a.Email != "owner@example.invalid" || strings.Contains(cipher, a.Email) {
		t.Fatal("email intent not stored privately")
	}
	raw = nativeWant(t, s, "POST", "/findhub/auth/start/email-intent", adminKey, `{"email":"owner@example.invalid"}`, 201)
	var challenge Object
	if json.Unmarshal(raw, &challenge) != nil {
		t.Fatal("invalid challenge")
	}
	pending := nativeWant(t, s, "GET", statusPath, token, "", 200)
	if !strings.Contains(string(pending), `"enrollmentPending":true`) || strings.Contains(string(pending), str(challenge, "bridgeToken")) || strings.Contains(string(pending), str(challenge, "sessionId")) || count != 0 {
		t.Fatal("challenge leaked or invoked provider")
	}
	body := Object{"sessionId": str(challenge, "sessionId"), "bridgeToken": str(challenge, "bridgeToken"), "email": "owner@example.invalid", "androidId": "123456", "accountToken": "synthetic-authorized-account-token", "authorizedAccount": false}
	b, _ := json.Marshal(body)
	nativeWant(t, s, "POST", "/findhub/auth/import/email-intent", adminKey, string(b), 400)
	if count != 0 {
		t.Fatal("provider reached without explicit confirmation")
	}
	body["authorizedAccount"] = true
	b, _ = json.Marshal(body)
	raw = nativeWant(t, s, "POST", "/findhub/auth/import/email-intent", adminKey, string(b), 200)
	if count != 1 || !strings.Contains(string(raw), `"catalogueReady":true`) || !strings.Contains(string(raw), `"ready":false`) || !strings.Contains(string(raw), `"enrollmentPending":false`) || strings.Contains(string(raw), "synthetic-authorized-account-token") {
		t.Fatal("catalogue authorization misreported or exposed secret")
	}
	nativeWant(t, s, "POST", "/findhub/auth/import/email-intent", adminKey, string(b), 401)
}

func TestNativeFindHubSynchronizationFailureAndRecovery(t *testing.T) {
	t.Setenv("FINDHUB_UPSTREAM_URL", "")
	s, _ := setup(t)
	outcome := "initial"
	s.nativeCatalogue = func(_ context.Context, email, android, token string) (findhub.CatalogueResult, error) {
		if email != "fixture@example.invalid" || android != "987654" || token != "fixture-account-token" {
			t.Fatal("provider account scope changed")
		}
		switch outcome {
		case "initial":
			return findhub.CatalogueResult{Devices: []findhub.Device{
				{GoogleDeviceID: "owned-fixture", AccessInformation: []findhub.Access{{ThisAccount: true, HasAccess: true, IsOwner: true}}},
			}}, nil
		case "temporary":
			return findhub.CatalogueResult{}, &findhub.AuthFailure{Code: "rate_limited", Status: 429}
		case "reauthorize":
			return findhub.CatalogueResult{}, &findhub.AuthFailure{Code: "account_mismatch", Status: 200}
		default:
			return findhub.CatalogueResult{Devices: []findhub.Device{}}, nil
		}
	}
	const token = "scoped-local-fixture"
	const name = "sync-fixture"
	nativeWant(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"sync-fixture","token":"scoped-local-fixture","integration":"GOOGLE-FIND-HUB","findHubMode":"native"}`, 201)
	enroll := func() {
		raw := nativeWant(t, s, "POST", "/findhub/auth/start/"+name, adminKey, `{"email":"fixture@example.invalid"}`, 201)
		var challenge Object
		if json.Unmarshal(raw, &challenge) != nil {
			t.Fatal("invalid challenge")
		}
		body, _ := json.Marshal(Object{"sessionId": str(challenge, "sessionId"), "bridgeToken": str(challenge, "bridgeToken"), "email": "fixture@example.invalid", "androidId": "987654", "accountToken": "fixture-account-token", "authorizedAccount": true})
		nativeWant(t, s, "POST", "/findhub/auth/import/"+name, adminKey, string(body), 200)
	}
	enroll()
	status := func() string {
		return string(nativeWant(t, s, "GET", "/findhub/auth/status/"+name, token, "", 200))
	}
	wait := func() {
		i, _ := s.store.Get(name)
		a, cipher, e := s.store.nativeFindHubRead(i.ID)
		if e != nil {
			t.Fatal(e)
		}
		a.LastAttempt = time.Now().Add(-2 * time.Minute).Unix()
		if _, e = s.store.nativeFindHubCAS(i.ID, cipher, a); e != nil {
			t.Fatal(e)
		}
	}
	if raw := status(); !strings.Contains(raw, `"catalogueCount":1`) || !strings.Contains(raw, `"refreshAvailable":false`) {
		t.Fatal("initial status mismatch")
	}
	wait()
	if !strings.Contains(status(), `"refreshAvailable":true`) {
		t.Fatal("refresh unavailable after throttle")
	}
	outcome = "temporary"
	nativeWant(t, s, "POST", "/findhub/devices/refresh/"+name, token, "", 503)
	if raw := status(); !strings.Contains(raw, `"state":"CATALOGUE_STALE"`) || !strings.Contains(raw, `"failureCode":"rate_limited"`) || !strings.Contains(raw, `"linked":true`) {
		t.Fatal("temporary failure lost account or diagnostics")
	}
	if raw := string(nativeWant(t, s, "GET", "/findhub/devices/"+name, token, "", 200)); !strings.Contains(raw, `"catalogueStale":true`) || !strings.Contains(raw, `"ownerVerified":false`) {
		t.Fatal("stale catalogue retained ownership proof")
	}
	wait()
	outcome = "reauthorize"
	nativeWant(t, s, "POST", "/findhub/devices/refresh/"+name, token, "", 503)
	if raw := status(); !strings.Contains(raw, `"state":"AUTH_REQUIRED"`) || !strings.Contains(raw, `"failureCode":"account_mismatch"`) || !strings.Contains(raw, `"linked":false`) || strings.Contains(raw, "catalogueCount") {
		t.Fatal("revoked account retained authority")
	}
	i, _ := s.store.Get(name)
	a, _, e := s.store.nativeFindHubRead(i.ID)
	if e != nil || a.AccountToken != "" || a.AndroidID != "" || len(a.Catalogue) != 0 {
		t.Fatal("revoked credentials or metadata retained")
	}
	nativeWant(t, s, "GET", "/findhub/devices/"+name, token, "", 409)
	outcome = "empty"
	enroll()
	if raw := status(); !strings.Contains(raw, `"catalogueCount":0`) || !strings.Contains(raw, `"failureCode":""`) {
		t.Fatal("new verified empty catalogue not respected")
	}
}

func TestNativeFindHubPartialAndConflictingOwnerProof(t *testing.T) {
	prev, err := projectNativeCatalogue("fixture", findhub.CatalogueResult{Devices: []findhub.Device{{GoogleDeviceID: "old", AccessInformation: []findhub.Access{{ThisAccount: true, HasAccess: true, IsOwner: true}}}}}, nil)
	if err != nil || !prev[0].OwnerVerified {
		t.Fatal("initial ownership fixture invalid")
	}
	out, err := projectNativeCatalogue("fixture", findhub.CatalogueResult{
		Failures: []findhub.CatalogueFailure{{Selector: findhub.CatalogAuto, StatusCode: 503}},
		Devices:  []findhub.Device{{GoogleDeviceID: "new", AccessInformation: []findhub.Access{{ThisAccount: true, HasAccess: true, IsOwner: true}, {ThisAccount: true, HasAccess: false, IsOwner: true}}}},
	}, prev)
	if err != nil || len(out) != 2 {
		t.Fatal("partial catalogue retention failed")
	}
	for _, device := range out {
		if device.OwnerVerified || (device.GoogleDeviceID == "old") != device.CatalogueStale {
			t.Fatal("ambiguous or stale proof accepted")
		}
	}
}
