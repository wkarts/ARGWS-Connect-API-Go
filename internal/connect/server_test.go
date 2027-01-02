package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeEngine struct {
	mu    sync.Mutex
	state string
	sent  []Request
	ops   []string
	emit  func(Event)
}

func (f *fakeEngine) State() string              { f.mu.Lock(); defer f.mu.Unlock(); return f.state }
func (f *fakeEngine) Identity() (string, string) { return "", "" }
func (f *fakeEngine) Connect(ctx context.Context, n string) (QR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = "connecting"
	if n != "" {
		return QR{PairingCode: "FAKE-PAIR"}, nil
	}
	return QR{Code: "fixture", Base64: "data:image/png;base64,AA", Count: 1}, nil
}
func (f *fakeEngine) Restart(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = "open"
	return nil
}
func (f *fakeEngine) Logout(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = "close"
	return nil
}
func (f *fakeEngine) Close() error { return nil }
func (f *fakeEngine) Send(_ context.Context, op string, r Request) (Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, r)
	f.ops = append(f.ops, op)
	if op == "sendStatus" {
		raw, _ := json.Marshal(Object{"extendedTextMessage": Object{"text": r.Content}})
		return Message{Key: Object{"id": "fixture-status-id", "remoteJid": "status@broadcast", "fromMe": true}, Message: raw, Timestamp: 1730000000, MessageType: "extendedTextMessage"}, nil
	}
	return Message{Key: Object{"id": "fake-message-id", "remoteJid": "123456789@s.whatsapp.net", "fromMe": true}, Message: json.RawMessage(`{"conversation":"fixture"}`), Timestamp: 1, MessageType: "conversation"}, nil
}
func (f *fakeEngine) Call(_ context.Context, op string, b Object) (any, error) {
	return Object{"called": op}, nil
}
func (f *fakeEngine) Download(context.Context, Message) ([]byte, string, error) {
	return []byte("synthetic"), "application/octet-stream", nil
}

const adminKey = "fixture-global-key-only"

