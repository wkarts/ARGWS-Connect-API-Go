package connect

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

func TestPostgresQueryDialect(t *testing.T) {
	cases := map[string]string{
		"SELECT '?' AS literal, ? AS a, 'it''s?' AS b, ? AS c":                                               "SELECT '?' AS literal, $1 AS a, 'it''s?' AS b, $2 AS c",
		"INSERT OR IGNORE INTO x(a,b) VALUES(?,?)":                                                           "INSERT INTO x(a,b) VALUES($1,$2) ON CONFLICT DO NOTHING",
		"INSERT INTO status_views(ts) VALUES(?) ON CONFLICT(id) DO UPDATE SET ts=MAX(ts,excluded.ts)":        "INSERT INTO status_views(ts) VALUES($1) ON CONFLICT(id) DO UPDATE SET ts=GREATEST(status_views.ts,excluded.ts)",
		"SELECT body FROM messages WHERE json_extract(body,'$.key.fromMe')=1":                                "SELECT body FROM messages WHERE (body::jsonb->'key'->>'fromMe')='true'",
		"SELECT body FROM messages ORDER BY ts DESC,rowid DESC":                                              "SELECT body FROM messages ORDER BY ts DESC,seq DESC",
		"CREATE TABLE IF NOT EXISTS x(seq INTEGER PRIMARY KEY AUTOINCREMENT,ts INTEGER NOT NULL,audio BLOB)": "CREATE TABLE IF NOT EXISTS x(seq BIGSERIAL PRIMARY KEY,ts BIGINT NOT NULL,audio BYTEA)",
	}
	for in, want := range cases {
		if got := postgresQuery(in); got != want {
			t.Fatalf("query: %s\ngot: %s\nwant:%s", in, got, want)
		}
	}
	args := []any{true, false, "fixture", nil}
	_, newArgs := portableQuery(true, "SELECT ?,?,?,?", args)
	if newArgs[0] != int64(1) || newArgs[1] != int64(0) || args[0] != true || newArgs[2] != "fixture" || newArgs[3] != nil {
		t.Fatal("numeric flag binding")
	}
}

func TestDatabaseOptionsAndGuard(t *testing.T) {
	t.Setenv("DATABASE_PROVIDER", "postgresql")
	t.Setenv("DATABASE_SCHEMA", "connect_api_go")
	t.Setenv("DATABASE_CONNECTION_URI", "postgresql://fixture:opaque@localhost/db?schema=public&sslmode=require")
	o, e := databaseOptionsFromEnvironment()
	if e != nil {
		t.Fatal(e)
	}
	uri, e := postgresURI(o)
	if e != nil || !strings.Contains(uri, "search_path=connect_api_go") || strings.Contains(uri, "schema=public") {
		t.Fatal("dedicated schema not configured")
	}
	t.Setenv("DATABASE_CONNECTION_URI", "postgresql://fixture:opaque@localhost/db?search_path=public")
	if _, e = databaseOptionsFromEnvironment(); e == nil {
		t.Fatal("schema override accepted")
	}
	t.Setenv("DATABASE_PROVIDER", "oracle")
	if _, e = databaseOptionsFromEnvironment(); e == nil {
		t.Fatal("unsupported backend silently accepted")
	}
	dir := t.TempDir()
	local, e := OpenStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	local.Close()
	if _, e = markerFor(dir, true); e == nil {
		t.Fatal("old SQLite could be silently detached")
	}
	fresh := t.TempDir()
	if e = writeBackendMarker(fresh, uuid.NewString()); e != nil {
		t.Fatal(e)
	}
	if _, e = OpenStore(fresh); e == nil {
		t.Fatal("PostgreSQL storage silently fell back to SQLite")
	}
}

