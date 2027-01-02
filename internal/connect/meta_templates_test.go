package connect

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func graphFixtureRequest(t *testing.T, s *Server, method, path, token, body string, status int) Object {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("want %d got %d %s", status, w.Code, w.Body.String())
	}
	var v Object
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	return v
}

func TestGraphLocalTemplateListAndRender(t *testing.T) {
	t.Setenv("META_COMPAT_ENABLED", "true")
	s, fakes := setup(t)
	create(t, s, "one", "one-token")
	i, _ := s.store.Get("one")
	if _, e := s.store.db.Exec("UPDATE instances SET number=? WHERE id=?", "5511999991234", i.ID); e != nil {
		t.Fatal(e)
	}
	want(t, s, "GET", "/instance/connect/one", "one-token", "", 200)
	fakes["one"].mu.Lock()
	fakes["one"].state = "open"
	fakes["one"].mu.Unlock()
	list := graphFixtureRequest(t, s, "GET", "/graph/v27.0/5511999991234/message_templates", "one-token", "", 200)
	if len(objectArray(list["data"])) == 0 {
		t.Fatal("local catalog missing")
	}
	pay := `{"messaging_product":"whatsapp","to":"5511999997777","type":"template","template":{"name":"hello","language":{"code":"pt_BR"}}}`
	graphFixtureRequest(t, s, "POST", "/graph/v27.0/5511999991234/messages", "one-token", pay, 200)
	graphFixtureRequest(t, s, "POST", "/graph/v27.0/5511999991234/messages", "one-token", strings.Replace(pay, "hello", "inexistent", 1), 404)
}
