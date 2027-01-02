package connect

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type s3FixtureEngine struct{ *fakeEngine }

func (f *s3FixtureEngine) Send(_ context.Context, op string, r Request) (Message, error) {
	return Message{Key: Object{"id": "s3-outgoing-fixture", "remoteJid": "123456789@s.whatsapp.net", "fromMe": true}, Message: json.RawMessage(`{"documentMessage":{"fileName":"fixture.txt"}}`), Timestamp: time.Now().Unix(), MessageType: "documentMessage"}, nil
}
func testS3ProxyFlow(t *testing.T, endpoint, key, secret, bucket string) {
	t.Helper()
	t.Setenv("S3_ENABLED", "true")
	t.Setenv("S3_INTERNAL_PROXY", "true")
	t.Setenv("S3_ENDPOINT", endpoint)
	t.Setenv("S3_PUBLIC_ENDPOINT", "")
	t.Setenv("S3_BUCKET", bucket)
	t.Setenv("S3_REGION", "us-east-1")
	t.Setenv("S3_ACCESS_KEY", key)
	t.Setenv("S3_SECRET_KEY", secret)
	s, e := newContractTestServer(t, t.TempDir(), adminKey, "https://fixture.invalid", func(i Instance, emit func(Event)) (Engine, error) {
		return &s3FixtureEngine{&fakeEngine{state: "open", emit: emit}}, nil
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	want(t, s, "POST", "/message/sendMedia/one", "one-token", `{"number":"123456789","mediatype":"document","media":"c3ludGhldGlj","fileName":"fixture.txt","mimetype":"text/plain"}`, 201)
	i, e := s.store.Get("one")
	if e != nil {
		t.Fatal(e)
	}
	// Repeated outbound upsert cannot produce a second object; the same
	// instance/message/jid identity is already claimed by the explicit send.
	sent, e := s.store.Message(i.ID, "s3-outgoing-fixture", "123456789@s.whatsapp.net")
	if e != nil {
		t.Fatal(e)
	}
	s.event(i, Event{Name: "messages.upsert", Message: &sent, Data: sent})
	received := Message{Key: Object{"id": "s3-incoming-fixture", "remoteJid": "123456789@s.whatsapp.net", "fromMe": false}, Message: json.RawMessage(`{"documentMessage":{"fileName":"fixture.txt"}}`), Timestamp: time.Now().Unix(), MessageType: "documentMessage"}
	s.event(i, Event{Name: "messages.upsert", Message: &received, Data: received})
	deadline := time.Now().Add(15 * time.Second)
	var count int
	for time.Now().Before(deadline) {
		if s.store.db.QueryRow("SELECT count(*) FROM media_objects WHERE instance_id=?", i.ID).Scan(&count) == nil && count == 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if count != 2 {
		t.Fatalf("expected exactly two media objects, got %d", count)
	}
	ids := []string{}
	for _, mid := range []string{"s3-outgoing-fixture", "s3-incoming-fixture"} {
		var id string
		if e = s.store.db.QueryRow("SELECT id FROM media_objects WHERE instance_id=? AND message_id=?", i.ID, mid).Scan(&id); e != nil {
			t.Fatal(e)
		}
		ids = append(ids, id)
	}
	want(t, s, "POST", "/s3/getMediaUrl/two", "two-token", `{"id":"`+ids[0]+`"}`, 404)
	raw := want(t, s, "POST", "/s3/getMediaUrl/one", "one-token", `{"id":"`+ids[0]+`","expiry":60}`, 200)
	var response Object
	if e = json.Unmarshal(raw, &response); e != nil {
		t.Fatal(e)
	}
	u, e := url.Parse(str(response, "mediaUrl"))
	if e != nil || u.Hostname() != "fixture.invalid" || !strings.HasPrefix(u.Path, "/s3/media/") || len(u.Query().Get("ticket")) != 64 {
		t.Fatal("invalid scoped app URL")
	}
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), endpoint) {
		t.Fatal("internal endpoint/credential leaked")
	}
	want(t, s, "GET", u.Path, "", "", 404)
	want(t, s, "GET", "/s3/media/"+ids[1]+"/content?"+u.RawQuery, "", "", 404)
	body := want(t, s, "GET", u.RequestURI(), "", "", 200)
	if string(body) != "synthetic" {
		t.Fatal("media bytes not recovered")
	}
	// Expired or revoked ticket fails without contacting the storage backend.
	s.s3MediaTickets.mu.Lock()
	for k, v := range s.s3MediaTickets.entries {
		v.expires = time.Now().Add(-time.Second)
		s.s3MediaTickets.entries[k] = v
	}
	s.s3MediaTickets.mu.Unlock()
	want(t, s, "GET", u.RequestURI(), "", "", 404)
}

func TestS3OutgoingAndIncomingPrivateProxy(t *testing.T) {
	var puts atomic.Int32
	var gets atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") || (!strings.HasPrefix(r.URL.Path, "/fixture-bucket/connect-go/") && !(r.Method == "HEAD" && strings.TrimRight(r.URL.Path, "/") == "/fixture-bucket")) {
			t.Error("unexpected unsigned S3 request")
			w.WriteHeader(400)
			return
		}
		switch r.Method {
		case "PUT":
			puts.Add(1)
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("ETag", `"fixture"`)
			w.WriteHeader(200)
		case "HEAD":
			w.WriteHeader(200)
		case "GET":
			gets.Add(1)
			w.Header().Set("Content-Length", "9")
			_, _ = w.Write([]byte("synthetic"))
		default:
			w.WriteHeader(400)
		}
	}))
	defer endpoint.Close()
	testS3ProxyFlow(t, endpoint.URL, "fixture-key", "fixture-secret", "fixture-bucket")
	if puts.Load() != 2 || gets.Load() != 1 {
		t.Fatalf("unexpected actual S3 requests: PUT %d GET %d", puts.Load(), gets.Load())
	}
}

func TestMinIORealMediaRoundtrip(t *testing.T) {
	endpoint := os.Getenv("CONNECT_TEST_MINIO_ENDPOINT")
	if endpoint == "" {
		t.Skip("isolated real MinIO fixture not configured")
	}
	key, secret, bucket := os.Getenv("CONNECT_TEST_MINIO_KEY"), os.Getenv("CONNECT_TEST_MINIO_SECRET"), os.Getenv("CONNECT_TEST_MINIO_BUCKET")
	if key == "" || secret == "" || bucket != "connect-api-media" {
		t.Fatal("invalid isolated fixture configuration")
	}
	testS3ProxyFlow(t, endpoint, key, secret, bucket)
}
