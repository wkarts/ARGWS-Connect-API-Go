package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestSpeechParallelQueueAndCatalogIsolation(t *testing.T) {
	if _, e := exec.LookPath(ffmpegExecutable()); e != nil {
		t.Skip("FFmpeg unavailable")
	}
	t.Setenv("SPEECH_ENABLED", "true")
	t.Setenv("SPEECH_PROVIDER", "openai")
	t.Setenv("SPEECH_OPENAI_API_KEY", "synthetic-only-key")
	t.Setenv("SPEECH_MODEL", "whisper-1")
	t.Setenv("SPEECH_LANGUAGE", "pt-BR")
	t.Setenv("SPEECH_MAX_CONCURRENT_JOBS", "3")
	s, _ := setup(t)
	create(t, s, "parallel", "parallel-token")
	entered := make(chan struct{}, 10)
	release := make(chan struct{})
	var countMu sync.Mutex
	count := 0
	s.speech.mu.Lock()
	s.speech.recognize = func(ctx context.Context, b []byte, p, m, l string) (string, error) {
		if p != "openai" || m != "whisper-1" || l != "pt-BR" || !bytes.HasPrefix(b, []byte("RIFF")) {
			t.Error("worker config changed")
		}
		countMu.Lock()
		count++
		countMu.Unlock()
		entered <- struct{}{}
		select {
		case <-release:
			return "synthetic result", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	s.speech.mu.Unlock()
	s.speech.catalogMu.Lock()
	s.speech.catalogDiscover = func(context.Context) (SpeechCatalog, error) {
		// A different recommended model must not change installed selection.
		return SpeechCatalog{Provider: "openai", RecommendedModel: "gpt-transcribe", Models: []SpeechModelOption{{ID: "gpt-transcribe"}}}, nil
	}
	s.speech.catalogMu.Unlock()
	upload := func(idem string) string {
		var data bytes.Buffer
		mp := multipart.NewWriter(&data)
		f, _ := mp.CreateFormFile("audio", "fixture.wav")
		_, _ = f.Write(makeWAV(make([]byte, 3200)))
		_ = mp.Close()
		r := httptest.NewRequest("POST", "/v1/speech/instances/parallel/transcriptions/upload", &data)
		r.Header.Set("Content-Type", mp.FormDataContentType())
		r.Header.Set("apikey", "parallel-token")
		r.Header.Set("Idempotency-Key", idem)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 202 {
			t.Fatal("valid queued audio refused", w.Code, w.Body.String())
		}
		var j SpeechJob
		_ = json.Unmarshal(w.Body.Bytes(), &j)
		if j.ID == "" {
			t.Fatal("no job ID")
		}
		return j.ID
	}
	ids := map[string]bool{}
	for i := 0; i < 7; i++ {
		id := upload("job-" + strconv.Itoa(i))
		ids[id] = true
	}
	if len(ids) != 7 || !ids[upload("job-0")] {
		t.Fatal("duplicate idempotency job")
	}
	for i := 0; i < 3; i++ {
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			t.Fatal("worker remained serial")
		}
	}
	s.speech.mu.Lock()
	active := len(s.speech.cancel)
	s.speech.mu.Unlock()
	if active != 3 {
		t.Fatal("unexpected parallel occupancy", active)
	}
	before := inspectSpeechConfig()
	want(t, s, "GET", "/v1/speech/catalog", adminKey, "", 200)
	after := inspectSpeechConfig()
	if before != after || os.Getenv("SPEECH_OPENAI_API_KEY") != "synthetic-only-key" || speechDefaultLanguage() != "pt-BR" {
		t.Fatal("catalog altered installed config")
	}
	s.speech.mu.Lock()
	still := len(s.speech.cancel)
	s.speech.mu.Unlock()
	if still != 3 {
		t.Fatal("catalog disturbed active processing")
	}
	health := s.speech.health("")
	if health["globalConcurrency"] != 3 || health["pendingLimit"] != 0 || health["instancePendingLimit"] != 0 || health["acceptingJobs"] != true {
		t.Fatal("health falsely reports count admission limit")
	}
	close(release)
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		var finished int
		_ = s.store.db.QueryRow("SELECT count(*) FROM speech_jobs WHERE status='completed'").Scan(&finished)
		if finished == 7 {
			countMu.Lock()
			n := count
			countMu.Unlock()
			if n != 7 {
				t.Fatal("duplicate provider calls", n)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("queued jobs did not complete")
}
