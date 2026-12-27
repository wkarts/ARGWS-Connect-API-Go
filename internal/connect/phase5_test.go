package connect

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSocketIOEngineV4ScopedPolling(t *testing.T) {
	t.Setenv("WEBSOCKET_ENABLED", "true")
	t.Setenv("WEBSOCKET_GLOBAL_EVENTS", "true")
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	want(t, s, "POST", "/websocket/set/one", "one-token", `{"websocket":{"enabled":true,"events":["MESSAGES_UPSERT"]}}`, 201)
	// Emit before a namespace is connected: must not create an unauthenticated namespace.
	i, _ := s.store.Get("one")
	s.enqueue(i, Event{Name: "messages.upsert", Data: Object{"fixture": "early"}})
	srv := httptest.NewServer(s)
	defer srv.Close()
	cli := &http.Client{Timeout: 4 * time.Second}
	base := srv.URL + "/socket.io/?EIO=4&transport=polling"
	exchange := func(method, path, body string) string {
		r, _ := http.NewRequest(method, path, strings.NewReader(body))
		if method == "POST" {
			r.Header.Set("Content-Type", "text/plain;charset=UTF-8")
		}
		resp, e := cli.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		v, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatal(resp.StatusCode, string(v))
		}
		return string(v)
	}
	open := func() string {
		raw := exchange("GET", base, "")
		if !strings.HasPrefix(raw, "0") {
			t.Fatal(raw)
		}
		var v Object
		_ = json.Unmarshal([]byte(raw[1:]), &v)
		return base + "&sid=" + str(v, "sid")
	}
	wrong := open()
	exchange("POST", wrong, `40/one,{"apikey":"two-token"}`)
	if msg := exchange("GET", wrong, ""); !strings.HasPrefix(msg, "44/one,") {
		t.Fatal("unauthorized namespace accepted", msg)
	}
	good := open()
	exchange("POST", good, `40/one,{"apikey":"one-token"}`)
	if msg := exchange("GET", good, ""); !strings.HasPrefix(msg, "40/one,") {
		t.Fatal("socket namespace connection failed", msg)
	}
	s.enqueue(i, Event{Name: "messages.upsert", Data: Object{"fixture": "allowed"}})
	msg := exchange("GET", good, "")
	if !strings.Contains(msg, `42/one,["messages.upsert"`) || !strings.Contains(msg, "allowed") || strings.Contains(msg, "one-token") {
		t.Fatal(msg)
	}
	exchange("POST", good, "1")
}

