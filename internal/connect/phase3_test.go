package connect

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestManagerEmbeddingContract(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "one", "token-one")
	want(t, s, "GET", "/manager-api/v1/embedding", "token-one", "", 403)
	b := want(t, s, "GET", "/manager-api/v1/embedding", adminKey, "", 200)
	if !bytes.Contains(b, []byte(`"version":1`)) {
		t.Fatal(string(b))
	}
	want(t, s, "PUT", "/manager-api/v1/embedding", adminKey, `{"version":1,"enabled":true,"allowedOrigins":["https://*.example.com"]}`, 400)
	b = want(t, s, "PUT", "/manager-api/v1/embedding", adminKey, `{"version":1,"enabled":true,"allowedOrigins":["https://example.com/"]}`, 200)
	if !bytes.Contains(b, []byte("https://example.com")) || !bytes.Contains(b, []byte(`"version":2`)) {
		t.Fatal(string(b))
	}
	want(t, s, "PUT", "/manager-api/v1/embedding", adminKey, `{"version":1,"enabled":false,"allowedOrigins":[]}`, 409)
}
func TestOperationsExternalFacade(t *testing.T) {
	s, _ := setup(t)
	t.Setenv("OPERATIONS_AGENT_URL", "")
	t.Setenv("OPERATIONS_AGENT_TOKEN", "")
	want(t, s, "GET", "/operations/snapshot", adminKey, "", 200)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-operations" || r.URL.Path != "/snapshot" {
			t.Error("wrong external request")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"fixture":true}`))
	}))
	defer target.Close()
	s.network = NewNetwork([]string{"127.0.0.1"})
	t.Setenv("OPERATIONS_AGENT_URL", target.URL)
	t.Setenv("OPERATIONS_AGENT_TOKEN", "fixture-operations")
	b := want(t, s, "GET", "/operations/snapshot", adminKey, "", 200)
	if !bytes.Contains(b, []byte("fixture")) {
		t.Fatal(string(b))
	}
	want(t, s, "GET", "/operations/snapshot?unknown=x", adminKey, "", 400)
}
func TestSpeechCloudJobsHTTP(t *testing.T) {
	if _, e := exec.LookPath("ffmpeg"); e != nil {
		t.Skip("ffmpeg required")
	}
	t.Setenv("SPEECH_ENABLED", "true")
	t.Setenv("SPEECH_PROVIDER", "openai")
	t.Setenv("SPEECH_OPENAI_API_KEY", "fixture-not-real-provider-key")
	t.Setenv("SPEECH_MODEL", "whisper-1")
	t.Setenv("DICTATION_ENABLED", "true")
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	// Only the injected recognizer receives the fixture, never a paid service.
	s.speech.mu.Lock()
	s.speech.recognize = func(ctx context.Context, b []byte, p, m, l string) (string, error) {
		if !bytes.HasPrefix(b, []byte("RIFF")) || p != "openai" || m != "whisper-1" {
			t.Error("bad normalization")
		}
		return "fixture transcription", nil
	}
	s.speech.mu.Unlock()
	makeUpload := func() (*httptest.ResponseRecorder, string) {
		var data bytes.Buffer
		mp := multipart.NewWriter(&data)
		f, _ := mp.CreateFormFile("audio", "test.wav")
		_, _ = f.Write(makeWAV(make([]byte, 32000)))
		_ = mp.WriteField("language", "pt-BR")
		_ = mp.Close()
		r := httptest.NewRequest("POST", "/v1/speech/instances/one/transcriptions/upload", &data)
		r.Header.Set("Content-Type", mp.FormDataContentType())
		r.Header.Set("apikey", "one-token")
		r.Header.Set("Idempotency-Key", "fixture-audio")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var j SpeechJob
		_ = json.Unmarshal(w.Body.Bytes(), &j)
		return w, j.ID
	}
	w, id := makeUpload()
	if w.Code != 202 || id == "" {
		t.Fatal(w.Code, w.Body.String())
	}
	w, id2 := makeUpload()
	if w.Code != 202 || id2 != id {
		t.Fatal(w.Code, id2)
	}
	want(t, s, "GET", "/v1/speech/instances/two/transcriptions/"+id, "two-token", "", 404)
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		b := want(t, s, "GET", "/v1/speech/instances/one/transcriptions/"+id, "one-token", "", 200)
		if strings.Contains(string(b), `"status":"completed"`) {
			if !bytes.Contains(b, []byte("fixture transcription")) {
				t.Fatal(string(b))
			}
			want(t, s, "GET", "/v1/speech/ready", adminKey, "", 200)
			want(t, s, "DELETE", "/v1/speech/instances/one/transcriptions/"+id, "one-token", "", 200)
			return
		}
		if strings.Contains(string(b), `"status":"failed"`) {
			t.Fatal(string(b))
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("job didn't complete")
}
func TestManagerDiagnosticsCleanupContract(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	want(t, s, "POST", "/diagnostics/client-events", "one-token", `{"kind":"window_error","page":"instances"}`, 403)
	want(t, s, "POST", "/diagnostics/client-events", adminKey, `{"kind":"window_error","page":"instances","traceId":"synthetic","payload":"forbidden"}`, 400)
	want(t, s, "POST", "/diagnostics/client-events", adminKey, `{"kind":"window_error","page":"instances","traceId":"synthetic"}`, 202)
	b := want(t, s, "GET", "/diagnostics/events?category=frontend", adminKey, "", 200)
	if !bytes.Contains(b, []byte("frontend.error")) {
		t.Fatal(string(b))
	}
	b = want(t, s, "GET", "/diagnostics/export?format=jsonl", adminKey, "", 200)
	if !bytes.Contains(b, []byte("manifest")) || !bytes.Contains(b, []byte("frontend.error")) {
		t.Fatal(string(b))
	}
	b = want(t, s, "POST", "/diagnostics/cleanup/preview", adminKey, `{"mode":"all","olderThanDays":0}`, 200)
	var p Object
	_ = json.Unmarshal(b, &p)
	id := str(p, "planId")
	want(t, s, "POST", "/diagnostics/cleanup/execute", adminKey, `{"planId":"`+id+`","confirmation":"LIMPAR LOGS"}`, 200)
	want(t, s, "POST", "/diagnostics/cleanup/execute", adminKey, `{"planId":"`+id+`","confirmation":"LIMPAR LOGS"}`, 409)
}
func TestManagerStorageStatusOnly(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	i, _ := s.store.Get("one")
	for _, jid := range []string{"status@broadcast", "123456789@s.whatsapp.net"} {
		e := s.store.SaveMessage(i.ID, Message{Key: Object{"id": jid, "remoteJid": jid}, Timestamp: time.Now().Add(-48 * time.Hour).Unix(), Message: json.RawMessage(`{"conversation":"fixture"}`)})
		if e != nil {
			t.Fatal(e)
		}
	}
	want(t, s, "POST", "/manager-api/v1/storage/cleanup/preview", adminKey, `{"resource":"all","olderThanDays":1}`, 409)
	b := want(t, s, "POST", "/manager-api/v1/storage/cleanup/preview", adminKey, `{"scope":"instance","instanceId":"`+i.ID+`","resource":"status-broadcast","olderThanDays":1}`, 200)
	var p Object
	_ = json.Unmarshal(b, &p)
	if intv(p, "count") != 1 {
		t.Fatal(string(b))
	}
	id := str(p, "planId")
	want(t, s, "POST", "/manager-api/v1/storage/cleanup", adminKey, `{"planId":"`+id+`","confirm":true}`, 200)
	if s.store.Count(i.ID) != 1 {
		t.Fatal("Non-status data removed")
	}
	b = want(t, s, "GET", "/manager-api/v1/storage/executions", adminKey, "", 200)
	if !bytes.Contains(b, []byte("status-broadcast")) {
		t.Fatal(string(b))
	}
}
func TestProxyConfigurationEncryptedAndAllowlisted(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	t.Setenv("ALLOWED_PROXY_HOSTS", "proxy.example.invalid")
	body := `{"enabled":true,"host":"proxy.example.invalid","port":"8080","protocol":"https","username":"fixture","password":"fixture-sensitive"}`
	want(t, s, "POST", "/proxy/set/one", "one-token", body, 403)
	want(t, s, "POST", "/proxy/set/one", adminKey, strings.ReplaceAll(body, "proxy.example.invalid", "bad.example.invalid"), 400)
	b := want(t, s, "POST", "/proxy/set/one", adminKey, body, 201)
	if bytes.Contains(b, []byte("fixture-sensitive")) {
		t.Fatal("secret response")
	}
	i, _ := s.store.Get("one")
	var raw string
	_ = s.store.db.QueryRow("SELECT body FROM manager_settings WHERE key=?", "proxy:"+i.ID).Scan(&raw)
	if strings.Contains(raw, "fixture-sensitive") {
		t.Fatal("plaintext proxy password")
	}
	_, address, e := s.store.proxyConfig(i.ID)
	if e != nil || !strings.Contains(address, "fixture-sensitive") {
		t.Fatal("proxy address not restored")
	}
}
func TestWebhookPhoneFilterHTTP(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	want(t, s, "POST", "/webhook/set/one", "one-token", `{"webhook":{"enabled":true,"url":"https://example.invalid","phoneNumbers":["+55 11 99999-0000"],"additionalTargets":[{"name":"a","enabled":false,"url":"https://other.invalid","phoneNumbers":["5511999990000"]}]}}`, 201)
	b := want(t, s, "POST", "/webhook/set/one", "one-token", `{"webhook":{"enabled":true,"url":"https://example.invalid"}}`, 201)
	if !bytes.Contains(b, []byte("5511999990000")) {
		t.Fatal(string(b))
	}
	want(t, s, "POST", "/webhook/set/one", "one-token", `{"webhook":{"enabled":true,"url":"https://example.invalid","additionalTargets":[{"name":"b","enabled":false,"url":"https://other.invalid"}]}}`, 400)
}
func TestManagerBundleHTTP(t *testing.T) {
	s, _ := setup(t)
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><title>Fixture</title>"), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("MANAGER_DIR", dir)
	want(t, s, "GET", "/manager/instancias", "", "", 200)
	r := httptest.NewRequest("GET", "/manager/assets/runtime-config.js", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors") || !strings.Contains(w.Body.String(), "\"voice\":true") {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestCloudProviderWireContractWithoutNetwork(t *testing.T) {
	t.Setenv("SPEECH_OPENAI_API_KEY", "fixture-only")
	wav := makeWAV(make([]byte, 3200))
	var calls []string
	request := func(ctx context.Context, endpoint, content, token string, body io.Reader) (Object, error) {
		calls = append(calls, endpoint)
		raw, _ := io.ReadAll(body)
		if strings.Contains(endpoint, "api.openai.com") {
			if token != "fixture-only" || !bytes.Contains(raw, []byte("audio.wav")) || !bytes.Contains(raw, wav) || !bytes.Contains(raw, []byte("whisper-1")) {
				t.Error("wrong OpenAI multipart")
			}
			return Object{"text": "openai fixture"}, nil
		}
		if strings.Contains(endpoint, "oauth2.googleapis.com") {
			if token != "" || !bytes.Contains(raw, []byte("assertion=")) {
				t.Error("invalid OAuth request")
			}
			return Object{"access_token": "fixture-google-token"}, nil
		}
		if strings.Contains(endpoint, "speech.googleapis.com") {
			if token != "fixture-google-token" || !bytes.Contains(raw, []byte("LINEAR16")) || !bytes.Contains(raw, []byte("pt-BR")) {
				t.Error("wrong Google request")
			}
			return Object{"results": []any{Object{"alternatives": []any{Object{"transcript": "google fixture"}}}}}, nil
		}
		t.Fatal("unexpected provider URL")
		return nil, nil
	}
	v, e := cloudRecognizeWith(context.Background(), wav, "openai", "whisper-1", "pt-BR", request)
	if e != nil || v != "openai fixture" {
		t.Fatal(v, e)
	}
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	credentials, _ := json.Marshal(Object{"type": "service_account", "client_email": "fixture@example.invalid", "private_key": string(pemBytes)})
	t.Setenv("SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON", string(credentials))
	v, e = cloudRecognizeWith(context.Background(), wav, "google", "latest_long", "pt", request)
	if e != nil || v != "google fixture" || len(calls) != 3 {
		t.Fatal(v, e, calls)
	}
}
