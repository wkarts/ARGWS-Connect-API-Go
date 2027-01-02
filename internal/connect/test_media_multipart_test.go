package connect

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"testing"
)

func TestInstanceMediaMultipartUsesExistingScopedRoutes(t *testing.T) {
	s, fakes := setup(t)
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	want(t, s, "GET", "/instance/connect/one", "one-token", "", 200)
	fakes["one"].mu.Lock()
	fakes["one"].state = "open"
	fakes["one"].mu.Unlock()
	for _, tc := range []struct{ kind, mime, filename, endpoint, intent, ptt string }{
		{"image", "image/jpeg", "fixture.jpg", "sendMedia", "", ""},
		{"video", "video/mp4", "fixture.mp4", "sendMedia", "", ""},
		{"document", "application/octet-stream", "fixture.bin", "sendMedia", "", ""},
		{"audio", "audio/mpeg", "fixture.mp3", "sendWhatsAppAudio", "attachment", "false"},
		{"audio", "audio/ogg", "fixture.ogg", "sendWhatsAppAudio", "voice_note", "true"},
	} {
		var payload bytes.Buffer
		mp := multipart.NewWriter(&payload)
		for k, v := range map[string]string{"number": "5511999990000", "mediatype": tc.kind, "mimetype": tc.mime, "fileName": tc.filename, "caption": "Legenda fixture", "intent": tc.intent, "ptt": tc.ptt} {
			if v != "" {
				_ = mp.WriteField(k, v)
			}
		}
		part, e := mp.CreateFormFile("file", tc.filename)
		if e != nil {
			t.Fatal(e)
		}
		_, _ = part.Write([]byte("synthetic bytes"))
		_ = mp.Close()
		r := httptest.NewRequest("POST", "/message/"+tc.endpoint+"/one", &payload)
		r.Header.Set("Content-Type", mp.FormDataContentType())
		r.Header.Set("apikey", "one-token")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 201 {
			t.Fatal(tc.endpoint, w.Code, w.Body.String())
		}
		f := fakes["one"]
		f.mu.Lock()
		last := f.sent[len(f.sent)-1]
		op := f.ops[len(f.ops)-1]
		f.mu.Unlock()
		if op != tc.endpoint || last.MediaType != tc.kind || last.MIME != tc.mime || last.Filename != tc.filename || !bytes.Equal(last.Bytes, []byte("synthetic bytes")) {
			t.Fatal("multipart payload mismatch")
		}
		if tc.kind == "audio" && (last.Intent != tc.intent || last.PTT == nil || *last.PTT != (tc.ptt == "true")) {
			t.Fatal("audio intent mismatch")
		}
	}
	want(t, s, "POST", "/message/sendMedia/two", "one-token", `{"number":"5511999990000","mediatype":"document","media":"Zml4dHVyZQ=="}`, 401)
}