func TestMetaOfficialProviderAndSignedWebhook(t *testing.T) {
	t.Setenv("META_BUSINESS_ENABLED", "true")
	t.Setenv("WA_BUSINESS_TOKEN_WEBHOOK", "fixture-verify")
	t.Setenv("META_WEBHOOK_APP_SECRET", "fixture-app-secret")
	s, _ := setup(t)
	var sent Object
	s.metaRequest = func(_ context.Context, method, path, token, ct string, body io.Reader) (Object, error) {
		if token != "fixture-meta-access" {
			t.Fatalf("unexpected credential")
		}
		if strings.HasPrefix(path, "/12345678901?") {
			return Object{"id": "12345678901", "display_phone_number": "+55 11 99999-0000", "verified_name": "Fixture"}, nil
		}
		if strings.HasPrefix(path, "/98765432101/phone_numbers") {
			return Object{"data": []any{Object{"id": "12345678901"}}}, nil
		}
		if path == "/12345678901/messages" && method == "POST" {
			if err := json.NewDecoder(body).Decode(&sent); err != nil {
				t.Fatal(err)
			}
			return Object{"messages": []any{Object{"id": "wamid.fixture"}}}, nil
		}
		if strings.HasPrefix(path, "/98765432101/message_templates") {
			return Object{"id": "44444444444", "data": []any{Object{"id": "44444444444", "name": "fixture"}}}, nil
		}
		t.Errorf("unexpected simulated Graph request: %s %s", method, path)
		return nil, ErrUnsupported
	}
	b := want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"meta","integration":"WHATSAPP-BUSINESS","token":"local-meta-token","metaAccessToken":"fixture-meta-access","number":"12345678901","businessId":"98765432101"}`, 201)
	if strings.Contains(string(b), "fixture-meta-access") {
		t.Fatal("credential leaked")
	}
	want(t, s, "POST", "/message/sendText/meta", "local-meta-token", `{"number":"5511999991234","text":"fixture message"}`, 201)
	if str(sent, "type") != "text" || str(asObject(sent["text"]), "body") != "fixture message" {
		t.Fatal(sent)
	}
	want(t, s, "GET", "/template/find/meta", "local-meta-token", "", 200)
	r := httptest.NewRequest("GET", "/webhook/meta?hub.mode=subscribe&hub.verify_token=fixture-verify&hub.challenge=3421", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "3421" {
		t.Fatal(w.Code, w.Body.String())
	}
	raw := `{"object":"whatsapp_business_account","entry":[{"id":"98765432101","changes":[{"value":{"metadata":{"phone_number_id":"12345678901"},"messages":[{"id":"wamid.inbound.fixture","from":"5511999991234","timestamp":"1730000000","type":"text","text":{"body":"fixture incoming"}}]}}]}]}`
	webhook := func(signature string, status int) {
		r := httptest.NewRequest("POST", "/webhook/meta", strings.NewReader(raw))
		r.Header.Set("X-Hub-Signature-256", signature)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%d: %s", w.Code, w.Body.String())
		}
	}
	webhook("invalid", 403)
	mac := hmac.New(sha256.New, []byte("fixture-app-secret"))
	mac.Write([]byte(raw))
	signature := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	webhook(signature, 200)
	webhook(signature, 200)
	i, _ := s.store.Get("meta")
	var n int
	if e := s.store.db.QueryRow("SELECT count(*) FROM meta_events WHERE instance_id=?", i.ID).Scan(&n); e != nil || n != 1 {
		t.Fatal(n, e)
	}
}

func TestGraphFacadeScopedSend(t *testing.T) {
	t.Setenv("META_COMPAT_ENABLED", "true")
	s, fakes := setup(t)
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	one, _ := s.store.Get("one")
	two, _ := s.store.Get("two")
	if _, e := s.store.db.Exec("UPDATE instances SET number=? WHERE id=?", "5511999991234", one.ID); e != nil {
		t.Fatal(e)
	}
	if _, e := s.store.db.Exec("UPDATE instances SET number=? WHERE id=?", "5511999995678", two.ID); e != nil {
		t.Fatal(e)
	}
	want(t, s, "GET", "/instance/connect/one", "one-token", "", 200)
	fakes["one"].mu.Lock()
	fakes["one"].state = "open"
	fakes["one"].mu.Unlock()
	want(t, s, "GET", "/compat/meta/one", "one-token", "", 200)
	want(t, s, "PUT", "/compat/meta/one", "one-token", `{"webhookUrl":"https://fixture.invalid/graph"}`, 200)
	send := func(token string, status int) {
		r := httptest.NewRequest("POST", "/graph/v20.0/5511999991234/messages", strings.NewReader(`{"messaging_product":"whatsapp","to":"5511999997777","type":"text","text":{"body":"fixture"}}`))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("want %d got %d %s", status, w.Code, w.Body.String())
		}
	}
	send("two-token", 401)
	send("one-token", 200)
	one, _ = s.store.Get("one")
	m := Message{Key: Object{"id": "fixture-in", "remoteJid": "5511999997777@s.whatsapp.net", "fromMe": false}, Timestamp: 1730000000, Message: json.RawMessage(`{"conversation":"incoming"}`), MessageType: "conversation"}
	s.graphEvent(one, Event{Name: "messages.upsert", Message: &m})
	var payload string
	if e := s.store.db.QueryRow("SELECT payload FROM outbox WHERE url=?", "https://fixture.invalid/graph").Scan(&payload); e != nil || !strings.Contains(payload, "whatsapp_business_account") || !strings.Contains(payload, "incoming") {
		t.Fatal(payload, e)
	}
}
