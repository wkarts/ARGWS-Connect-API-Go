package connect

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"connect-api-go/internal/findhub"
)

func TestNativeFindHubTrackingSettingsContract(t *testing.T) {
	t.Setenv("FINDHUB_UPSTREAM_URL", "")
	t.Setenv("FINDHUB_DEFAULT_TRACKING_INTERVAL_SECONDS", "60")
	s, _ := setup(t)
	const tok = "fixture-settings-token"
	const other = "fixture-settings-other"
	nativeWant(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"settings-a","token":"`+tok+`","integration":"GOOGLE-FIND-HUB"}`, 201)
	nativeWant(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"settings-b","token":"`+other+`","integration":"GOOGLE-FIND-HUB"}`, 201)
	path := "/findhub/tracking/settings/settings-a"
	var initial findhub.TrackingSettings
	if json.Unmarshal(nativeWant(t, s, "GET", path, tok, "", 200), &initial) != nil || initial.IntervalSeconds != 60 {
		t.Fatal("defaults")
	}
	nativeWant(t, s, "PUT", path, other, `{"intervalSeconds":0}`, 401)
	nativeWant(t, s, "PUT", path, tok, `{"intervalSeconds":86401}`, 400)
	nativeWant(t, s, "PUT", path, tok, `{"historyEnabled":null}`, 400)
	nativeWant(t, s, "PUT", path, tok, `{"unknown":true}`, 400)
	raw := nativeWant(t, s, "PUT", path, tok, `{"intervalSeconds":0,"historyEnabled":false,"timeoutMs":1000}`, 200)
	var v findhub.TrackingSettings
	if json.Unmarshal(raw, &v) != nil || v.IntervalSeconds != 0 || v.HistoryEnabled || v.TimeoutMS != 1000 || v.RetentionDays != initial.RetentionDays {
		t.Fatal("merge")
	}
	i, _ := s.store.Get("settings-a")
	read, cipher, e := s.store.nativeTrackingSettingsRead(i.ID)
	if e != nil || read != v || strings.Contains(cipher, "intervalSeconds") || cipher == "" {
		t.Fatal("encrypted settings")
	}
	var cipherAfter string
	if err := s.store.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?", i.ID, nativeTrackingSettingsKind, nativeTrackingSettingsID).Scan(&cipherAfter); err != nil || cipherAfter != cipher {
		t.Fatal("cipher state")
	}
	var b findhub.TrackingSettings
	if json.Unmarshal(nativeWant(t, s, "GET", "/findhub/tracking/settings/settings-b", other, "", 200), &b) != nil || b.IntervalSeconds != 60 {
		t.Fatal("cross-instance leak")
	}
	nativeWant(t, s, "PUT", path, tok, `{"timeoutMs":2000}`, 200)
	if err := s.store.nativeTrackingSettingsSave(i.ID, cipher, v); err == nil {
		t.Fatal("stale writer accepted")
	}
	req := httptest.NewRequest("GET", "https://fixture.invalid"+path, nil)
	req.Header.Set("apikey", tok)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 || w.Header().Get("X-Connect-FindHub-Tracking") != "inactive" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("configuration falsely advertised as live tracking")
	}
	account, _, e := s.store.nativeFindHubRead(i.ID)
	if e != nil || account.State != "WAITING_AUTH" || len(account.Catalogue) != 0 || account.AccountToken != "" {
		t.Fatal("settings changed provider authorization")
	}
}
