package connect

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSpeechNormalizedHTTPRecordedDurations(t *testing.T) {
	if _, e := exec.LookPath(ffmpegExecutable()); e != nil {
		if os.Getenv("CONNECT_REQUIRE_PACKAGED_FFMPEG") == "true" {
			t.Fatal("packaged FFmpeg unavailable")
		}
		t.Skip("ffmpeg not present")
	}
	t.Setenv("SPEECH_OPENAI_API_KEY", "fixture")
	t.Setenv("SPEECH_LANGUAGE", "portuguese")
	t.Setenv("TRANSCRIPTION_MAX_DURATION_SECONDS", "0")
	for _, ms := range []int{4620, 84420, 133860, 141240} {
		t.Run(fmt.Sprint(ms), func(t *testing.T) {
			var calls, bytesPCM atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if e := r.ParseMultipartForm(2 << 20); e != nil {
					t.Error(e)
					return
				}
				defer r.MultipartForm.RemoveAll()
				f, header, e := r.FormFile("file")
				if e != nil {
					t.Error(e)
					return
				}
				defer f.Close()
				b, e := io.ReadAll(f)
				if e != nil || header.Header.Get("Content-Type") != "audio/wav" || len(b) <= 44 || len(b) > 960044 || r.FormValue("languages[]") != "pt" || r.FormValue("model") != "gpt-transcribe" {
					t.Error("invalid serialized part")
					w.WriteHeader(400)
					return
				}
				bytesPCM.Add(int64(len(b) - 44))
				calls.Add(1)
				fmt.Fprint(w, `{"text":"fixture"}`)
			}))
			defer srv.Close()
			result, d, e := transcribeAudioInSpool(context.Background(), t.TempDir(), makeWAV(make([]byte, ms*32)), "transcription", "openai", "gpt-transcribe", speechDefaultLanguage(), func(ctx context.Context, w []byte, p, m, l string) (string, error) {
				return cloudRecognizeWith(ctx, w, p, m, l, func(ctx context.Context, _, ct, token string, body io.Reader) (Object, error) {
					return cloudRequestWith(srv.Client(), ctx, srv.URL+"/v1/audio/transcriptions", ct, token, body)
				})
			}, nil)
			if e != nil || d != ms || bytesPCM.Load() != int64(ms*32) || calls.Load() != int64((ms+29999)/30000) || int64(strings.Count(result, "fixture")) != calls.Load() {
				t.Fatal("result mismatch", d, bytesPCM.Load(), calls.Load(), e)
			}
		})
	}
}
