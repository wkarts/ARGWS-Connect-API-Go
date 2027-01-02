package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestSpeechReadinessNoBrokerAndPreciseConfiguration(t *testing.T) {
	t.Setenv("SPEECH_ENABLED", "")
	t.Setenv("TRANSCRIPTION_ENABLED", "")
	t.Setenv("SPEECH_PROVIDER", "OpenAI ")
	t.Setenv("SPEECH_MODEL", "")
	t.Setenv("DICTATION_ENABLED", "false")
	t.Setenv("SPEECH_OPENAI_API_KEY", "")
	t.Setenv("FFMPEG_PATH", "/missing-fixture-ffmpeg")
	s, _ := setup(t)
	health := func() Object {
		var h Object
		b := want(t, s, "GET", "/v1/speech/health", adminKey, "", 200)
		if e := json.Unmarshal(b, &h); e != nil {
			t.Fatal(e)
		}
		return h
	}
	h := health()
	if str(h, "configurationReason") != "SPEECH_OPENAI_CREDENTIAL_MISSING" || boolv(h, "acceptingJobs") || boolv(h, "brokerRequired") || boolv(h, "dictationEnabled") {
		t.Fatal(h)
	}
	_ = health()
	records := want(t, s, "GET", "/diagnostics/events?category=speech", adminKey, "", 200)
	if bytes.Count(records, []byte("speech.configuration")) != 1 {
		t.Fatal(string(records))
	}
	t.Setenv("SPEECH_OPENAI_API_KEY", "secret-fixture-not-a-real-provider-key")
	h = health()
	if str(h, "configurationReason") != "SPEECH_FFMPEG_MISSING" || boolv(h, "acceptingJobs") {
		t.Fatal(h)
	}
	t.Setenv("SPEECH_PROVIDER", "google")
	t.Setenv("SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON", "{invalid")
	t.Setenv("SPEECH_GOOGLE_SERVICE_ACCOUNT_FILE", "")
	h = health()
	if str(h, "model") != "latest_long" || str(h, "configurationReason") != "SPEECH_GOOGLE_CREDENTIAL_INVALID" {
		t.Fatal(h)
	}
	t.Setenv("SPEECH_ENABLED", "false")
	h = health()
	if str(h, "state") != "disabled" || boolv(h, "acceptingJobs") {
		t.Fatal(h)
	}
	records = want(t, s, "GET", "/diagnostics/events?category=speech", adminKey, "", 200)
	if bytes.Contains(records, []byte("secret-fixture")) || bytes.Contains(records, []byte("{invalid")) {
		t.Fatal("credential leaked")
	}
}
func TestSpeechFailureNeverReturnsArbitraryProviderDetails(t *testing.T) {
	for _, tc := range []struct {
		e    error
		code string
	}{
		{errors.New("CLOUD_HTTP_401"), "CLOUD_HTTP_401"},
		{errors.New("CLOUD_HTTP_429"), "CLOUD_HTTP_429"},
		{errors.New("CLOUD_NETWORK"), "CLOUD_NETWORK"},
		{errors.New("INVALID_AUDIO"), "INVALID_AUDIO"},
		{context.DeadlineExceeded, "SPEECH_TIMEOUT"},
		{errors.New("secret-fixture or private transcript"), "TRANSCRIPTION_FAILED"},
	} {
		code, message := speechFailureReason(tc.e)
		if code != tc.code || bytes.Contains([]byte(message), []byte("secret-fixture")) {
			t.Fatal(code, message)
		}
	}
}
