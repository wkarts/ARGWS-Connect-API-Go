package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFindHubExternalScopedContract(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "whatsapp", "whatsapp-token")
	var handled []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("apikey") != "synthetic-upstream-token" || r.Header.Get("Authorization") != "" {
			t.Error("upstream scope not enforced")
		}
		handled = append(handled, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/instance/fetchInstances":
			write(w, 200, []Object{{"name": "remote-fixture", "integration": findHubProvider, "connectionStatus": "open"}})
		case "/instance/connectionState/remote-fixture":
			write(w, 200, Object{"instance": Object{"instanceName": "remote-fixture", "state": "open"}})
		case "/findhub/devices/remote-fixture":
			write(w, 200, []Object{{"id": "synthetic-device"}})
		case "/findhub/tracking/stream/remote-fixture":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: snapshot\ndata: {}\n\n"))
			w.(http.Flusher).Flush()
		case "/findhub/protocol/capture/request/eid-info/remote-fixture":
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write([]byte{1, 2, 3})
		case "/findhub/auth/status/remote-fixture":
			write(w, 200, Object{"connected": true, "adapter": "untrusted-label"})
		default:
			write(w, 404, Object{"error": "not found"})
		}
	}))
	defer upstream.Close()
	s.network = NewNetwork([]string{"127.0.0.1"})
	t.Setenv("FINDHUB_UPSTREAM_URL", upstream.URL)
	t.Setenv("FINDHUB_UPSTREAM_INSTANCES_JSON", `{"local-fixture":{"remoteName":"remote-fixture","token":"synthetic-upstream-token"}}`)
	b := want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"local-fixture","token":"local-fixture-token","integration":"GOOGLE-FIND-HUB"}`, 201)
	if bytes.Contains(b, []byte("synthetic-upstream-token")) {
		t.Fatal("upstream credential leaked")
	}
	want(t, s, "GET", "/instance/connectionState/local-fixture", "local-fixture-token", "", 200)
	b = want(t, s, "GET", "/findhub/auth/status/local-fixture", "local-fixture-token", "", 200)
	var authStatus Object
	if json.Unmarshal(b, &authStatus) != nil || str(authStatus, "adapter") != "external-findhub" || authStatus["connected"] != true {
		t.Fatal("external adapter status marker missing or upstream fields lost")
	}
	want(t, s, "GET", "/findhub/devices/local-fixture", "whatsapp-token", "", 401)
	want(t, s, "GET", "/findhub/devices/whatsapp", "whatsapp-token", "", 409)
	b = want(t, s, "GET", "/findhub/devices/local-fixture", "local-fixture-token", "", 200)
	if !bytes.Contains(b, []byte("synthetic-device")) {
		t.Fatal(string(b))
	}
	b = want(t, s, "GET", "/findhub/tracking/stream/local-fixture", "local-fixture-token", "", 200)
	if !bytes.Contains(b, []byte("event: snapshot")) {
		t.Fatal(string(b))
	}
	b = want(t, s, "POST", "/findhub/protocol/capture/request/eid-info/local-fixture", "local-fixture-token", "", 200)
	if !bytes.Equal(b, []byte{1, 2, 3}) {
		t.Fatal("binary corrupted")
	}
	i, _ := s.store.Get("local-fixture")
	var cipher string
	_ = s.store.db.QueryRow("SELECT token_cipher FROM findhub_bindings WHERE instance_id=?", i.ID).Scan(&cipher)
	if strings.Contains(cipher, "synthetic-upstream-token") {
		t.Fatal("credential plaintext")
	}
	// Removal of local binding must not delete the pre-existing external account.
	want(t, s, "DELETE", "/instance/delete/local-fixture", "local-fixture-token", "", 200)
	for _, x := range handled {
		if strings.HasPrefix(x, "DELETE") {
			t.Fatal("external account deleted")
		}
	}
	if _, e := s.store.findHubBinding(i.ID); e == nil {
		t.Fatal("binding retained")
	}
	_ = json.Valid(b)
}

func TestChatbotAutomaticTextDeliveryAndDedupe(t *testing.T) {
	t.Setenv("CHATBOT_ENABLED", "true")
	t.Setenv("CHATBOT_ALLOWED_HOSTS", "127.0.0.1")
	t.Setenv("CHATBOT_ALLOW_HTTP", "true")
	s, engines := setup(t)
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var v Object
		_ = json.NewDecoder(r.Body).Decode(&v)
		if str(v, "chatInput") != "hello" || v["apiKey"] != nil || r.Header.Get("Authorization") == "" {
			t.Error("invalid n8n contract/credential scope")
		}
		write(w, 200, Object{"output": "fixture reply"})
	}))
	defer upstream.Close()
	s.network = NewNetwork([]string{"127.0.0.1"})
	engines["one"].mu.Lock()
	engines["one"].state = "open"
	engines["one"].mu.Unlock()
	body := `{"enabled":true,"description":"fixture","webhookUrl":"` + upstream.URL + `","basicAuthUser":"fixture","basicAuthPass":"fixture-secret","triggerType":"keyword","triggerOperator":"equals","triggerValue":"hello"}`
	raw := want(t, s, "POST", "/n8n/create/one", "one-token", body, 201)
	var cfg Object
	_ = json.Unmarshal(raw, &cfg)
	id := str(cfg, "id")
	if bytes.Contains(raw, []byte("fixture-secret")) {
		t.Fatal("secret returned")
	}
	want(t, s, "GET", "/n8n/fetch/"+id+"/two", "two-token", "", 404)
	i, _ := s.store.Get("one")
	m := Message{Key: Object{"id": "synthetic-inbound", "remoteJid": "5511999990000@s.whatsapp.net", "fromMe": false}, Timestamp: time.Now().Unix(), Message: json.RawMessage(`{"conversation":"hello"}`), MessageType: "conversation"}
	s.event(i, Event{Name: "messages.upsert", Data: m, Message: &m})
	s.event(i, Event{Name: "messages.upsert", Data: m, Message: &m})
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		var status string
		_ = s.store.db.QueryRow("SELECT status FROM bot_jobs WHERE instance_id=? AND message_id=?", i.ID, "synthetic-inbound").Scan(&status)
		if status == "completed" {
			break
		}
		if status == "failed" {
			t.Fatal("bot worker failed")
		}
		time.Sleep(100 * time.Millisecond)
	}
	engines["one"].mu.Lock()
	n := len(engines["one"].sent)
	var text string
	if n > 0 {
		text = engines["one"].sent[0].Text
	}
	engines["one"].mu.Unlock()
	if calls.Load() != 1 || n != 1 || text != "fixture reply" {
		t.Fatal(calls.Load(), n, text)
	}
	want(t, s, "POST", "/n8n/changeStatus/one", "one-token", `{"remoteJid":"5511999990000@s.whatsapp.net","status":"paused"}`, 200)
	m.Key["id"] = "next-inbound"
	s.event(i, Event{Name: "messages.upsert", Data: m, Message: &m})
	time.Sleep(time.Second)
	if calls.Load() != 1 {
		t.Fatal("paused session sent")
	}
	var cipher string
	_ = s.store.db.QueryRow("SELECT cipher FROM bot_configs WHERE id=?", id).Scan(&cipher)
	if strings.Contains(cipher, "fixture-secret") {
		t.Fatal("plaintext bot secret")
	}
}
func TestBotProviderWireFixtures(t *testing.T) {
	i := Instance{ID: "fixture", Name: "fixture"}
	m := Message{Key: Object{"id": "msg", "remoteJid": "5511999990000@s.whatsapp.net"}}
	tests := []struct {
		name   string
		cfg    Object
		result string
		path   string
		reply  string
	}{
		{"flowise", Object{"apiUrl": "https://fixture.invalid/prediction", "apiKey": "fixture"}, `{"text":"ok"}`, "/prediction", "ok"},
		{"dify", Object{"apiUrl": "https://fixture.invalid/v1", "apiKey": "fixture", "botType": "chatBot"}, `{"answer":"ok","conversation_id":"dify-session"}`, "/chat-messages", "ok"},
		{"connectAI", Object{"agentUrl": "https://fixture.invalid/rpc", "apiKey": "fixture"}, `{"result":{"artifacts":[{"parts":[{"type":"text","text":"ok"}]}]}}`, "/rpc", "ok"},
		{"connectBot", Object{"apiUrl": "https://fixture.invalid/bot", "apiKey": "fixture"}, `{"message":"ok"}`, "/bot", "ok"},
		{"typebot", Object{"url": "https://fixture.invalid", "typebot": "bot"}, `{"sessionId":"typebot-session","messages":[{"type":"text","content":{"richText":[{"children":[{"text":"ok"}]}]}}]}`, "/startChat", "ok"},
		{"openai", Object{"model": "fixture-model", "apiKey": "fixture"}, `{"choices":[{"message":{"content":"ok"}}]}`, "/chat/completions", "ok"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			request := func(ctx context.Context, method, url string, h map[string]string, payload Object) ([]byte, error) {
				if method != "POST" || !strings.HasSuffix(url, tc.path) {
					t.Fatal(url)
				}
				raw, _ := json.Marshal(payload)
				if !bytes.Contains(raw, []byte("hello")) && tc.name != "typebot" {
					t.Fatal("message lost")
				}
				return []byte(tc.result), nil
			}
			r, e := executeBot(context.Background(), request, tc.name, tc.cfg, str(m.Key, "remoteJid"), nil, i, m, "hello", false)
			if e != nil || r.Text != tc.reply {
				t.Fatal(r, e)
			}
		})
	}
}

func TestConnectHubScopedTextBridge(t *testing.T) {
	t.Setenv("CONNECT_HUB_ENABLED", "true")
	t.Setenv("CHATWOOT_ENABLED", "false")
	t.Setenv("CHATBOT_ALLOWED_HOSTS", "127.0.0.1")
	t.Setenv("CHATBOT_ALLOW_HTTP", "true")
	s, engines := setup(t)
	create(t, s, "one", "one-token")
	engines["one"].mu.Lock()
	engines["one"].state = "open"
	engines["one"].mu.Unlock()
	var delivered atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("api_access_token") != "fixture-hub-token" {
			t.Error("missing scoped external token")
		}
		switch r.URL.Path {
		case "/api/v1/accounts/1/inboxes":
			write(w, 200, Object{"payload": []Object{{"id": 2, "name": "inbox", "channel_type": "Channel::Api"}}})
		case "/api/v1/accounts/1/contacts/search":
			write(w, 200, Object{"payload": []Object{{"id": 3, "identifier": "5511999990000@s.whatsapp.net", "phone_number": "+5511999990000"}}})
		case "/api/v1/accounts/1/contacts/3/conversations":
			write(w, 200, Object{"payload": []Object{{"id": 4, "inbox_id": 2, "status": "open"}}})
		case "/api/v1/accounts/1/conversations/4/messages":
			var v Object
			_ = json.NewDecoder(r.Body).Decode(&v)
			if str(v, "content") != "fixture inbound" || str(v, "source_id") != "WAID:fixture-cw" {
				t.Error("wrong incoming body")
			}
			delivered.Add(1)
			write(w, 200, Object{"id": 5})
		default:
			write(w, 404, Object{})
		}
	}))
	defer up.Close()
	s.network = NewNetwork([]string{"127.0.0.1"})
	body := `{"enabled":true,"url":"` + up.URL + `","accountId":"1","token":"fixture-hub-token","nameInbox":"inbox","webhookSecret":"synthetic-webhook-secret"}`
	raw := want(t, s, "POST", "/connecthub/set/one", "one-token", body, 201)
	if bytes.Contains(raw, []byte("fixture-hub-token")) || bytes.Contains(raw, []byte("synthetic-webhook-secret")) {
		t.Fatal("credential leaked")
	}
	if !bytes.Contains(raw, []byte("/connecthub/webhook/one")) {
		t.Fatal("canonical callback missing")
	}
	legacy := want(t, s, "GET", "/chatwoot/find/one", "one-token", "", 200)
	if !bytes.Contains(legacy, []byte("/chatwoot/webhook/one")) {
		t.Fatal("legacy callback broken")
	}
	want(t, s, "GET", "/connecthub/find/one", "wrong-token", "", 401)
	i, _ := s.store.Get("one")
	m := Message{Key: Object{"id": "fixture-cw", "remoteJid": "5511999990000@s.whatsapp.net", "fromMe": false}, Timestamp: time.Now().Unix(), Message: json.RawMessage(`{"conversation":"fixture inbound"}`), MessageType: "conversation"}
	s.event(i, Event{Name: "messages.upsert", Data: m, Message: &m})
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && delivered.Load() == 0 {
		time.Sleep(100 * time.Millisecond)
	}
	if delivered.Load() != 1 {
		t.Fatal("bridge failed")
	}
	payload := `{"event":"message_created","message_type":"outgoing","private":false,"id":6,"content":"fixture outbound","conversation":{"id":4},"account":{"id":1},"inbox":{"id":2}}`
	want(t, s, "POST", "/connecthub/webhook/one", "", payload, 401)
	send := func(path string, expected int) {
		r := httptest.NewRequest("POST", path, strings.NewReader(payload))
		r.Header.Set("X-Connect-Webhook-Secret", "synthetic-webhook-secret")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	send("/connecthub/webhook/one", 200)
	send("/chatwoot/webhook/one", 200)
	engines["one"].mu.Lock()
	defer engines["one"].mu.Unlock()
	if len(engines["one"].sent) != 1 || engines["one"].sent[0].Text != "fixture outbound" {
		t.Fatal("duplicate or incorrect WhatsApp delivery")
	}
}

func TestExternalS3StorageAndSignedURL(t *testing.T) {
	t.Setenv("S3_ENABLED", "true")
	t.Setenv("S3_BUCKET", "fixture-bucket")
	t.Setenv("S3_REGION", "us-east-1")
	t.Setenv("S3_ACCESS_KEY", "fixture-key")
	t.Setenv("S3_SECRET_KEY", "fixture-secret")
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	var puts atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") {
			t.Error("unsigned S3 call")
		}
		if !strings.HasPrefix(r.URL.Path, "/fixture-bucket/connect-go/") {
			t.Error("unexpected object path")
		}
		if r.Method == "PUT" {
			puts.Add(1)
			w.Header().Set("ETag", `"fixture"`)
			w.WriteHeader(200)
			return
		}
		if r.Method == "HEAD" {
			w.WriteHeader(200)
			return
		}
		t.Error(r.Method)
		w.WriteHeader(400)
	}))
	defer endpoint.Close()
	t.Setenv("S3_ENDPOINT", endpoint.URL)
	s.network = NewNetwork([]string{"127.0.0.1"})
	i, _ := s.store.Get("one")
	m := Message{Key: Object{"id": "fixture-media", "remoteJid": "5511999990000@s.whatsapp.net", "fromMe": false}, Timestamp: time.Now().Unix(), Message: json.RawMessage(`{"imageMessage":{"caption":"fixture"}}`), MessageType: "imageMessage"}
	s.event(i, Event{Name: "messages.upsert", Data: m, Message: &m})
	deadline := time.Now().Add(8 * time.Second)
	var id string
	for time.Now().Before(deadline) {
		if s.store.db.QueryRow("SELECT id FROM media_objects WHERE instance_id=?", i.ID).Scan(&id) == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if id == "" || puts.Load() != 1 {
		t.Fatal("S3 upload unavailable", puts.Load())
	}
	want(t, s, "POST", "/s3/getMedia/two", "two-token", `{"id":"`+id+`"}`, 404)
	raw := want(t, s, "POST", "/s3/getMedia/one", "one-token", `{"id":"`+id+`"}`, 201)
	if !bytes.Contains(raw, []byte("fixture-media")) {
		t.Fatal(string(raw))
	}
	raw = want(t, s, "POST", "/s3/getMediaUrl/one", "one-token", `{"id":"`+id+`","expiry":60}`, 200)
	if !bytes.Contains(raw, []byte("X-Amz-Signature")) || bytes.Contains(raw, []byte("fixture-secret")) {
		t.Fatal("missing signature or secret leak")
	}
}

func TestPusherSigningAndExternalSQSFixture(t *testing.T) {
	cfg := Object{"appId": "123", "key": "fixture-key", "secret": "fixture-secret", "cluster": "mt1", "channel": "private-fixture"}
	endpoint, body, e := pusherRequest(time.Unix(1000, 0), cfg, "messages.upsert", `{"data":"fixture"}`)
	if e != nil || !strings.Contains(endpoint, "auth_signature=") || strings.Contains(endpoint, "fixture-secret") || !bytes.Contains(body, []byte("private-fixture")) {
		t.Fatal("Pusher signing invalid")
	}
	t.Setenv("SQS_REGION", "us-east-1")
	t.Setenv("SQS_ACCOUNT_ID", "123456789012")
	t.Setenv("SQS_ACCESS_KEY_ID", "fixture-key")
	t.Setenv("SQS_SECRET_ACCESS_KEY", "fixture-secret")
	s, _ := setup(t)
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !strings.Contains(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") || r.Header.Get("X-Amz-Target") != "AmazonSQS.SendMessage" {
			t.Error("SQS unsigned or wrong operation")
		}
		raw, _ := io.ReadAll(r.Body)
		if !bytes.Contains(raw, []byte("fixture_messages_upsert.fifo")) || !bytes.Contains(raw, []byte("fixture-id")) {
			t.Error("SQS route or dedupe missing")
		}
		w.Header().Set("Content-Type", "application/x-amz-json-1.0")
		_, _ = w.Write([]byte(`{"MessageId":"fixture"}`))
	}))
	defer upstream.Close()
	t.Setenv("SQS_ENDPOINT", upstream.URL)
	s.network = NewNetwork([]string{"127.0.0.1"})
	e = s.externalEvents.sqsPublish(context.Background(), "fixture", "messages.upsert", `{"event":"messages.upsert","data":{}}`, "fixture-id")
	if e != nil || calls.Load() != 1 {
		t.Fatal(e, calls.Load())
	}
}
