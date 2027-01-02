package connect

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGraphTranscriptionCloudQueueScopeRetryAndDelete(t *testing.T) {
	t.Setenv("SPEECH_ENABLED", "true")
	t.Setenv("SPEECH_PROVIDER", "openai")
	t.Setenv("SPEECH_MODEL", "whisper-1")
	t.Setenv("SPEECH_OPENAI_API_KEY", "fixture-not-a-real-provider-key")
	s, _, i := graphFixture(t)
	// All workers stopped in graphFixture: no external AI requests, audio is
	// synthetic; only admission, scope and persistence are being validated.
	path := "/graph/v20.0/5511999991234/transcriptions"
	call := func(method, suffix, token, body string, status int) Object {
		t.Helper()
		req := httptest.NewRequest(method, path+suffix, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s got %d want %d: %s", method, suffix, w.Code, status, w.Body.String())
		}
		var v Object
		if json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal("invalid Graph speech JSON")
		}
		return v
	}
	msg := Message{Key: Object{"id": "audio-fixture", "remoteJid": "5511999997777@s.whatsapp.net", "fromMe": false}, Message: json.RawMessage(`{"audioMessage":{"mimetype":"audio/ogg"}}`), MessageType: "audioMessage", Timestamp: 1}
	if e := s.store.SaveMessage(i.ID, msg); e != nil {
		t.Fatal(e)
	}
	v := call("POST", "", "one-token", `{"messaging_product":"whatsapp","message_id":"audio-fixture","language":"pt-BR"}`, 202)
	id := str(v, "id")
	if id == "" || str(v, "status") != "queued" || str(asObject(v["connect_api"]), "source") != "message" {
		t.Fatal("Graph queue envelope mismatch")
	}
	if str(call("GET", "/"+id, "one-token", "", 200), "id") != id {
		t.Fatal("job fetch failed")
	}
	call("GET", "/"+id, "two-token", "", 401)
	call("POST", "", "one-token", `{"message_id":"audio-fixture","messaging_product":"bad"}`, 400)
	call("POST", "", "one-token", `{"message_id":"audio-fixture","instanceId":"other"}`, 400)
	j, e := s.speech.get(i.ID, id, "transcription")
	if e != nil {
		t.Fatal(e)
	}
	j.Status = "failed"
	j.Stage = "failed"
	if ok, e := s.speech.save(j, "queued"); e != nil || !ok {
		t.Fatal("cannot simulate failed job")
	}
	if v = call("POST", "/"+id+"/retry", "one-token", "", 202); str(v, "status") != "queued" || intv(v, "generation") != 2 {
		t.Fatal("retry status mismatch")
	}
	if v = call("DELETE", "/"+id, "one-token", "", 200); v["deleted"] != true || v["cancelled"] != true || v["source_retained"] != true || v["source_removed"] != false {
		t.Fatal("queued deletion should preserve original message")
	}
	if _, e = s.store.Message(i.ID, "audio-fixture", "5511999997777@s.whatsapp.net"); e != nil {
		t.Fatal("original message removed")
	}
	call("GET", "/"+id, "one-token", "", 404)
	var b bytes.Buffer
	mp := multipart.NewWriter(&b)
	_ = mp.WriteField("language", "pt-BR")
	f, e := mp.CreateFormFile("file", "fixture.ogg")
	if e != nil {
		t.Fatal(e)
	}
	_, _ = f.Write([]byte("synthetic audio"))
	_ = mp.Close()
	req := httptest.NewRequest("POST", path, &b)
	req.Header.Set("Authorization", "Bearer one-token")
	req.Header.Set("Content-Type", mp.FormDataContentType())
	out := httptest.NewRecorder()
	s.ServeHTTP(out, req)
	if out.Code != 202 {
		t.Fatalf("multipart queue: %d %s", out.Code, out.Body.String())
	}
	v = Object{}
	if json.Unmarshal(out.Body.Bytes(), &v) != nil || str(asObject(v["connect_api"]), "source") != "upload" {
		t.Fatal("upload job envelope mismatch")
	}
	if v = call("DELETE", "/"+str(v, "id"), "one-token", "", 200); v["source_removed"] != true || v["source_retained"] != false {
		t.Fatal("upload source deletion mismatch")
	}
}
