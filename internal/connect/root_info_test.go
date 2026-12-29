package connect

import (
	"crypto/tls"
	"encoding/json"
	"net/http/httptest"
	"testing"

	waStore "go.mau.fi/whatsmeow/store"
)

func TestRootInfoCompatibleNodeFields(t *testing.T) {
	s, _ := setup(t)
	s.serverURL = "https://api.fixture.invalid/"
	req := httptest.NewRequest("GET", "http://127.0.0.1:28182/", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	var out Object
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatal("root request failed")
	}
	if out["status"] != float64(200) || out["clientName"] != connectClientName || out["version"] != Version ||
		out["manager"] != "https://api.fixture.invalid/manager" || out["whatsappWebVersion"] != waStore.GetWAVersion().String() || out["provider"] != "WHATSAPP-WHATSMEOW" {
		t.Fatal("incompatible root contract", out)
	}
	if got := managerDisplayURL("", req); got != "http://127.0.0.1:28182/manager" {
		t.Fatal(got)
	}
	req.TLS = &tls.ConnectionState{}
	if got := managerDisplayURL("", req); got != "https://127.0.0.1:28182/manager" {
		t.Fatal(got)
	}
	if got := managerDisplayURL("https://user:secret@example.invalid", req); got != "/manager" {
		t.Fatal("credentials reflected")
	}
}
