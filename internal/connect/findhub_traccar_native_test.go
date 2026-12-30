package connect

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type traccarFixtureTransport func(*http.Request) (*http.Response, error)

func (f traccarFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func traccarFixtureResponse(code int, v any) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{"Content-Type": {"application/json"}}}
}
func traccarFixtureAccount(t *testing.T, s *Server, name, token string) (Instance, nativeFindHubAccount, string) {
	t.Helper()
	nativeWant(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"`+name+`","token":"`+token+`","integration":"GOOGLE-FIND-HUB","findHubMode":"native"}`, 201)
	i, e := s.store.Get(name)
	if e != nil {
		t.Fatal(e)
	}
	a, c, e := s.store.nativeFindHubRead(i.ID)
	if e != nil {
		t.Fatal(e)
	}
	a.State = "CATALOGUE_READY"
	a.AccountToken = "synthetic-account-" + name
	a.VerifiedAt = nowISO()
	a.Catalogue = []nativeFindHubDevice{
		{ID: "fh_owned", GoogleDeviceID: "synthetic-google-id-do-not-forward", Name: "Synthetic private name", OwnerVerified: true},
		{ID: "fh_shared", GoogleDeviceID: "synthetic-shared", Name: "Shared fixture", OwnerVerified: false},
	}
	c, e = s.store.nativeFindHubCAS(i.ID, c, a)
	if e != nil {
		t.Fatal(e)
	}
	return i, a, c
}
func TestNativeTraccarConfigAndScopedBinding(t *testing.T) {
	t.Setenv("FINDHUB_UPSTREAM_URL", "")
	t.Setenv("TRACCAR_ENABLED", "")
	t.Setenv("TRACCAR_ALLOWED_ORIGINS", "https://rest.fixture.invalid,https://receiver.fixture.invalid,https://new.fixture.invalid")
	s, _ := setup(t)
	i, a, accountCipher := traccarFixtureAccount(t, s, "traccar-test", "fixture-instance-token")
	_, _, _ = traccarFixtureAccount(t, s, "other-traccar-test", "fixture-other-token")
	restToken := "fixture-dedicated-traccar-token"
	var created *nativeTraccarRemote
	calls, posts := 0, 0
	var redirect bool
	var wrongOwner bool
	s.network.Client.Transport = traccarFixtureTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Scheme != "https" || r.URL.Host != "rest.fixture.invalid" && r.URL.Host != "new.fixture.invalid" || r.URL.Path != "/api/devices" || r.Header.Get("Authorization") != "Bearer "+restToken || strings.Contains(r.URL.RawQuery, restToken) || r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected remote scope")
		}
		if redirect {
			resp := traccarFixtureResponse(302, Object{})
			resp.Header.Set("Location", "https://receiver.fixture.invalid/api/devices")
			return resp, nil
		}
		switch r.Method {
		case "GET":
			if len(r.URL.Query()) != 1 || len(r.URL.Query().Get("uniqueId")) != 48 {
				t.Fatal("unscoped REST read")
			}
			if created != nil && r.URL.Query().Get("uniqueId") == created.UniqueID {
				row := *created
				if wrongOwner {
					row.Attributes = map[string]any{"connectInstanceId": "other", "connectDeviceId": "fh_owned"}
				}
				return traccarFixtureResponse(200, []nativeTraccarRemote{row}), nil
			}
			return traccarFixtureResponse(200, []nativeTraccarRemote{}), nil
		case "POST":
			posts++
			b, e := io.ReadAll(r.Body)
			if e != nil {
				t.Fatal(e)
			}
			if bytes.Contains(b, []byte("synthetic-google-id")) || bytes.Contains(b, []byte("Synthetic private name")) || bytes.Contains(b, []byte("latitude")) || bytes.Contains(b, []byte("longitude")) || bytes.Contains(b, []byte(restToken)) {
				t.Fatal("private data sent")
			}
			var row nativeTraccarRemote
			if json.Unmarshal(b, &row) != nil || row.UniqueID != nativeTraccarUnique(i.ID, "fh_owned") || row.Attributes["connectInstanceId"] != i.ID || row.Attributes["connectDeviceId"] != "fh_owned" {
				t.Fatal("remote mapping mismatch")
			}
			row.ID = 17
			created = &row
			return traccarFixtureResponse(200, row), nil
		default:
			t.Fatal("remote mutation not supported")
			return nil, nil
		}
	})
	config := `{"mode":"external","url":"https://rest.fixture.invalid","receiverUrl":"https://receiver.fixture.invalid","token":"` + restToken + `","timeoutMs":10000}`
	getConfig := "/findhub/traccar/configuration/traccar-test"
	provision := "/findhub/traccar/provision/fh_owned/traccar-test"
	binding := "/findhub/traccar/fh_owned/traccar-test"
	body := nativeWant(t, s, "GET", getConfig, "fixture-instance-token", "", 200)
	if !strings.Contains(string(body), `"mode":"disabled"`) || !strings.Contains(string(body), `"positionForwardingAvailable":false`) {
		t.Fatal("false native tracking capability")
	}
	nativeWant(t, s, "PUT", getConfig, adminKey, config, 409)
	t.Setenv("TRACCAR_ENABLED", "true")
	nativeWant(t, s, "PUT", getConfig, "fixture-instance-token", config, 403)
	nativeWant(t, s, "GET", getConfig, "fixture-other-token", "", 401)
	for _, badURL := range []string{"http://rest.fixture.invalid", "https://unknown.fixture.invalid", "https://rest.fixture.invalid/path", "https://rest.fixture.invalid/?q=1", "https://user@rest.fixture.invalid", "https://rest.fixture.invalid/#x"} {
		r := httptest.NewRequest("PUT", "https://fixture.invalid"+getConfig, strings.NewReader(strings.Replace(config, "https://rest.fixture.invalid", badURL, 1)))
		r.Header.Set("apikey", adminKey)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code < 400 {
			t.Fatal("bad origin accepted")
		}
	}
	if calls != 0 {
		t.Fatal("invalid/unauthorized request reached external transport")
	}
	redirect = true
	nativeWant(t, s, "PUT", getConfig, adminKey, config, 502)
	redirect = false
	if calls != 1 {
		t.Fatal("redirect followed")
	}
	body = nativeWant(t, s, "PUT", getConfig, adminKey, config, 200)
	if strings.Contains(string(body), restToken) || !strings.Contains(string(body), `"hasToken":true`) {
		t.Fatal("token exposed")
	}
	var cipher string
	if e := s.store.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=?", i.ID, nativeTraccarKind).Scan(&cipher); e != nil || strings.Contains(cipher, restToken) {
		t.Fatal("unencrypted token")
	}
	if calls != 2 {
		t.Fatal("config touched unrelated remote API")
	}
	nativeWant(t, s, "POST", provision, "fixture-instance-token", "", 403)
	nativeWant(t, s, "POST", "/findhub/traccar/provision/fh_shared/traccar-test", adminKey, "", 403)
	nativeWant(t, s, "POST", "/findhub/traccar/provision/unknown/traccar-test", adminKey, "", 404)
	nativeWant(t, s, "GET", "/findhub/traccar/fh_owned/traccar-test", "fixture-other-token", "", 401)
	if calls != 2 {
		t.Fatal("device scope denial reached external transport")
	}
	a.Partial = true
	accountCipher, _ = s.store.nativeFindHubCAS(i.ID, accountCipher, a)
	nativeWant(t, s, "POST", provision, adminKey, "", 409)
	a.Partial = false
	a.VerifiedAt = time.Now().Add(-20 * time.Minute).UTC().Format(time.RFC3339)
	accountCipher, _ = s.store.nativeFindHubCAS(i.ID, accountCipher, a)
	nativeWant(t, s, "POST", provision, adminKey, "", 409)
	a.VerifiedAt = nowISO()
	accountCipher, _ = s.store.nativeFindHubCAS(i.ID, accountCipher, a)
	if calls != 2 {
		t.Fatal("stale/partial catalogue reached external transport")
	}
	body = nativeWant(t, s, "POST", provision, adminKey, "", 200)
	if !strings.Contains(string(body), `"traccarNumericId":17`) || !strings.Contains(string(body), `"positionForwardingAvailable":false`) {
		t.Fatal("binding capability mismatch")
	}
	nativeWant(t, s, "POST", provision, adminKey, "", 200)
	if posts != 1 {
		t.Fatal("provision is not idempotent")
	}
	wrongOwner = true
	nativeWant(t, s, "POST", provision, adminKey, "", 409)
	wrongOwner = false
	saved := created
	created = nil
	nativeWant(t, s, "POST", provision, adminKey, "", 409)
	if posts != 1 {
		t.Fatal("stale binding caused an unauthorized recreation")
	}
	created = saved
	body = nativeWant(t, s, "GET", binding, "fixture-instance-token", "", 200)
	if strings.Contains(string(body), restToken) || !strings.Contains(string(body), `"traccarNumericId":17`) {
		t.Fatal("missing scoped local binding")
	}
	nativeWant(t, s, "PUT", binding, adminKey, `{"enabled":true,"url":"https://receiver.fixture.invalid","deviceId":"arbitrary-other"}`, 409)
	exact := `{"enabled":false,"url":"https://receiver.fixture.invalid","deviceId":"` + nativeTraccarUnique(i.ID, "fh_owned") + `"}`
	nativeWant(t, s, "PUT", binding, adminKey, exact, 200)
	nativeWant(t, s, "PUT", binding, adminKey, strings.Replace(exact, "false", "true", 1), 200)
	before := calls
	nativeWant(t, s, "POST", "/findhub/locate/fh_owned/traccar-test", adminKey, "{}", 501)
	nativeWant(t, s, "DELETE", binding, adminKey, "", 204)
	nativeWant(t, s, "GET", binding, "fixture-instance-token", "", 200)
	nativeWant(t, s, "PUT", getConfig, adminKey, `{"mode":"disabled"}`, 200)
	if calls != before {
		t.Fatal("native tracking, local removal or disable transmitted to remote")
	}
	if created == nil {
		t.Fatal("remote historical record deleted")
	}
}

func TestNativeTraccarRejectsConcurrentAccountChange(t *testing.T) {
	t.Setenv("FINDHUB_UPSTREAM_URL", "")
	t.Setenv("TRACCAR_ENABLED", "true")
	t.Setenv("TRACCAR_ALLOWED_ORIGINS", "https://rest.fixture.invalid,https://receiver.fixture.invalid")
	s, _ := setup(t)
	i, a, cipher := traccarFixtureAccount(t, s, "traccar-race", "race-fixture-token")
	restToken := "race-fixture-dedicated-token"
	calls := 0
	s.network.Client.Transport = traccarFixtureTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.Host != "rest.fixture.invalid" || r.Header.Get("Authorization") != "Bearer "+restToken {
			t.Fatal("unexpected race request")
		}
		a.State = "WAITING_AUTH"
		a.AccountToken = ""
		if _, e := s.store.nativeFindHubCAS(i.ID, cipher, a); e != nil {
			t.Fatal(e)
		}
		return traccarFixtureResponse(200, []nativeTraccarRemote{}), nil
	})
	route := "/findhub/traccar/configuration/traccar-race"
	input := `{"mode":"external","url":"https://rest.fixture.invalid","receiverUrl":"https://receiver.fixture.invalid","token":"` + restToken + `"}`
	nativeWant(t, s, "PUT", route, adminKey, input, 409)
	if calls != 1 {
		t.Fatal("unexpected number of external calls")
	}
	result := nativeWant(t, s, "GET", route, "race-fixture-token", "", 200)
	if !strings.Contains(string(result), `"mode":"disabled"`) || strings.Contains(string(result), restToken) {
		t.Fatal("stale account configuration persisted")
	}
}