func pgFixture(t *testing.T) (databaseOptions, string) {
	t.Helper()
	uri := os.Getenv("CONNECT_TEST_POSTGRES_URI")
	if uri == "" {
		t.Skip("set CONNECT_TEST_POSTGRES_URI to a disposable PostgreSQL test database")
	}
	schema := "connect_fixture_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	o := databaseOptions{provider: "postgresql", uri: uri, schema: schema}
	t.Cleanup(func() {
		db, e := sql.Open("postgres", uri)
		if e != nil {
			t.Error("fixture cleanup connection failed")
			return
		}
		defer db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, e = db.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+pq.QuoteIdentifier(schema)+" CASCADE"); e != nil {
			t.Error("fixture schema cleanup failed")
		}
	})
	return o, t.TempDir()
}

func TestPostgresMetadataIntegration(t *testing.T) {
	o, dir := pgFixture(t)
	t.Setenv("DATABASE_PROVIDER", o.provider)
	t.Setenv("DATABASE_CONNECTION_URI", o.uri)
	t.Setenv("DATABASE_SCHEMA", o.schema)
	newServer := func() *Server {
		s, e := NewServer(dir, adminKey, "", func(i Instance, emit func(Event)) (Engine, error) { return &fakeEngine{state: "open", emit: emit}, nil }, nil)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := newServer()
	t.Cleanup(func() {
		if s != nil {
			s.Close()
		}
	})
	want(t, s, "GET", "/health", "", "", 200)
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"one","token":"duplicate"}`, 409)
	want(t, s, "GET", "/instance/connectionState/two", "one-token", "", 401)
	want(t, s, "POST", "/message/sendText/one", "one-token", `{"number":"123456789","text":"olá"}`, 201)
	want(t, s, "POST", "/chat/findMessages/one", "one-token", `{}`, 200)
	want(t, s, "POST", "/chat/findChats/one", "one-token", `{}`, 200)
	b := want(t, s, "POST", "/chat/findStatusMessage/one", "one-token", `{"where":{"id":"fake-message-id","remoteJid":"123456789@s.whatsapp.net"}}`, 200)
	if !bytes.Contains(b, []byte("SERVER_ACK")) {
		t.Fatal("ack missing")
	}
	i, e := s.store.Get("one")
	if e != nil {
		t.Fatal(e)
	}
	status := Message{Key: Object{"id": "status-id", "remoteJid": "status@broadcast", "fromMe": true}, Message: json.RawMessage(`{"conversation":"fixture"}`), Timestamp: 1700000000, MessageType: "conversation"}
	if e = s.store.SaveMessage(i.ID, status); e != nil {
		t.Fatal(e)
	}
	if e = s.store.SaveMessage(i.ID, status); e != nil {
		t.Fatal(e)
	}
	if e = s.store.StatusView(i.ID, "status-id", "viewer", 1700000001); e != nil {
		t.Fatal(e)
	}
	if e = s.store.StatusView(i.ID, "status-id", "viewer", 1700000000); e != nil {
		t.Fatal(e)
	}
	var ts, n int64
	if e = s.store.db.QueryRow("SELECT ts FROM status_views WHERE instance_id=? AND status_id=?", i.ID, "status-id").Scan(&ts); e != nil || ts != 1700000001 {
		t.Fatalf("monotonic view: %v %d", e, ts)
	}
	if e = s.store.db.QueryRow("SELECT count(*) FROM messages WHERE instance_id=? AND json_extract(body,'$.key.fromMe')=1", i.ID).Scan(&n); e != nil || n != 2 {
		t.Fatalf("status JSON query: %v %d", e, n)
	}
	if _, e = os.Stat(filepath.Join(dir, "connect.db")); !os.IsNotExist(e) {
		t.Fatal("unexpected SQLite metadata")
	}
	marker, e := os.ReadFile(filepath.Join(dir, backendMarker))
	if e != nil || len(marker) == 0 {
		t.Fatal("marker missing")
	}
	if other, e := openStoreWithOptions(t.TempDir(), o); e == nil {
		other.Close()
		t.Fatal("second backend owner accepted")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	otherDir := t.TempDir()
	if e = os.WriteFile(filepath.Join(otherDir, backendMarker), marker, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(otherDir, "token.key"), bytes.Repeat([]byte{1}, 32), 0600); e != nil {
		t.Fatal(e)
	}
	if other, e := openStoreWithOptions(otherDir, o); e == nil {
		other.Close()
		t.Fatal("wrong encryption key accepted")
	}
	s = newServer()
	b = want(t, s, "GET", "/instance/fetchInstances", "one-token", "", 200)
	if !bytes.Contains(b, []byte("one-token")) || bytes.Contains(b, []byte("two-token")) {
		t.Fatal("reopened token/scope mismatch")
	}
	want(t, s, "POST", "/chat/findMessages/one", "one-token", `{}`, 200)
	want(t, s, "DELETE", "/instance/delete/one", "one-token", "", 200)
	if e = s.store.db.QueryRow("SELECT count(*) FROM messages WHERE instance_id=?", i.ID).Scan(&n); e != nil || n != 0 {
		t.Fatal("cascade delete missing")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s = nil
}

// Existing contract tests can be rerun against a disposable PostgreSQL DB.
// Reopen of the same directory uses exactly the same isolated schema.
func newContractTestServer(t *testing.T, dir, key, serverURL string, factory Factory, network *Network) (*Server, error) {
	if root := os.Getenv("CONNECT_TEST_MYSQL_ALL"); root != "" {
		h := sha256.Sum256([]byte(dir))
		name := "contract_" + hex.EncodeToString(h[:16])
		o := createMySQLFixture(t, root, name)
		t.Setenv("DATABASE_PROVIDER", "mysql")
		t.Setenv("DATABASE_CONNECTION_URI", o.uri)
		t.Setenv("DATABASE_SCHEMA", o.schema)
		return NewServer(dir, key, serverURL, factory, network)
	}
	uri := os.Getenv("CONNECT_TEST_POSTGRES_ALL")
	if uri == "" {
		return NewServer(dir, key, serverURL, factory, network)
	}
	h := sha256.Sum256([]byte(dir))
	schema := "contract_" + hex.EncodeToString(h[:16])
	t.Setenv("DATABASE_PROVIDER", "postgresql")
	t.Setenv("DATABASE_CONNECTION_URI", uri)
	t.Setenv("DATABASE_SCHEMA", schema)
	t.Cleanup(func() {
		db, e := sql.Open("postgres", uri)
		if e != nil {
			t.Error("contract fixture cleanup connection failed")
			return
		}
		defer db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, e = db.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+pq.QuoteIdentifier(schema)+" CASCADE"); e != nil {
			t.Error("contract fixture schema cleanup failed")
		}
	})
	return NewServer(dir, key, serverURL, factory, network)
}

func TestPostgresLostOwnership(t *testing.T) {
	o, dir := pgFixture(t)
	t.Setenv("DATABASE_PROVIDER", o.provider)
	t.Setenv("DATABASE_CONNECTION_URI", o.uri)
	t.Setenv("DATABASE_SCHEMA", o.schema)
	s, e := NewServer(dir, adminKey, "", func(i Instance, emit func(Event)) (Engine, error) { return &fakeEngine{state: "open", emit: emit}, nil }, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	var pid int
	if e = s.store.db.QueryRow("SELECT pg_backend_pid()").Scan(&pid); e != nil {
		t.Fatal(e)
	}
	admin, e := sql.Open("postgres", o.uri)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	var killed bool
	if e = admin.QueryRow("SELECT pg_terminate_backend($1)", pid).Scan(&killed); e != nil || !killed {
		t.Fatal("could not stop isolated fixture connection")
	}
	select {
	case <-s.DatabaseLost():
	case <-time.After(15 * time.Second):
		t.Fatal("lost ownership not detected")
	}
	want(t, s, "GET", "/health", "", "", 503)
	if e = s.store.db.Ping(); e == nil {
		t.Fatal("application silently reconnected")
	}
}
