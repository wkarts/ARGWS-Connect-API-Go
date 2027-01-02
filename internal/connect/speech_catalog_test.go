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
	"mime"
	"mime/multipart"
	"strings"
	"testing"
)

func TestSpeechCatalogOpenAIOnlyFileModels(t *testing.T) {
	t.Setenv("SPEECH_PROVIDER", "openai")
	t.Setenv("SPEECH_OPENAI_API_KEY", "catalog-fixture-key")
	count := 0
	get := func(_ context.Context, endpoint, key string) (Object, error) {
		count++
		if !strings.HasPrefix(endpoint, "https://api.openai.com/v1/models?") || key != "catalog-fixture-key" {
			t.Fatal("unexpected catalog request")
		}
		if count == 1 {
			return Object{"has_more": true, "last_id": "fixture-page", "data": []any{Object{"id": "gpt-realtime-2"}, Object{"id": "whisper-1"}, Object{"id": "gpt-transcribe"}, Object{"id": "tts-1"}}}, nil
		}
		if !strings.Contains(endpoint, "after=fixture-page") {
			t.Fatal("missing pagination")
		}
		return Object{"has_more": false, "data": []any{Object{"id": "gpt-4o-mini-transcribe-2025-12-15"}, Object{"id": "gpt-transcribe"}, Object{"id": "gpt-image-2"}}}, nil
	}
	c, e := discoverSpeechCatalog(context.Background(), get, nil)
	if e != nil || !c.CredentialVerified || c.RecommendedModel != "gpt-transcribe" || len(c.Models) != 3 || count != 2 {
		t.Fatal(c, e, count)
	}
	if c.Models[0].ID != "gpt-transcribe" || c.Models[0].Deprecated || !c.Models[1].Deprecated {
		t.Fatal("recommendation incorrect")
	}
	for _, m := range c.Models {
		if len(m.Languages) < 50 {
			t.Fatal("language hints missing")
		}
		for _, l := range m.Languages {
			if l.Code == "pt" && l.Label == "" {
				t.Fatal("language label missing")
			}
		}
	}
	b, _ := json.Marshal(c)
	if bytes.Contains(b, []byte("catalog-fixture-key")) {
		t.Fatal("credential leaked")
	}
}
func TestSpeechCatalogGoogleUsesOnlyOAuthAndDocumentedV1(t *testing.T) {
	t.Setenv("SPEECH_PROVIDER", "google")
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	raw := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	data, _ := json.Marshal(Object{"type": "service_account", "client_email": "fixture@example.invalid", "private_key": string(raw)})
	t.Setenv("SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON", string(data))
	calls := 0
	request := func(_ context.Context, endpoint, ct, token string, body io.Reader) (Object, error) {
		calls++
		if endpoint != "https://oauth2.googleapis.com/token" || token != "" || ct != "application/x-www-form-urlencoded" {
			t.Fatal("unexpected request")
		}
		return Object{"access_token": "fixture-token"}, nil
	}
	c, e := discoverSpeechCatalog(context.Background(), nil, request)
	if e != nil || calls != 1 || c.Source != "google-v1-documented-catalog" || c.RecommendedModel != "latest_long" || len(c.Models) < 5 {
		t.Fatal(c, e)
	}
	for _, model := range c.Models {
		if model.ID == "chirp_3" {
			t.Fatal("V2 model incorrectly advertised")
		}
		if model.ID == "latest_long" {
			found := false
			for _, l := range model.Languages {
				if l.Code == "pt-BR" {
					found = true
				}
			}
			if !found {
				t.Fatal("Portuguese unavailable in catalog")
			}
		}
	}
	b, _ := json.Marshal(c)
	if bytes.Contains(b, []byte("fixture-token")) || bytes.Contains(b, []byte("fixture@example")) {
		t.Fatal("credential leaked")
	}
	if googleSpeechLanguage("latest_long", "es") != "es-ES" || googleSpeechLanguage("latest_long", "pt-PT") != "pt-PT" || !googleSpeechPunctuation("latest_long", "pt-BR") || googleSpeechPunctuation("medical_dictation", "pt-BR") {
		t.Fatal("incorrect Google model locale")
	}
}
func TestCurrentOpenAIFileTranscriptionUsesLanguagesArray(t *testing.T) {
	t.Setenv("SPEECH_OPENAI_API_KEY", "catalog-fixture-key")
	for _, model := range []string{"gpt-transcribe", "whisper-1"} {
		_, e := cloudRecognizeWith(context.Background(), makeWAV(make([]byte, 32000)), "openai", model, "pt-BR", func(_ context.Context, endpoint, ct, token string, body io.Reader) (Object, error) {
			if endpoint != "https://api.openai.com/v1/audio/transcriptions" || token != "catalog-fixture-key" {
				t.Fatal("bad endpoint")
			}
			_, params, e := mime.ParseMediaType(ct)
			if e != nil {
				t.Fatal(e)
			}
			form, e := multipart.NewReader(body, params["boundary"]).ReadForm(1 << 20)
			if e != nil {
				t.Fatal(e)
			}
			defer form.RemoveAll()
			if model == "gpt-transcribe" {
				if len(form.Value["languages[]"]) != 1 || form.Value["languages[]"][0] != "pt" || len(form.Value["language"]) != 0 {
					t.Fatal("current language contract incorrect")
				}
			} else if len(form.Value["language"]) != 1 || form.Value["language"][0] != "pt" || len(form.Value["languages[]"]) != 0 {
				t.Fatal("legacy language contract incorrect")
			}
			return Object{"text": "fixture"}, nil
		})
		if e != nil {
			t.Fatal(e)
		}
	}
}
func TestSpeechCatalogAdminAndMissingKey(t *testing.T) {
	t.Setenv("SPEECH_PROVIDER", "openai")
	t.Setenv("SPEECH_OPENAI_API_KEY", "")
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	want(t, s, "GET", "/v1/speech/catalog", "one-token", "", 403)
	want(t, s, "GET", "/v1/speech/catalog", adminKey, "", 503)
	want(t, s, "GET", "/v1/speech/catalog", adminKey, "", 429)
}
