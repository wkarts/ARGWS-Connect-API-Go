package connect

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func graphMediaUploadFixture(t *testing.T, s *Server, data []byte) string {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	_ = w.WriteField("messaging_product", "whatsapp")
	_ = w.WriteField("type", "image/png")
	f, e := w.CreateFormFile("file", "fixture.png")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.Write(data); e != nil {
		t.Fatal(e)
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	req := httptest.NewRequest("POST", "/graph/v20.0/5511999991234/media", &b)
	req.Header.Set("Authorization", "Bearer one-token")
	req.Header.Set("Content-Type", w.FormDataContentType())
	out := httptest.NewRecorder()
	s.ServeHTTP(out, req)
	if out.Code != 200 {
		t.Fatalf("upload: %d %s", out.Code, out.Body.String())
	}
	var result Object
	if json.Unmarshal(out.Body.Bytes(), &result) != nil || str(result, "id") == "" {
		t.Fatal("invalid upload result")
	}
	return str(result, "id")
}
func graphMediaHTTP(t *testing.T, s *Server, method, path, token string, status int) []byte {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("%s %s: %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	return w.Body.Bytes()
}
func graphMediaMetadataFixture(t *testing.T, s *Server, id string) Object {
	t.Helper()
	var v Object
	if e := json.Unmarshal(graphMediaHTTP(t, s, "GET", "/graph/v20.0/"+id, "one-token", 200), &v); e != nil {
		t.Fatal(e)
	}
	return v
}
func TestGraphMediaUploadScopedRetrievalSendAndTicket(t *testing.T) {
	s, f, i := graphFixture(t)
	two, e := s.store.Get("two")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.store.db.Exec("UPDATE instances SET number=? WHERE id=?", "5511999995678", two.ID); e != nil {
		t.Fatal(e)
	}
	data := []byte{137, 80, 78, 71, 13, 10, 26, 10, 0, 127, 255}
	id := graphMediaUploadFixture(t, s, data)
	if len(f.sent) != 0 {
		t.Fatal("upload attempted to send")
	}
	v := graphMediaMetadataFixture(t, s, id)
	actual, e := s.store.graphMediaGet(i.ID, id)
	if e != nil || !bytes.Equal(actual.Data, data) || v["sha256"] != actual.SHA256 || intv(v, "file_size") != len(data) || v["mime_type"] != "image/png" {
		t.Fatal("media metadata does not match actual bytes")
	}
	graphMediaHTTP(t, s, "GET", "/graph/v20.0/"+id, "two-token", 404)
	graphMediaHTTP(t, s, "GET", "/graph/v20.0/"+id, "", 401)
	link := str(v, "url")
	u, e := url.Parse(link)
	if e != nil || u.Query().Get("token") == "" || strings.Contains(link, "one-token") {
		t.Fatal("temporary URL leaked local token or missing ticket")
	}
	if got := graphMediaHTTP(t, s, "GET", link, "", 200); !bytes.Equal(got, data) {
		t.Fatal("download changed bytes")
	}
	graphMediaHTTP(t, s, "GET", "/graph/v20.0/other/content?token="+u.Query().Get("token"), "", 404)
	graphMediaHTTP(t, s, "GET", "/graph/v21.0/"+id+"/content?token="+u.Query().Get("token"), "", 404)
	send := `{"to":"5511999997777","type":"image","image":{"id":"` + id + `","caption":"fixture"}}`
	graphPOST(t, s, "one-token", send, 200)
	if len(f.sent) != 1 || !bytes.Equal(f.sent[0].Bytes, data) || f.sent[0].MIME != "image/png" {
		t.Fatal("media ID not used in send")
	}
	req := httptest.NewRequest("POST", "/graph/v20.0/5511999991234/status", strings.NewReader(`{"type":"image","all_contacts":true,"image":{"id":"`+id+`"}}`))
	req.Header.Set("Authorization", "Bearer one-token")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 || len(f.sent) != 2 || !bytes.Equal(f.sent[1].Bytes, data) || f.ops[1] != "sendStatus" {
		t.Fatalf("status ID failed: %d %s", w.Code, w.Body.String())
	}
	// A ticket is revoked when its instance's facade is disabled.
	want(t, s, "PUT", "/compat/meta/one", "one-token", `{"enabled":false}`, 200)
	graphMediaHTTP(t, s, "GET", link, "", 404)
	want(t, s, "PUT", "/compat/meta/one", "one-token", `{"enabled":true}`, 200)
	graphMediaHTTP(t, s, "GET", link, "", 404)
	fresh := str(graphMediaMetadataFixture(t, s, id), "url")
	s.graphMediaTickets.mu.Lock()
	s.graphMediaTickets.now = func() time.Time { return time.Now().Add(6 * time.Minute) }
	s.graphMediaTickets.mu.Unlock()
	graphMediaHTTP(t, s, "GET", fresh, "", 404)
}
func TestGraphMediaLazyProviderAndAmbiguousMessage(t *testing.T) {
	s, _, i := graphFixture(t)
	m := Message{Key: Object{"id": "incoming-media", "remoteJid": "5511999997777@s.whatsapp.net", "fromMe": false}, Message: json.RawMessage(`{"documentMessage":{"mimetype":"application/octet-stream","fileName":"fixture.bin"}}`), MessageType: "documentMessage", Timestamp: 1}
	if e := s.store.SaveMessage(i.ID, m); e != nil {
		t.Fatal(e)
	}
	v := graphMediaMetadataFixture(t, s, "incoming-media")
	if intv(v, "file_size") != len("synthetic") {
		t.Fatal("metadata did not materialize provider bytes")
	}
	if got := graphMediaHTTP(t, s, "GET", str(v, "url"), "", 200); string(got) != "synthetic" {
		t.Fatal("materialized bytes changed")
	}
	// Cached message media must not outlive an ambiguous or invisible source.
	m.Key["remoteJid"] = "5511999998888@s.whatsapp.net"
	if e := s.store.SaveMessage(i.ID, m); e != nil {
		t.Fatal(e)
	}
	graphMediaHTTP(t, s, "GET", "/graph/v20.0/incoming-media", "one-token", 409)
	graphMediaHTTP(t, s, "GET", str(v, "url"), "", 404)
}

func TestGraphMediaRequiresCanonicalServerURLBeforeMaterialization(t *testing.T) {
	s, _, i := graphFixture(t)
	initialURL := s.serverURL
	s.serverURL = ""
	data := []byte{137, 80, 78, 71, 0, 1, 2, 255}
	upload := graphMediaUploadFixture(t, s, data)
	saved, e := s.store.graphMediaGet(i.ID, upload)
	if e != nil {
		t.Fatal(e)
	}
	graphMediaHTTP(t, s, "GET", "/graph/v20.0/"+upload, "", 401)
	result := graphMediaHTTP(t, s, "GET", "/graph/v20.0/"+upload, "one-token", 503)
	if !bytes.Contains(result, []byte("SERVER_URL")) {
		t.Fatal("missing actionable configuration error")
	}
	m := Message{Key: Object{"id": "unmaterialized", "remoteJid": "5511999997777@s.whatsapp.net", "fromMe": false}, Message: json.RawMessage(`{"documentMessage":{"mimetype":"application/octet-stream","fileName":"fixture.bin"}}`), MessageType: "documentMessage", Timestamp: 1}
	if e = s.store.SaveMessage(i.ID, m); e != nil {
		t.Fatal(e)
	}
	graphMediaHTTP(t, s, "GET", "/graph/v20.0/unmaterialized", "one-token", 503)
	if _, e = s.store.graphMediaGet(i.ID, "unmaterialized"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("provider downloaded before URL was configured")
	}
	s.serverURL = initialURL
	metadata := graphMediaMetadataFixture(t, s, upload)
	if metadata["sha256"] != saved.SHA256 {
		t.Fatal("upload changed while URL absent")
	}
	if got := graphMediaHTTP(t, s, "GET", str(metadata, "url"), "", 200); !bytes.Equal(got, data) {
		t.Fatal("download changed bytes")
	}
	_ = graphMediaMetadataFixture(t, s, "unmaterialized")
}
