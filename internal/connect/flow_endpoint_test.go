package connect

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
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
func TestExternalFlowDataEndpointUnavailable(t *testing.T) {
	t.Setenv("META_BUSINESS_ENABLED", "true")
	t.Setenv("META_WEBHOOK_APP_SECRET", "fixture-only")
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	want(t, s, "GET", "/meta/flow-endpoint/one", "one-token", "", 501)
	want(t, s, "PUT", "/meta/flow-endpoint/one", "one-token", `{"enabled":true}`, 501)
	want(t, s, "POST", "/meta/flows/session/one", "one-token", `{"number":"5511999997777"}`, 501)
	want(t, s, "POST", "/webhook/meta/flows/one", "", "{}", 501)
}