func setup(t *testing.T) (*Server, map[string]*fakeEngine) {
	t.Helper()
	fakes := map[string]*fakeEngine{}
	s, e := newContractTestServer(t, t.TempDir(), adminKey, "https://fixture.invalid", func(i Instance, emit func(Event)) (Engine, error) {
		f := &fakeEngine{state: "close", emit: emit}
		fakes[i.Name] = f
		return f, nil
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s, fakes
}
func request(t *testing.T, s *Server, method, path, key, body string) (int, []byte) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("apikey", key)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}
func want(t *testing.T, s *Server, method, path, key, body string, expect int) []byte {
	t.Helper()
	status, b := request(t, s, method, path, key, body)
	if status != expect {
		t.Fatalf("%s %s: got %d, want %d: %s", method, path, status, expect, b)
	}
	return b
}
func create(t *testing.T, s *Server, name, token string) {
	t.Helper()
	want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"`+name+`","token":"`+token+`","integration":"WHATSAPP-WHATSMEOW"}`, 201)
}
func TestAuthIsolationAndCreate(t *testing.T) {
	s, _ := setup(t)
	want(t, s, "GET", "/health", "", "", 200)
	want(t, s, "POST", "/instance/create", "bad", `{}`, 401)
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"one","token":"duplicate"}`, 409)
	b := want(t, s, "GET", "/instance/fetchInstances", "one-token", "", 200)
	if !bytes.Contains(b, []byte("one")) || bytes.Contains(b, []byte("two")) || !bytes.Contains(b, []byte("one-token")) {
		t.Fatal("scope leak")
	}
	want(t, s, "GET", "/instance/connectionState/two", "one-token", "", 401)
	want(t, s, "GET", "/instance/connectionState/missing", adminKey, "", 404)
	want(t, s, "GET", "/instance/connectionState/one", "one-token", "", 200)
}
func TestQRPairingAndMessageContract(t *testing.T) {
	s, f := setup(t)
	create(t, s, "one", "one-token")
	b := want(t, s, "GET", "/instance/connect/one", "one-token", "", 200)
	if !bytes.Contains(b, []byte("fixture")) {
		t.Fatal("QR absent")
	}
	b = want(t, s, "GET", "/instance/connect/one?number=123456789", "one-token", "", 200)
	if !bytes.Contains(b, []byte("FAKE-PAIR")) {
		t.Fatal("pair absent")
	}
	want(t, s, "POST", "/message/sendText/one", "one-token", `{"number":"123456789","text":"fixture"}`, 409)
	f["one"].mu.Lock()
	f["one"].state = "open"
	f["one"].mu.Unlock()
	b = want(t, s, "POST", "/message/sendText/one", "one-token", `{"number":"123456789","textMessage":{"text":"test"},"options":{"delay":1}}`, 201)
	if !bytes.Contains(b, []byte("fake-message-id")) || f["one"].sent[0].Text != "test" {
		t.Fatal("legacy payload normalization failed")
	}
	want(t, s, "POST", "/message/sendMedia/one", "one-token", `{"number":"123456789","mediatype":"document","media":"c3ludGhldGlj","fileName":"fixture.txt","mimetype":"text/plain"}`, 201)
	if string(f["one"].sent[1].Bytes) != "synthetic" {
		t.Fatal("base64 bytes not passed")
	}
	want(t, s, "POST", "/chat/findMessages/one", "one-token", `{"where":{"key":{"id":"fake-message-id"}}}`, 200)
	b = want(t, s, "POST", "/chat/findStatusMessage/one", "one-token", `{"where":{"id":"fake-message-id","remoteJid":"123456789@s.whatsapp.net"}}`, 200)
	if !bytes.Contains(b, []byte("SERVER_ACK")) {
		t.Fatal("missing status update")
	}
	want(t, s, "POST", "/chat/findChats/one", "one-token", `{"where":{}}`, 200)
	want(t, s, "GET", "/chat/findChatByRemoteJid/one?remoteJid=123456789%40s.whatsapp.net", "one-token", "", 200)
	b = want(t, s, "POST", "/chat/getBase64FromMediaMessage/one", "one-token", `{"message":{"key":{"id":"fake-message-id"}}}`, 201)
	if !bytes.Contains(b, []byte("c3ludGhldGlj")) {
		t.Fatal("download failed")
	}
	want(t, s, "DELETE", "/instance/logout/one", "one-token", "", 200)
	want(t, s, "DELETE", "/instance/delete/one", "one-token", "", 200)
	want(t, s, "GET", "/instance/connectionState/one", adminKey, "", 404)
}
func TestUnsupportedNeverSuccess(t *testing.T) {
	t.Setenv("CONNECT_NATIVE_VOIP_ENABLED", "false")
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	want(t, s, "POST", "/call/offer/one", "one-token", "", 501)
	want(t, s, "GET", "/call/capabilities/one", "wrong", "", 401)
	want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"old","integration":"WHATSAPP-BAILEYS"}`, 501)
	want(t, s, "POST", "/settings/set/one", "one-token", `{"voipMaxConcurrentCalls":1}`, 501)
	want(t, s, "POST", "/webhook/set/one", "one-token", `{"webhook":{"enabled":true,"url":"https://fixture.invalid","base64":true}}`, 201)
}
func TestWebhookPreservesAdditionalTargets(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	want(t, s, "POST", "/webhook/set/one", "one-token", `{"webhook":{"enabled":true,"url":"https://fixture.invalid","additionalTargets":[{"name":"second","enabled":true,"url":"https://second.invalid"}]}}`, 201)
	want(t, s, "POST", "/webhook/set/one", "one-token", `{"webhook":{"enabled":false,"url":""}}`, 201)
	b := want(t, s, "GET", "/webhook/find/one", "one-token", "", 200)
	if !bytes.Contains(b, []byte("second.invalid")) {
		t.Fatal("legacy update erased additional target")
	}
}
func TestWebhookDeliveryAndSSRF(t *testing.T) {
	received := make(chan string, 1)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		received <- string(b)
		w.WriteHeader(204)
	}))
	defer remote.Close()
	if _, _, e := NewNetwork(nil).Fetch(context.Background(), remote.URL); e == nil {
		t.Fatal("SSRF protection failed")
	}
	f := map[string]*fakeEngine{}
	s, err := newContractTestServer(t, t.TempDir(), adminKey, "", func(i Instance, emit func(Event)) (Engine, error) {
		x := &fakeEngine{state: "close", emit: emit}
		f[i.Name] = x
		return x, nil
	}, NewNetwork([]string{"127.0.0.1"}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	create(t, s, "one", "one-token")
	want(t, s, "POST", "/webhook/set/one", "one-token", `{"webhook":{"enabled":true,"url":"`+remote.URL+`","events":["MESSAGES_UPSERT"]}}`, 201)
	f["one"].emit(Event{Name: "messages.upsert", Data: Object{"fixture": "synthetic"}})
	select {
	case b := <-received:
		if strings.Contains(b, "one-token") || !strings.Contains(b, "synthetic") {
			t.Fatal("wrong webhook body")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("webhook timeout")
	}
}
func TestStorePersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	factory := func(i Instance, emit func(Event)) (Engine, error) {
		return &fakeEngine{state: "close", emit: emit}, nil
	}
	s, e := newContractTestServer(t, dir, adminKey, "", factory, nil)
	if e != nil {
		t.Fatal(e)
	}
	create(t, s, "one", "one-token")
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = newContractTestServer(t, dir, adminKey, "", factory, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	want(t, s, "GET", "/instance/connectionState/one", "one-token", "", 200)
}
func TestRealWhatsMeowStoreOffline(t *testing.T) {
	s, e := newContractTestServer(t, t.TempDir(), adminKey, "", nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	create(t, s, "one", "one-token")
	b := want(t, s, "GET", "/instance/connectionState/one", "one-token", "", 200)
	if !bytes.Contains(b, []byte("close")) {
		t.Fatal("unexpected connection")
	}
	want(t, s, "POST", "/message/sendText/one", "one-token", `{"number":"123456789","text":"offline fixture"}`, 409)
}
func TestRouteInventory(t *testing.T) {
	n := len(upstreamRoutes())
	if n != 258 {
		t.Fatal(n)
	}
	for k := range supportedRoutes {
		if k == "GET /" {
			continue
		}
		found := false
		for _, r := range upstreamRoutes() {
			if r == k {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("route outside reference contract: %s", k)
		}
	}
}

func TestLegacyProviderAliasAndEncryptedToken(t *testing.T) {
	t.Setenv("ALLOW_LEGACY_BAILEYS_ALIAS", "true")
	s, _ := setup(t)
	b := want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"legacy","token":"fixture-legacy-secret","integration":"WHATSAPP-BAILEYS","reject_call":false,"groupsIgnore":true}`, 201)
	if !bytes.Contains(b, []byte("WHATSAPP-WHATSMEOW")) {
		t.Fatal("provider identity inaccurate")
	}
	var cipher string
	if e := s.store.db.QueryRow("SELECT token_cipher FROM instances WHERE name='legacy'").Scan(&cipher); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(cipher, "fixture-legacy-secret") {
		t.Fatal("unencrypted token")
	}
	want(t, s, "POST", "/settings/set/legacy", "fixture-legacy-secret", `{"groups_ignore":false,"reject_call":false,"msg_call":"not enabled"}`, 201)
}
func TestLegacyWrapperPrecedence(t *testing.T) {
	v := normalizePayload(Object{"text": "root", "textMessage": `{"text":"legacy"}`, "options": `{"delay":5,"mentions":{"mentioned":["123456789"]}}`, "filename": "x.txt", "mediaType": "document"})
	if v["text"] != "root" || v["fileName"] != "x.txt" || v["mediatype"] != "document" || v["delay"] != float64(5) {
		t.Fatalf("normalization failed: %#v", v)
	}
}

func TestEveryUnsupportedReferenceRouteExplicit501(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "fixture", "fixture-token")
	for _, route := range upstreamRoutes() {
		if supportedRoutes[route] {
			continue
		}
		method, path, _ := strings.Cut(route, " ")
		for strings.Contains(path, "{") {
			a := strings.Index(path, "{")
			b := strings.Index(path[a:], "}") + a
			if b < a {
				t.Fatal("bad template")
			}
			path = path[:a] + "fixture" + path[b+1:]
		}
		want(t, s, method, path, adminKey, "", 501)
	}
}
