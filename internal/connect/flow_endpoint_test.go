package connect

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func makeFlowEnvelope(t *testing.T, pub *rsa.PublicKey, v Object) ([]byte, func(string) Object) {
	t.Helper()
	k := make([]byte, 16)
	iv := make([]byte, 16)
	if _, e := rand.Read(k); e != nil {
		t.Fatal(e)
	}
	if _, e := rand.Read(iv); e != nil {
		t.Fatal(e)
	}
	block, e := aes.NewCipher(k)
	if e != nil {
		t.Fatal(e)
	}
	gcm, e := cipher.NewGCMWithNonceSize(block, 16)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	encrypted, e := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, k, nil)
	if e != nil {
		t.Fatal(e)
	}
	req := encryptedFlowRequest{EncryptedAESKey: base64.StdEncoding.EncodeToString(encrypted), InitialVector: base64.StdEncoding.EncodeToString(iv), EncryptedFlowData: base64.StdEncoding.EncodeToString(gcm.Seal(nil, iv, raw, nil))}
	out, e := json.Marshal(req)
	if e != nil {
		t.Fatal(e)
	}
	return out, func(response string) Object {
		b, e := base64.StdEncoding.DecodeString(response)
		if e != nil {
			t.Fatal(e)
		}
		flip := bytes.Clone(iv)
		for i := range flip {
			flip[i] = ^flip[i]
		}
		plain, e := gcm.Open(nil, flip, b, nil)
		if e != nil {
			t.Fatal(e)
		}
		var v Object
		if e = json.Unmarshal(plain, &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
}
func makeFlowJWT(t *testing.T, token, secret string, exp int64) string {
	t.Helper()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	p, e := json.Marshal(Object{"flow_token": token, "exp": exp})
	if e != nil {
		t.Fatal(e)
	}
	payload := base64.RawURLEncoding.EncodeToString(p)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(header + "." + payload))
	return header + "." + payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestFlowCryptAndJWT(t *testing.T) {
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	raw, decode := makeFlowEnvelope(t, &key.PublicKey, Object{"action": "ping", "version": "4.0"})
	v, c, e := openFlowEnvelope(raw, key)
	if e != nil || str(v, "action") != "ping" {
		t.Fatal(e)
	}
	resp, e := c.sealResponse(Object{"data": Object{"status": "active"}})
	if e != nil {
		t.Fatal(e)
	}
	if str(asObject(decode(resp)["data"]), "status") != "active" {
		t.Fatal("wrong encrypted response")
	}
	var tamper encryptedFlowRequest
	_ = json.Unmarshal(raw, &tamper)
	b, _ := base64.StdEncoding.DecodeString(tamper.EncryptedFlowData)
	b[len(b)-1] ^= 1
	tamper.EncryptedFlowData = base64.StdEncoding.EncodeToString(b)
	bad, _ := json.Marshal(tamper)
	if _, _, e = openFlowEnvelope(bad, key); e == nil {
		t.Fatal("accepted tampered tag")
	}
	now := time.Now()
	jwt := makeFlowJWT(t, "expected-token", "fixture-secret", now.Add(time.Hour).Unix())
	if !validFlowJWT(jwt, "expected-token", "fixture-secret", now) || validFlowJWT(jwt, "wrong-token", "fixture-secret", now) || validFlowJWT(jwt, "expected-token", "wrong-secret", now) || validFlowJWT(jwt, "expected-token", "fixture-secret", now.Add(2*time.Hour)) {
		t.Fatal("JWT validation")
	}
}
func TestMetaFlowEncryptedEndpointScopedAndIdempotent(t *testing.T) {
	const appSecret = "fixture-app-secret"
	const callbackSecret = "fixture-callback-secret-at-least-32-characters"
	t.Setenv("META_BUSINESS_ENABLED", "true")
	t.Setenv("META_WEBHOOK_APP_SECRET", appSecret)
	s, _ := setup(t)
	s.metaRequest = func(_ context.Context, method, path, token, ct string, body io.Reader) (Object, error) {
		if token != "fixture-meta-access" {
			t.Fatal("wrong credential")
		}
		switch {
		case strings.HasPrefix(path, "/12345678901?"):
			return Object{"id": "12345678901", "display_phone_number": "+55 11 99999-0000", "verified_name": "Fixture"}, nil
		case strings.HasPrefix(path, "/98765432101/phone_numbers"):
			return Object{"data": []any{Object{"id": "12345678901"}}}, nil
		case path == "/12345678901/whatsapp_business_encryption" && method == "POST":
			var v Object
			if e := json.NewDecoder(body).Decode(&v); e != nil {
				t.Fatal(e)
			}
			if !strings.Contains(str(v, "business_public_key"), "BEGIN PUBLIC KEY") || strings.Contains(str(v, "business_public_key"), "PRIVATE KEY") {
				t.Fatal("invalid public key registration")
			}
			return Object{"success": true}, nil
		default:
			t.Errorf("unexpected provider operation %s %s", method, path)
			return nil, ErrUnsupported
		}
	}
	var called atomic.Int32
	erp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		raw, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-Connect-Signature-256") != flowRequestSignature(raw, callbackSecret) || r.Header.Get("Idempotency-Key") == "" {
			t.Error("callback signature or idempotency missing")
		}
		var v Object
		_ = json.Unmarshal(raw, &v)
		if str(v, "recipient") != "5511999991234" || str(v, "instanceName") != "meta" {
			t.Error("wrong recipient or scope")
		}
		if boolv(asObject(v["data"]), "fail") {
			w.WriteHeader(502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Object{"screen": "NEXT", "data": Object{"received": true}})
	}))
	defer erp.Close()
	s.network.Client = erp.Client() // synthetic TLS only; production keeps the SSRF-protected client
	want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"meta","integration":"WHATSAPP-BUSINESS","token":"local-meta-token","metaAccessToken":"fixture-meta-access","number":"12345678901","businessId":"98765432101"}`, 201)
	configPath := "/meta/flow-endpoint/meta"
	body, _ := json.Marshal(Object{"enabled": true, "requireTokenSignature": true, "callbackURL": erp.URL, "callbackSecret": callbackSecret})
	want(t, s, "PUT", configPath, "local-meta-token", string(body), 401)
	cfg := want(t, s, "PUT", configPath, adminKey, string(body), 200)
	if bytes.Contains(cfg, []byte(callbackSecret)) || bytes.Contains(cfg, []byte("PRIVATE KEY")) {
		t.Fatal("config leaked")
	}
	var settings Object
	_ = json.Unmarshal(cfg, &settings)
	blk, _ := pem.Decode([]byte(str(settings, "publicKey")))
	if blk == nil {
		t.Fatal("public key missing")
	}
	pubAny, e := x509.ParsePKIXPublicKey(blk.Bytes)
	if e != nil {
		t.Fatal(e)
	}
	pub := pubAny.(*rsa.PublicKey)
	var session Object
	_ = json.Unmarshal(want(t, s, "POST", "/meta/flows/session/meta", "local-meta-token", `{"number":"5511999991234","ttlSeconds":3600}`, 201), &session)
	token := str(session, "flow_token")
	if len(token) != 43 {
		t.Fatal("session token length")
	}
	i, _ := s.store.Get("meta")
	if e := s.verifyOutgoingFlow(i, "5511999999999", token, "", true); e == nil {
		t.Fatal("wrong recipient token accepted")
	}
	if e := s.verifyOutgoingFlow(i, "5511999991234", token, "", true); e != nil {
		t.Fatal(e)
	}
	want(t, s, "POST", configPath, adminKey, `{"confirm":true}`, 200)
	post := func(v Object, signature bool, status int) Object {
		raw, decode := makeFlowEnvelope(t, pub, v)
		r := httptest.NewRequest("POST", "/webhook/meta/flows/meta", bytes.NewReader(raw))
		if signature {
			r.Header.Set("X-Hub-Signature-256", flowRequestSignature(raw, appSecret))
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("want Flow status %d got %d", status, w.Code)
		}
		if status == 200 || status == 427 {
			return decode(w.Body.String())
		}
		return nil
	}
	post(Object{"action": "ping", "version": "4.0"}, false, 432)
	if str(asObject(post(Object{"action": "ping", "version": "4.0"}, true, 200)["data"]), "status") != "active" {
		t.Fatal("health reply")
	}
	request := Object{"action": "data_exchange", "version": "4.0", "screen": "FIRST", "data": Object{"fixture": "hello"}, "flow_token": token}
	post(request, true, 427)
	request["flow_token_signature"] = makeFlowJWT(t, token, appSecret, time.Now().Add(time.Hour).Unix())
	v := post(request, true, 200)
	if str(v, "screen") != "NEXT" {
		t.Fatal("callback response missing")
	}
	post(request, true, 200)
	if called.Load() != 1 {
		t.Fatal("repeated ERP invocation")
	}
	request["data"] = Object{"fail": true}
	post(request, true, 503)
	post(request, true, 503)
	if called.Load() != 2 {
		t.Fatal("uncertain ERP action retried")
	}
	// Signed Cloud completion is persisted and correlated without inventing
	// a successful reply or accepting another recipient's bound token.
	webhook := func(id, from string) {
		response, _ := json.Marshal(Object{"flow_token": token, "fixture": "done"})
		event := Object{"object": "whatsapp_business_account", "entry": []Object{{"id": "98765432101", "changes": []Object{{"value": Object{"metadata": Object{"phone_number_id": "12345678901"}, "messages": []Object{{"id": id, "from": from, "timestamp": "1730000000", "type": "interactive", "interactive": Object{"type": "nfm_reply", "nfm_reply": Object{"name": "flow", "response_json": string(response)}}}}}}}}}}
		raw, _ := json.Marshal(event)
		r := httptest.NewRequest("POST", "/webhook/meta", bytes.NewReader(raw))
		r.Header.Set("X-Hub-Signature-256", flowRequestSignature(raw, appSecret))
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal("Flow reply webhook failed")
		}
	}
	webhook("wamid.correct", "5511999991234")
	webhook("wamid.correct", "5511999991234")
	webhook("wamid.wrong", "5511999999999")
	msg, e := s.store.Message(i.ID, "wamid.correct", "5511999991234@s.whatsapp.net")
	if e != nil || !bytes.Contains(msg.Message, []byte("flow_session_verified")) {
		t.Fatal("signed Flow reply not persisted")
	}
	if _, e = s.store.Message(i.ID, "wamid.wrong", "5511999999999@s.whatsapp.net"); e == nil {
		t.Fatal("wrong recipient Flow reply accepted")
	}

}
