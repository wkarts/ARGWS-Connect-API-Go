package connect

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func assertNodeSpeechHistory(t *testing.T, s *Store) {
	t.Helper()
	var n int
	if e := s.db.QueryRow("SELECT count(*) FROM speech_jobs WHERE audio IS NOT NULL OR status IN ('queued','processing')").Scan(&n); e != nil || n != 0 {
		t.Fatal("historical audio or active job was fabricated")
	}
	var raw string
	if e := s.db.QueryRow("SELECT body FROM speech_jobs WHERE id=?", "historic-speech-one").Scan(&raw); e != nil || strings.Contains(raw, "transcricao historica") || strings.Contains(raw, "private/source-fixture") {
		t.Fatal("speech history not encrypted")
	}
	svc := newSpeech(&Server{store: s})
	j, e := svc.get("ci_node_one", "historic-speech-one", "transcription")
	if e != nil || !j.Historical || j.HistoryCipher != "" {
		t.Fatal("history lookup failed")
	}
	out, e := json.Marshal(speechOutput(j))
	if e != nil || !bytes.Contains(out, []byte("9007199254740997")) || !bytes.Contains(out, []byte("transcricao historica ficticia")) || bytes.Contains(out, []byte("private/source-fixture")) || !bytes.Contains(out, []byte(`"sizeBytes":null`)) {
		t.Fatal("source public receipt or precision lost")
	}
	if _, e = svc.get("ci_node_two", "historic-speech-one", "transcription"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("cross tenant speech history")
	}
	if _, e = svc.get("ci_node_one", "historic-speech-global", "dictation"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("global dictation exposed to tenant")
	}
	if _, e = svc.get("", "historic-speech-global", "dictation"); e != nil {
		t.Fatal("global admin history missing")
	}
	if _, e = svc.get("", "active-speech-one", "transcription"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("active job imported")
	}
	if _, e = svc.get("", "orphan-speech", "transcription"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("deleted tenant job promoted")
	}
}

func speechNodeFixture(t *testing.T, id, tenant string) Object {
	t.Helper()
	raw := `{"id":"` + id + `","instanceId":"` + tenant + `","scopeKey":"instance:` + tenant + `","mode":"transcription","sourceType":"upload","sourceKey":"private/source-fixture","sourceMimeType":"audio/ogg","provider":"openai","model":"whisper-1","status":"failed","progressPercent":0,"processedDurationMs":0,"generation":1,"attempts":1,"durationKnown":false,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z","text":"historico privado","segments":[{"number":9007199254740997}]}`
	return managerFixtureRow(t, raw)
}

func TestNodeSpeechHistoryScopeAndNoReplay(t *testing.T) {
	t.Setenv("DATABASE_PROVIDER", "sqlite")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	t.Setenv("DATABASE_SCHEMA", "")
	s, e := OpenStore(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, i := range []string{"one", "two"} {
		if e = s.Insert(Instance{ID: i, Name: i, Created: nowISO(), Integration: "WHATSAPP-WHATSMEOW", TokenHash: digest("token" + i)}, "token"+i, Object{}, Webhook{}); e != nil {
			t.Fatal(e)
		}
	}
	v := newNodeValidator(&NodeMigrationReport{Adjustments: map[string]int64{}})
	v.instances["one"] = true
	row := speechNodeFixture(t, "history", "one")
	if e = v.validate(nodeSpeechTable, row); e != nil {
		t.Fatal(e)
	}
	row["messageId"] = "cross-message"
	row["parentInstance"] = "two"
	if e = v.validate(nodeSpeechTable, row); e == nil {
		t.Fatal("cross-tenant source message accepted")
	}
	delete(row, "messageId")
	delete(row, "parentInstance")
	row["status"] = "processing"
	if e = v.validate(nodeSpeechTable, row); e == nil {
		t.Fatal("active source job accepted")
	}
	row["status"] = "failed"
	row["scopeKey"] = "admin:global"
	if e = v.validate(nodeSpeechTable, row); e == nil {
		t.Fatal("tenant promoted to admin scope")
	}
	row["scopeKey"] = "instance:one"
	tx, e := s.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	if e = writeNodeSpeechHistory(s, tx, row); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	svc := newSpeech(&Server{store: s, tokenHash: digest("history-admin")})
	list := func(tenant, token string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/v1/speech/instances/"+tenant+"/transcriptions", nil)
		r.SetPathValue("instanceName", tenant)
		r.Header.Set("apikey", token)
		svc.action(w, r)
		if w.Code != status {
			t.Fatalf("list status %d wanted %d", w.Code, status)
		}
		return w.Body.String()
	}
	if out := list("one", "tokenone", 200); !strings.Contains(out, "historico privado") || strings.Contains(out, "historyCipher") || strings.Contains(out, "private/source-fixture") {
		t.Fatal("history list exposed storage metadata or lost text")
	}
	if out := list("two", "tokentwo", 200); strings.Contains(out, "historico privado") {
		t.Fatal("tenant list leak")
	}
	list("one", "tokentwo", 401)
	call := func(method, suffix, tenant string, status int) Object {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/v1/speech/transcriptions/history"+suffix, nil)
		svc.jobAction(w, r, tenant, "transcription", "history", false)
		if w.Code != status {
			t.Fatalf("%s %s got %d want %d: %s", method, suffix, w.Code, status, w.Body.String())
		}
		var out Object
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	out := call("GET", "", "one", 200)
	if out["historical"] != true || out["sourceAvailable"] != false || str(out, "text") != "historico privado" || out["historyCipher"] != nil {
		t.Fatal("history response mismatch")
	}
	call("GET", "", "two", 404)
	call("POST", "/retry", "one", 410)
	out = call("POST", "/cancel", "one", 200)
	if str(out, "status") != "failed" {
		t.Fatal("history mutated")
	}
	out = call("DELETE", "", "one", 200)
	if out["sourceRemoved"] != false || out["sourceAvailable"] != false || out["deleted"] != true {
		t.Fatal("source deletion fabricated")
	}
	call("GET", "", "one", 404)
}
