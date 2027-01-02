package connect

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lib/pq"
)

func TestPostgresNativeAuthSessionIsolationAndReopen(t *testing.T) {
	o, dir := pgFixture(t)
	t.Setenv("DATABASE_PROVIDER", o.provider)
	t.Setenv("DATABASE_CONNECTION_URI", o.uri)
	t.Setenv("DATABASE_SCHEMA", o.schema)
	t.Setenv("WHATSAPP_SESSION_PROVIDER", "postgresql")
	ctx := context.Background()
	var current *Server
	open := func() *Server {
		s, e := NewServer(dir, adminKey, "", nil, nil)
		if e != nil {
			t.Fatal(e)
		}
		current = s
		return s
	}
	var schemas []string
	t.Cleanup(func() {
		if current != nil {
			_ = current.Close()
		}
		db, e := sql.Open("postgres", o.uri)
		if e != nil {
			t.Error(e)
			return
		}
		defer db.Close()
		for _, schema := range schemas {
			if _, e = db.Exec("DROP SCHEMA IF EXISTS " + pq.QuoteIdentifier(schema) + " CASCADE"); e != nil {
				t.Error(e)
			}
		}
	})
	s := open()
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	one, e := s.store.Get("one")
	if e != nil {
		t.Fatal(e)
	}
	two, e := s.store.Get("two")
	if e != nil {
		t.Fatal(e)
	}
	p := s.store.pgSessions
	a, b := p.schema(one.ID), p.schema(two.ID)
	schemas = append(schemas, a, b)
	if a == b {
		t.Fatal("auth schema collision")
	}
	if _, e = os.Stat(filepath.Join(dir, "sessions")); !os.IsNotExist(e) {
		t.Fatal("Docker PG created local auth directory")
	}
	if _, e = os.Stat(filepath.Join(dir, "connect.db")); !os.IsNotExist(e) {
		t.Fatal("Docker PG created local metadata SQLite")
	}
	waOne := s.engines[one.ID].(*WA)
	waTwo := s.engines[two.ID].(*WA)
	synthetic := syntheticSessionEnvelope(t).Snapshot
	d, e := sessionDeviceFromSnapshot(waOne.db, synthetic.Device)
	if e != nil {
		t.Fatal(e)
	}
	if e = d.Save(ctx); e != nil {
		t.Fatal(e)
	}
	d, e = waOne.db.GetDevice(ctx, *d.ID)
	if e != nil || d == nil {
		t.Fatal("cannot reopen synthetic paired device")
	}
	if e = d.Sessions.PutSession(ctx, synthetic.Sessions[0].Addr, synthetic.Sessions[0].Session); e != nil {
		t.Fatal(e)
	}
	if e = waOne.pgSession.pin(d.ID.String()); e != nil {
		t.Fatal(e)
	}
	if n, e := waTwo.db.GetAllDevices(ctx); e != nil || len(n) != 0 {
		t.Fatal("cross-instance auth leakage")
	}
	if _, e = NewServer(dir, adminKey, "", nil, nil); e == nil {
		t.Fatal("metadata ownership lock bypassed")
	}
	if _, e = CreatePortableBackup(ctx, dir, &bytes.Buffer{}, []byte("fixture password")); e == nil {
		t.Fatal("incomplete portable backup permitted")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	current = nil
	s = open()
	one, e = s.store.Get("one")
	if e != nil {
		t.Fatal(e)
	}
	engine, e := s.engine(one)
	if e != nil {
		t.Fatal(e)
	}
	native := engine.(*WA)
	d, e = native.db.GetFirstDevice(ctx)
	if e != nil || d.ID == nil || d.ID.String() != synthetic.Device.MeJID || !bytes.Equal(d.NoiseKey.Priv[:], synthetic.Device.NoiseKey.PrivKey) {
		t.Fatal("auth identity was regenerated")
	}
	data, e := d.Sessions.GetSession(ctx, synthetic.Sessions[0].Addr)
	if e != nil || !bytes.Equal(data, synthetic.Sessions[0].Session) {
		t.Fatal("Signal session did not survive restart")
	}
	// Explicit delete removes only the second synthetic, unpaired schema.
	want(t, s, "DELETE", "/instance/delete/two", adminKey, "", 200)
	var exists bool
	if e = s.store.db.QueryRow("SELECT EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name=?)", b).Scan(&exists); e != nil || exists {
		t.Fatal("exact auth schema not removed")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	current = nil
	t.Setenv("WHATSAPP_SESSION_PROVIDER", "sqlite")
	if _, e = NewServer(dir, adminKey, "", nil, nil); e == nil {
		t.Fatal("PG installation silently fell back to SQLite")
	}
	t.Setenv("WHATSAPP_SESSION_PROVIDER", "postgresql")
	db, e := sql.Open("postgres", o.uri)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("DELETE FROM " + pq.QuoteIdentifier(a) + ".whatsmeow_device"); e != nil {
		t.Fatal("fixture-only device deletion", e)
	}
	if _, e = NewServer(dir, adminKey, "", nil, nil); e == nil || !strings.Contains(e.Error(), "auth device") {
		t.Fatal("missing pinned auth device not refused", e)
	}
}
func TestPostgresAuthExistingInstancesRequireMigration(t *testing.T) {
	o, dir := pgFixture(t)
	t.Setenv("DATABASE_PROVIDER", o.provider)
	t.Setenv("DATABASE_CONNECTION_URI", o.uri)
	t.Setenv("DATABASE_SCHEMA", o.schema)
	t.Setenv("WHATSAPP_SESSION_PROVIDER", "sqlite")
	s, e := NewServer(dir, adminKey, "", nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	create(t, s, "existing", "one-token")
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	t.Setenv("WHATSAPP_SESSION_PROVIDER", "postgresql")
	if _, e = NewServer(dir, adminKey, "", nil, nil); e == nil {
		t.Fatal("automatic existing SQLite session conversion allowed")
	}
	if _, e = os.Stat(filepath.Join(dir, pgSessionMarker)); !os.IsNotExist(e) {
		t.Fatal("created PostgreSQL session marker over old system")
	}
}
