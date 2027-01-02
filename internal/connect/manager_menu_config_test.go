package connect

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagerMenuConsentAndRuntime(t *testing.T) {
	s, _ := setup(t)
	path := filepath.Join(s.dataDir, managerMenuFilename)
	initial, err := os.ReadFile(path)
	if err != nil || string(initial) != managerMenuDefault {
		t.Fatalf("missing defaults: %v", err)
	}
	features := func() map[string]bool {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "/manager/assets/runtime-config.js", nil))
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code)
		}
		var cfg struct {
			Features map[string]bool `json:"features"`
		}
		if e := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(w.Body.String(), "window.__CONNECT_WEB__ = "), ";\n")), &cfg); e != nil {
			t.Fatal(e)
		}
		if !cfg.Features["instanceTestMessage"] || !cfg.Features["voice"] || !cfg.Features["docs"] {
			t.Fatal("core disabled")
		}
		return cfg.Features
	}
	check := func(conv, msg, contact bool) {
		t.Helper()
		f := features()
		if f["conversations"] != conv || f["messages"] != msg || f["contacts"] != contact || f["testMessageContacts"] != contact {
			t.Fatalf("unexpected flags: %v", f)
		}
	}
	put := func(v string) {
		t.Helper()
		if e := os.WriteFile(path, []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	check(false, false, false)
	put("SHOW_CONVERSATIONS=true\nSHOW_MESSAGES=true\nSHOW_CONTACTS=true\n")
	check(false, false, false)
	put("\ufeff# comment\r\nSHOW_CONVERSATIONS=true\r\nSHOW_MESSAGES=false\r\nSHOW_CONTACTS=true\r\nCONSENT=" + managerMenuConsent + "\r\n")
	check(true, false, true)
	ensureManagerMenuConfig(s.dataDir) // must not overwrite explicit opt-in.
	check(true, false, true)
	put("SHOW_MESSAGES=true\nCONSENT=" + managerMenuConsent + "\n")
	check(false, true, false)
	for _, dirty := range []string{"SHOW_CONVERSATIONS=true\nSHOW_CONVERSATIONS=false", "SHOW_MESSAGES=TRUE", "EXTRA=true", "SHOW_CONTACTS=true\nCONSENT=wrong", "SHOW_MESSAGES=true\nCONSENT=" + managerMenuConsent + "\nCONSENT=" + managerMenuConsent, strings.Repeat("x", 8193)} {
		put(dirty + "\nCONSENT=" + managerMenuConsent + "\n")
		check(false, false, false)
	}
	// Direct authenticated REST remains available: only presentation changes.
	create(t, s, "privacy-fixture", "privacy-token")
	want(t, s, "POST", "/chat/findContacts/privacy-fixture", "privacy-token", `{"where":{}}`, 200)
	want(t, s, "GET", "/chat/findPublishedStatuses/privacy-fixture", "privacy-token", "", 200)
	if e := os.Remove(path); e != nil {
		t.Fatal(e)
	}
	check(false, false, false)
}
