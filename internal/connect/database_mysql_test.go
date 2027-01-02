package connect

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
)

func TestMySQLDialect(t *testing.T) {
	recordDDL := mysqlTableDDL("CREATE TABLE IF NOT EXISTS integration_records(instance_id TEXT NOT NULL,record_kind TEXT NOT NULL,id TEXT NOT NULL,remote_id TEXT NOT NULL,record_name TEXT NOT NULL,cipher TEXT NOT NULL,PRIMARY KEY(instance_id,record_kind,id))")
	if !strings.Contains(recordDDL, "record_kind VARCHAR(191)") || !strings.Contains(recordDDL, "remote_id LONGTEXT") || !strings.Contains(recordDDL, "record_name LONGTEXT") {
		t.Fatal("integration record DDL incorrect")
	}

	// MySQL 8.4 JSON_UNQUOTE returns utf8mb4_bin while the application
	// connection uses utf8mb4_0900_bin. Explicitly reconcile before equality.
	filter := mysqlQuery("SELECT body FROM messages WHERE json_extract(body,'$.key.fromMe')=1")
	if filter != "SELECT body FROM messages WHERE (JSON_UNQUOTE(JSON_EXTRACT(body,'$.key.fromMe')) COLLATE utf8mb4_0900_bin)='true'" {
		t.Fatal(filter)
	}

	q := "SELECT key,call,rank,instance,'$.key.fromMe' FROM manager_settings WHERE key=?"
	if want := "SELECT `key`,`call`,`rank`,`instance`,'$.key.fromMe' FROM manager_settings WHERE `key`=?"; mysqlQuery(q) != want {
		t.Fatal(mysqlQuery(q))
	}
	ddl := mysqlTableDDL("CREATE TABLE IF NOT EXISTS messages(instance_id TEXT NOT NULL,id TEXT NOT NULL,remote_jid TEXT NOT NULL,ts INTEGER NOT NULL,body TEXT NOT NULL,PRIMARY KEY(instance_id,id,remote_jid))")
	for _, s := range []string{"seq BIGINT AUTO_INCREMENT UNIQUE", "instance_id VARCHAR(191)", "body LONGTEXT", "ENGINE=InnoDB", "utf8mb4_0900_bin"} {
		if !strings.Contains(ddl, s) {
			t.Fatalf("missing %s: %s", s, ddl)
		}
	}
	ddl = mysqlTableDDL("CREATE TABLE IF NOT EXISTS sample(id TEXT PRIMARY KEY,body TEXT NOT NULL DEFAULT '',audio BLOB)")
	if !strings.Contains(ddl, "LONGTEXT NOT NULL DEFAULT ('')") || !strings.Contains(ddl, "audio LONGBLOB") {
		t.Fatal(ddl)
	}
	p, e := mysqlUpsertPlan("INSERT INTO status_views(instance_id,status_id,viewer,ts) VALUES(?,?,?,?) ON CONFLICT(instance_id,status_id,viewer) DO UPDATE SET ts=MAX(ts,excluded.ts)", []any{"a", "b", "c", int64(4)})
	if e != nil || p.insert != "INSERT INTO status_views(instance_id,status_id,viewer,ts) VALUES(?,?,?,?)" || p.lookup != "SELECT 1 FROM `status_views` WHERE `instance_id`=? AND `status_id`=? AND `viewer`=? FOR UPDATE" || p.update != "UPDATE `status_views` SET `ts`=GREATEST(`ts`,?) WHERE `instance_id`=? AND `status_id`=? AND `viewer`=?" || p.updateArgs[0] != int64(4) {
		t.Fatal("wrong conflict target plan")
	}
	if _, e = mysqlUpsertPlan("INSERT INTO test(id) VALUES(?) ON CONFLICT(other) DO UPDATE SET id=excluded.id", []any{1}); e == nil {
		t.Fatal("unknown conflict target accepted")
	}
	if mysqlDuplicate(&mysql.MySQLError{Number: 1452}) || mysqlDuplicate(&mysql.MySQLError{Number: 1406}) || !mysqlDuplicate(&mysql.MySQLError{Number: 1062}) {
		t.Fatal("ignored non-duplicate errors")
	}
}

func TestMySQLConfiguration(t *testing.T) {
	o, e := parseDatabaseOptions("mysql", "mysql://fixture:synthetic@localhost:3307/connect_fixture?tls=false", "")
	if e != nil || o.schema != "connect_fixture" {
		t.Fatal("valid configuration rejected")
	}
	cfg, name, e := mysqlConnection(o)
	if e != nil || name != "connect_fixture" || cfg.DBName != name || cfg.Addr != "localhost:3307" || cfg.TLSConfig != "false" || cfg.MultiStatements || cfg.ClientFoundRows || cfg.AllowAllFiles {
		t.Fatal("unsafe or incorrect MySQL options")
	}
	for _, v := range []string{"mysql://x:y@host/mysql", "mysql://x:y@host/db?tls=skip-verify", "mysql://x:y@host/db?multiStatements=true", "mysql://x:y@host/db?tls=true&tls=false", "mysql://x:y@host/db?allowAllFiles=true"} {
		if _, e = parseDatabaseOptions("mysql", v, ""); e == nil {
			t.Fatal("unsafe URI accepted")
		}
	}
	if _, e = parseDatabaseOptions("mysql", "mysql://fixture:opaque@localhost/db", "other"); e == nil {
		t.Fatal("database mismatch accepted")
	}
}

