package connect

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Test both sides of recovery: the database history is not proof of object
// storage recovery. Fixtures use an isolated S3-compatible HTTP transport and
// never connect WhatsApp or an external bucket.
func TestS3RecoveryRequiresObjectAndMetadata(t *testing.T) {
	t.Setenv("DATABASE_PROVIDER", "sqlite")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	t.Setenv("DATABASE_SCHEMA", "")
	t.Setenv("AUTO_CONNECT", "false")
	t.Setenv("S3_ENABLED", "true")
	t.Setenv("S3_BUCKET", "source-fixture")
	t.Setenv("S3_REGION", "us-east-1")
	t.Setenv("S3_ACCESS_KEY", "fixture-key")
	t.Setenv("S3_SECRET_KEY", "fixture-secret")
	t.Setenv("S3_PUBLIC_ENDPOINT", "")
	var mu sync.Mutex
	objects := map[string][]byte{}
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PUT":
			if !strings.Contains(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") {
				t.Error("unsigned fixture upload")
				w.WriteHeader(403)
				return
			}
			data, e := io.ReadAll(r.Body)
			if e != nil {
				w.WriteHeader(500)
				return
			}
			objects[r.URL.Path] = bytes.Clone(data)
			w.Header().Set("ETag", `"fixture"`)
			w.WriteHeader(200)
		case "HEAD", "GET":
			if r.Method == "HEAD" && !strings.Contains(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") {
				w.WriteHeader(403)
				return
			}
			if r.Method == "GET" && r.URL.Query().Get("X-Amz-Signature") == "" {
				w.WriteHeader(403)
				return
			}
			data, ok := objects[r.URL.Path]
			if !ok {
				w.WriteHeader(404)
				return
			}
			if r.Method == "HEAD" {
				w.WriteHeader(200)
				return
			}
			_, _ = w.Write(data)
		default:
			w.WriteHeader(400)
		}
	}))
	defer endpoint.Close()
	t.Setenv("S3_ENDPOINT", endpoint.URL)
	sourceDir, targetDir := t.TempDir(), t.TempDir()
	source, e := NewServer(sourceDir, adminKey, "", func(i Instance, emit func(Event)) (Engine, error) { return &fakeEngine{state: "open", emit: emit}, nil }, NewNetwork([]string{"127.0.0.1"}))
	if e != nil {
		t.Fatal(e)
	}
	closed := false
	defer func() {
		if !closed {
			source.Close()
		}
	}()
	create(t, source, "media", "media-token")
	i, e := source.store.Get("media")
	if e != nil {
		t.Fatal(e)
	}
	m := Message{Key: Object{"id": "backup-fixture", "remoteJid": "5511999990000@s.whatsapp.net", "fromMe": false}, Timestamp: time.Now().Unix(), Message: json.RawMessage(`{"imageMessage":{"caption":"fixture"}}`), MessageType: "imageMessage"}
	source.event(i, Event{Name: "messages.upsert", Data: m, Message: &m})
	var id, key string
	var size int
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if source.store.db.QueryRow("SELECT id,object_key,size FROM media_objects WHERE instance_id=?", i.ID).Scan(&id, &key, &size) == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if id == "" || size <= 0 {
		t.Fatal("fixture upload missing")
	}
	mu.Lock()
	backupObject := bytes.Clone(objects["/source-fixture/"+key])
	mu.Unlock()
	if !bytes.Equal(backupObject, []byte("synthetic")) || len(backupObject) != size {
		t.Fatal("fixture bytes did not match metadata")
	}
	wantHash := sha256.Sum256(backupObject)
	if e = source.Close(); e != nil {
		t.Fatal(e)
	}
	closed = true
	// Consistent stopped SQLite backup and original encryption key.
	for _, file := range []string{"connect.db", "token.key"} {
		raw, x := os.ReadFile(filepath.Join(sourceDir, file))
		if x != nil {
			t.Fatal(x)
		}
		if x = os.WriteFile(filepath.Join(targetDir, file), raw, 0600); x != nil {
			t.Fatal(x)
		}
	}
	t.Setenv("S3_BUCKET", "restored-fixture")
	target, e := NewServer(targetDir, adminKey, "", func(Instance, func(Event)) (Engine, error) {
		return nil, errors.New("restore fixture must not construct WhatsApp")
	}, NewNetwork([]string{"127.0.0.1"}))
	if e != nil {
		t.Fatal(e)
	}
	defer target.Close()
	payload := `{"id":"` + id + `","expiry":60}`
	want(t, target, "POST", "/s3/getMedia/media", "media-token", payload, 201)
	want(t, target, "POST", "/s3/getMediaUrl/media", "media-token", payload, 404)
	// Recover the exact object separately to the new isolated bucket.
	mu.Lock()
	objects["/restored-fixture/"+key] = bytes.Clone(backupObject)
	mu.Unlock()
	response := want(t, target, "POST", "/s3/getMediaUrl/media", "media-token", payload, 200)
	var v Object
	if json.Unmarshal(response, &v) != nil {
		t.Fatal("invalid media URL result")
	}
	signed := str(v, "mediaUrl")
	if !strings.HasPrefix(signed, endpoint.URL+"/restored-fixture/") || !strings.Contains(signed, "X-Amz-Signature") {
		t.Fatal("fresh signed restore URL missing")
	}
	r, e := http.Get(signed)
	if e != nil {
		t.Fatal("fixture download failed")
	}
	data, e := io.ReadAll(r.Body)
	r.Body.Close()
	if e != nil || r.StatusCode != 200 || sha256.Sum256(data) != wantHash || !bytes.Equal(data, backupObject) {
		t.Fatal("restored object checksum mismatch")
	}
}
