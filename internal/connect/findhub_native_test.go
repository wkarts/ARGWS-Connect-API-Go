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