func mysqlFixture(t *testing.T) (databaseOptions, string) {
	t.Helper()
	root := os.Getenv("CONNECT_TEST_MYSQL_URI")
	if root == "" {
		t.Skip("set CONNECT_TEST_MYSQL_URI to disposable MySQL 8.4")
	}
	name := "connect_fixture_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	return createMySQLFixture(t, root, name), t.TempDir()
}
func createMySQLFixture(t *testing.T, root, name string) databaseOptions {
	t.Helper()
	if !strings.HasPrefix(name, "connect_fixture_") && !strings.HasPrefix(name, "contract_") {
		t.Fatal("invalid disposable fixture name")
	}
	cfg, _, e := mysqlConnection(databaseOptions{provider: "mysql", uri: root})
	if e != nil {
		t.Fatal("invalid disposable MySQL URI")
	}
	db, e := sql.Open("mysql", cfg.FormatDSN())
	if e != nil {
		t.Fatal("cannot open fixture database")
	}
	defer db.Close()
	if _, e = db.Exec("CREATE DATABASE IF NOT EXISTS " + mysqlQuoteID(name) + " CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin"); e != nil {
		t.Fatal("cannot initialize disposable MySQL database")
	}
	u, e := url.Parse(root)
	if e != nil {
		t.Fatal("invalid fixture URI")
	}
	u.Path = "/" + name
	t.Cleanup(func() {
		db, e := sql.Open("mysql", cfg.FormatDSN())
		if e != nil {
			t.Error("fixture cleanup connection failed")
			return
		}
		defer db.Close()
		if _, e = db.Exec("DROP DATABASE IF EXISTS " + mysqlQuoteID(name)); e != nil {
			t.Error("fixture cleanup failed")
		}
	})
	return databaseOptions{provider: "mysql", uri: u.String(), schema: name}
}
func TestMySQLMetadataIntegration(t *testing.T) {
	o, dir := mysqlFixture(t)
	t.Setenv("DATABASE_PROVIDER", "mysql")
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
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	want(t, s, "GET", "/health", "", "", 200)
	create(t, s, "one", "one-token")
	create(t, s, "One", "upper-token")
	want(t, s, "GET", "/instance/connectionState/One", "one-token", "", 401)
	want(t, s, "POST", "/message/sendText/one", "one-token", `{"number":"123456789","text":"fixture"}`, 201)
	want(t, s, "POST", "/chat/findMessages/one", "one-token", `{}`, 200)
	want(t, s, "POST", "/chat/findChats/one", "one-token", `{}`, 200)
	i, e := s.store.Get("one")
	if e != nil {
		t.Fatal(e)
	}
	// Long text and UTF-8 roundtrip; never truncate payload at TEXT's 64 KiB.
	value := strings.Repeat("Olá 世界", 20000)
	body, _ := json.Marshal(Object{"conversation": value})
	m := Message{Key: Object{"id": "status-fixture", "remoteJid": "status@broadcast", "fromMe": true}, Message: body, Timestamp: 1700000000, MessageType: "conversation"}
	if e = s.store.SaveMessage(i.ID, m); e != nil {
		t.Fatal(e)
	}
	if e = s.store.SaveMessage(i.ID, m); e != nil {
		t.Fatal(e)
	}
	got, e := s.store.Message(i.ID, "status-fixture", "status@broadcast")
	if e != nil || !bytes.Equal(got.Message, body) {
		t.Fatal("large body roundtrip failed")
	}
	var n int64
	if e = s.store.db.QueryRow("SELECT count(*) FROM messages WHERE instance_id=? AND json_extract(body,'$.key.fromMe')=1", i.ID).Scan(&n); e != nil || n != 2 {
		t.Fatalf("JSON filter failed: %v %d", e, n)
	}
	if e = s.store.StatusView(i.ID, "status-fixture", "viewer", 10); e != nil {
		t.Fatal(e)
	}
	if e = s.store.StatusView(i.ID, "status-fixture", "viewer", 9); e != nil {
		t.Fatal(e)
	}
	if e = s.store.db.QueryRow("SELECT ts FROM status_views WHERE instance_id=? AND status_id=?", i.ID, "status-fixture").Scan(&n); e != nil || n != 10 {
		t.Fatal("monotonic upsert failed")
	}
	// Exact unique-target conflict (different unique conversation_id) must
	// NOT update an unrelated jid the MySQL default ON DUPLICATE KEY would.
	q := "INSERT INTO chatwoot_conversations(instance_id,jid,conversation_id) VALUES(?,?,?) ON CONFLICT(instance_id,jid) DO UPDATE SET conversation_id=excluded.conversation_id"
	if _, e = s.store.db.Exec(q, i.ID, "jid-one", "conversation"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.store.db.Exec(q, i.ID, "jid-two", "conversation"); e == nil {
		t.Fatal("unrelated unique conflict was silently updated")
	}
	if _, e = s.store.db.Exec("INSERT OR IGNORE INTO message_updates(instance_id,key_id,remote_jid,status,ts) VALUES(?,?,?,?,?)", "missing", "key", "jid", "READ", 1); e == nil {
		t.Fatal("foreign key violation ignored")
	}
	res, e := s.store.db.Exec("INSERT OR IGNORE INTO message_updates(instance_id,key_id,remote_jid,status,ts) VALUES(?,?,?,?,?)", i.ID, "key", "jid", "READ", 1)
	if e != nil {
		t.Fatal(e)
	}
	if n, e = res.RowsAffected(); e != nil || n != 1 {
		t.Fatal("receipt insert not counted")
	}
	res, e = s.store.db.Exec("INSERT OR IGNORE INTO message_updates(instance_id,key_id,remote_jid,status,ts) VALUES(?,?,?,?,?)", i.ID, "key", "jid", "READ", 2)
	if e != nil {
		t.Fatal(e)
	}
	if n, e = res.RowsAffected(); e != nil || n != 0 {
		t.Fatal("duplicate receipt not coalesced")
	}
	if _, e = os.Stat(filepath.Join(dir, "connect.db")); !os.IsNotExist(e) {
		t.Fatal("unexpected SQLite metadata")
	}
	if other, e := openStoreWithOptions(t.TempDir(), o); e == nil {
		other.Close()
		t.Fatal("second owner admitted")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s = nil
	s = newServer()
	b := want(t, s, "GET", "/instance/fetchInstances", "one-token", "", 200)
	if !bytes.Contains(b, []byte("one-token")) || bytes.Contains(b, []byte("upper-token")) {
		t.Fatal("restart lost token isolation")
	}
	want(t, s, "DELETE", "/instance/delete/one", "one-token", "", 200)
	if e = s.store.db.QueryRow("SELECT count(*) FROM messages WHERE instance_id=?", i.ID).Scan(&n); e != nil || n != 0 {
		t.Fatal("cascade missing")
	}
}
func TestMySQLLostOwnership(t *testing.T) {
	o, dir := mysqlFixture(t)
	t.Setenv("DATABASE_PROVIDER", "mysql")
	t.Setenv("DATABASE_CONNECTION_URI", o.uri)
	t.Setenv("DATABASE_SCHEMA", o.schema)
	s, e := NewServer(dir, adminKey, "", func(i Instance, emit func(Event)) (Engine, error) { return &fakeEngine{state: "open", emit: emit}, nil }, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	var id int64
	if e = s.store.db.QueryRow("SELECT CONNECTION_ID()").Scan(&id); e != nil || id <= 0 {
		t.Fatal("missing fixture connection")
	}
	cfg, _, e := mysqlConnection(o)
	if e != nil {
		t.Fatal(e)
	}
	admin, e := sql.Open("mysql", cfg.FormatDSN())
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, e = admin.ExecContext(ctx, fmt.Sprintf("KILL CONNECTION %d", id)); e != nil {
		t.Fatal("failed to close fixture connection")
	}
	select {
	case <-s.DatabaseLost():
	case <-time.After(15 * time.Second):
		t.Fatal("lost ownership not detected")
	}
	want(t, s, "GET", "/health", "", "", 503)
	if e = s.store.db.Ping(); e == nil {
		t.Fatal("silent reconnect")
	}
}

func TestMySQLSourceScalarAndJSON(t *testing.T) {
	value, e := mysqlNodeValue("Message", "message", []byte(`{"big":9007199254740997,"flag":true}`))
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(value)
	if e != nil || !bytes.Contains(raw, []byte("9007199254740997")) {
		t.Fatal("JSON source precision lost")
	}
	for _, v := range []any{int64(1), uint64(1), []byte("1"), true} {
		if got, e := mysqlNodeValue("Instance", "enabled", v); e != nil || got != true {
			t.Fatal("source boolean lost")
		}
	}
	if _, e = mysqlNodeValue("Instance", "enabled", int64(3)); e == nil {
		t.Fatal("invalid source boolean coerced")
	}
	if mysqlQuery("DELETE FROM diagnostic_events WHERE seq IN (SELECT seq FROM diagnostic_events ORDER BY seq LIMIT 1000)") != "DELETE FROM diagnostic_events ORDER BY seq LIMIT 1000" {
		t.Fatal("bounded retention rewrite missing")
	}
}
