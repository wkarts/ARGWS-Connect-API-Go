package connect

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLegacySpeechLanguageWireContract(t *testing.T) {
	t.Setenv("SPEECH_OPENAI_API_KEY", "synthetic")
	for _, tc := range []struct{ model, language, wantKey, wantHint string }{
		{"gpt-transcribe", "portuguese", "languages[]", "pt"}, {"gpt-transcribe", "Português", "languages[]", "pt"}, {"whisper-1", "portuguese", "language", "pt"},
		{"gpt-transcribe", "en-US", "languages[]", "en"}, {"gpt-transcribe", "zh-TW", "languages[]", "zh-tw"}, {"gpt-transcribe", "AUTO", "", ""},
	} {
		t.Run(tc.model+"_"+tc.language, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/audio/transcriptions" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer synthetic" {
					t.Error("request envelope")
				}
				if e := r.ParseMultipartForm(1 << 20); e != nil {
					t.Error(e)
					return
				}
				defer r.MultipartForm.RemoveAll()
				f, h, e := r.FormFile("file")
				if e != nil {
					t.Error(e)
					return
				}
				defer f.Close()
				blob, _ := io.ReadAll(f)
				if len(blob) < 44 || string(blob[:4]) != "RIFF" || h.Filename != "audio.wav" || h.Header.Get("Content-Type") != "audio/wav" {
					t.Error("WAV metadata")
				}
				if r.FormValue("model") != tc.model || r.FormValue("response_format") != "json" {
					t.Error("model or output changed")
				}
				for _, key := range []string{"language", "languages[]"} {
					values := r.MultipartForm.Value[key]
					if key == tc.wantKey && (len(values) != 1 || values[0] != tc.wantHint) || key != tc.wantKey && len(values) != 0 {
						w.WriteHeader(400)
						io.WriteString(w, `{"error":{"param":"languages[0]","message":"fixture-private"}}`)
						return
					}
				}
				io.WriteString(w, `{"text":"áudio de teste"}`)
			}))
			defer srv.Close()
			result, e := cloudRecognizeWith(context.Background(), makeWAV(make([]byte, 32000)), "openai", tc.model, tc.language, func(ctx context.Context, endpoint, ct, tok string, body io.Reader) (Object, error) {
				if endpoint != "https://api.openai.com/v1/audio/transcriptions" {
					t.Fatal("unexpected endpoint")
				}
				return cloudRequestWith(srv.Client(), ctx, srv.URL+"/v1/audio/transcriptions", ct, tok, body)
			})
			if e != nil || result != "áudio de teste" {
				t.Fatal("provider fixture rejected request:", e)
			}
		})
	}
}

func TestSpeechHTTPRejectionIsScopedAndRedacted(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{400, `{"error":{"code":"invalid_value","param":"languages[0]","message":"fixture-private"}}`, "CLOUD_LANGUAGE_REJECTED"},
		{404, `{"error":{"code":"model_not_found","message":"fixture-private"}}`, "CLOUD_MODEL_REJECTED"},
		{422, `{"error":{"param":"file","message":"fixture-private"}}`, "CLOUD_AUDIO_REJECTED"},
		{401, `{"error":{"param":"model","message":"fixture-private"}}`, "CLOUD_HTTP_401"},
		{400, `{"error":{"param":"fixture-private","message":"fixture-private"}}`, "CLOUD_HTTP_400"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(tc.status); io.WriteString(w, tc.body) }))
		_, e := cloudRequestWith(srv.Client(), context.Background(), srv.URL+"/v1/audio/transcriptions", "application/json", "", strings.NewReader("{}"))
		srv.Close()
		if e == nil {
			t.Fatal("expected rejection")
		}
		code, msg := speechFailureReason(e)
		if e.Error() != tc.want || code != tc.want || strings.Contains(msg, "fixture-private") {
			t.Errorf("want %q; got %q", tc.want, code)
		}
	}
}

func TestProviderLanguageBoundaries(t *testing.T) {
	for _, tc := range []struct {
		p, in, out string
		valid      bool
	}{
		{"google", "portuguese", "pt-BR", true}, {"google", "Português", "pt-BR", true}, {"google", "pt-PT", "pt-PT", true},
		{"google", "auto", "auto", false}, {"openai", "automatically????", "", false}, {"openai", "portguese", "", false},
		{"openai", "Spanish", "es", true}, {"openai", "pt_BR", "pt-BR", true}, {"openai", "cmn", "cmn", true},
	} {
		got, ok := normalizedSpeechLanguage(tc.p, "", tc.in)
		if got != tc.out || ok != tc.valid {
			t.Errorf("%s %s => %q %v", tc.p, tc.in, got, ok)
		}
	}
}
