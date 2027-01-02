package connect

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lib/pq"
	"go.mau.fi/whatsmeow/store"
)

type pgAuthFixture struct {
	t       *testing.T
	o       databaseOptions
	dir     string
	current *Server
	schema  string
}

func newPGAuthFixture(t *testing.T) *pgAuthFixture {
	o, dir := pgFixture(t)
	t.Setenv("DATABASE_PROVIDER", o.provider)
	t.Setenv("DATABASE_CONNECTION_URI", o.uri)
	t.Setenv("DATABASE_SCHEMA", o.schema)
	t.Setenv("WHATSAPP_SESSION_PROVIDER", "postgresql")
	f := &pgAuthFixture{t: t, o: o, dir: dir}
	t.Cleanup(func() {
		f.close()
		if f.schema == "" {
			return
		}
		db, e := sql.Open("postgres", o.uri)
		if e != nil {
			t.Error(e)
			return
		}
		defer db.Close()
		// Drop ONLY the disposable fixture's one auth schema; never used
		// in application instance deletion.
		if _, e = db.Exec("DROP SCHEMA IF EXISTS " + pq.QuoteIdentifier(f.schema) + " CASCADE"); e != nil {
			t.Error(e)
		}
	})
	return f
}
func (f *pgAuthFixture) open() *Server {
	s, e := NewServer(f.dir, adminKey, "", nil, nil)
	if e != nil {
		f.t.Fatal(e)
	}
	f.current = s
	if f.schema != "" && f.schema != s.store.pgSessions.schemaName {
		f.t.Fatal("auth schema changed at reopen")
	}
	f.schema = s.store.pgSessions.schemaName
	return s
}
func (f *pgAuthFixture) close() {
	if f.current != nil {
		if e := f.current.Close(); e != nil {
			f.t.Error(e)
		}
		f.current = nil
	}
}
func (f *pgAuthFixture) instance(name string) (Instance, *WA) {
	s := f.current
	i, e := s.store.Get(name)
	if e != nil {
		f.t.Fatal(e)
	}
	engine, e := s.engine(i)
	if e != nil {
		f.t.Fatal(e)
	}
	return i, engine.(*WA)
}
func boundSynthetic(t *testing.T, w *WA, synthetic nodeSessionSnapshot) *store.Device {
	t.Helper()
	d, e := sessionDeviceFromSnapshot(w.db, synthetic.Device)
	if e != nil {
		t.Fatal(e)
	}
	// Synthetic pairing travels through the same guarded DeviceContainer
	// as the real SDK PairSuccess Save; no WhatsApp network.
	d.Container = w.pgSession
	return d
}
func saveSynthetic(t *testing.T, d *store.Device, synthetic nodeSessionSnapshot) {
	t.Helper()
	if e := d.Save(context.Background()); e != nil {
		t.Fatal("synthetic device save", e)
	}
	if !d.Initialized {
		t.Fatal("SDK device not initialized")
	}
	if e := d.Sessions.PutSession(context.Background(), synthetic.Sessions[0].Addr, synthetic.Sessions[0].Session); e != nil {
		t.Fatal("Signal fixture save", e)
	}
}
func TestPostgresNativeAuthSessionIsolationAndReopen(t *testing.T) {
	f := newPGAuthFixture(t)
	s := f.open()
	ctx := context.Background()
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	one, waOne := f.instance("one")
	two, waTwo := f.instance("two")
	p := s.store.pgSessions
	if waOne.db != waTwo.db || waOne.db != p.container {
		t.Fatal("not one shared auth container")
	}
	if waOne.client.Store.Container != waOne.pgSession || waTwo.client.Store.Container != waTwo.pgSession {
		t.Fatal("SDK auth guard not attached")
	}
	var binds int
	if e := s.store.db.QueryRow("SELECT count(*) FROM " + p.table() + " WHERE device_jid IS NULL").Scan(&binds); e != nil || binds != 2 {
		t.Fatal("expected two unpaired bindings")
	}
	var version, compat int
	if e := s.store.db.QueryRow("SELECT version,compat FROM "+pq.QuoteIdentifier(f.schema)+".whatsmeow_version").Scan(&version, &compat); e != nil || version <= 0 || compat <= 0 {
		t.Fatal("SDK shared version table missing")
	}
	if _, e := os.Stat(filepath.Join(f.dir, "sessions")); !os.IsNotExist(e) {
		t.Fatal("Docker PG created local auth directory")
	}
	if _, e := os.Stat(filepath.Join(f.dir, "connect.db")); !os.IsNotExist(e) {
		t.Fatal("Docker PG created local metadata SQLite")
	}
	if _, _, e := p.open(one); e == nil {
		t.Fatal("concurrent auth attach allowed")
	}
	syntheticOne := syntheticSessionEnvelope(t).Snapshot
	syntheticTwo := syntheticSessionEnvelope(t).Snapshot
	// Same phone, different full device JID: not a phone-based mapping.
	syntheticTwo.Device.MeJID = "550000000001:4@s.whatsapp.net"
	syntheticTwo.Device.MeLID = "123000000001:4@lid"
	d1 := boundSynthetic(t, waOne, syntheticOne)
	saveSynthetic(t, d1, syntheticOne)
	if d1.Container != waOne.pgSession {
		t.Fatal("SDK rewrote auth ownership guard")
	}
	duplicate := syntheticSessionEnvelope(t).Snapshot
	duplicate.Device.MeJID = syntheticOne.Device.MeJID
	duplicate.Device.MeLID = syntheticOne.Device.MeLID
	dDuplicate := boundSynthetic(t, waTwo, duplicate)
	if e := dDuplicate.Save(ctx); e == nil {
		t.Fatal("duplicate device binding accepted")
	}
	var missing sql.NullString
	if e := s.store.db.QueryRow("SELECT device_jid FROM "+p.table()+" WHERE instance_id=?", two.ID).Scan(&missing); e != nil || missing.Valid {
		t.Fatal("failed duplicate save committed binding")
	}
	d2 := boundSynthetic(t, waTwo, syntheticTwo)
	saveSynthetic(t, d2, syntheticTwo)
	if d2.Container != waTwo.pgSession {
		t.Fatal("SDK rewrote auth ownership guard")
	}
	if _, e := NewServer(f.dir, adminKey, "", nil, nil); e == nil {
		t.Fatal("metadata ownership lock bypassed")
	}
	if _, e := CreatePortableBackup(ctx, f.dir, &bytes.Buffer{}, []byte("fixture password")); e == nil {
		t.Fatal("incomplete portable backup allowed")
	}
	f.close()
	s = f.open()
	_, waOne = f.instance("one")
	_, waTwo = f.instance("two")
	for _, item := range []struct {
		w    *WA
		snap nodeSessionSnapshot
	}{{waOne, syntheticOne}, {waTwo, syntheticTwo}} {
		d := item.w.client.Store
		if d.ID == nil || d.ID.String() != item.snap.Device.MeJID || !bytes.Equal(d.NoiseKey.Priv[:], item.snap.Device.NoiseKey.PrivKey) || d.Container != item.w.pgSession {
			t.Fatal("auth identity regenerated or crossed tenants")
		}
		data, e := d.Sessions.GetSession(ctx, item.snap.Sessions[0].Addr)
		if e != nil || !bytes.Equal(data, item.snap.Sessions[0].Session) {
			t.Fatal("Signal session not preserved per device")
		}
	}
	// Instance deletion removes exactly one mapped device and its SDK FK
	// children; the shared tables and another account stay intact.
	want(t, s, "DELETE", "/instance/delete/two", adminKey, "", 200)
	var n int
	if e := s.store.db.QueryRow("SELECT count(*) FROM " + s.store.pgSessions.deviceTable()).Scan(&n); e != nil || n != 1 {
		t.Fatal("shared auth device deletion not scoped")
	}
	if e := s.store.db.QueryRow("SELECT count(*) FROM "+s.store.pgSessions.deviceTable()+" WHERE jid=?", syntheticOne.Device.MeJID).Scan(&n); e != nil || n != 1 {
		t.Fatal("other tenant's device deleted")
	}
	f.close()
	t.Setenv("WHATSAPP_SESSION_PROVIDER", "sqlite")
	if _, e := NewServer(f.dir, adminKey, "", nil, nil); e == nil {
		t.Fatal("PostgreSQL auth silently fell back to SQLite")
	}
	t.Setenv("WHATSAPP_SESSION_PROVIDER", "postgresql")
	db, e := sql.Open("postgres", f.o.uri)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("DELETE FROM "+pq.QuoteIdentifier(f.schema)+".whatsmeow_device WHERE jid=$1", syntheticOne.Device.MeJID); e != nil {
		t.Fatal("fixture-only device delete", e)
	}
	if _, e = NewServer(f.dir, adminKey, "", nil, nil); e == nil || !strings.Contains(e.Error(), "auth device") {
		t.Fatal("missing mapped auth device not refused", e)
	}
}
func TestPostgresAuthAtomicMappingAndConcurrentClaim(t *testing.T) {
	f := newPGAuthFixture(t)
	s := f.open()
	ctx := context.Background()
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	i1, w1 := f.instance("one")
	i2, w2 := f.instance("two")
	p := s.store.pgSessions
	a := syntheticSessionEnvelope(t).Snapshot
	b := syntheticSessionEnvelope(t).Snapshot
	bad := boundSynthetic(t, w1, a)
	bad.Account.AccountSignature = []byte{1} // violates SDK SQL length constraint
	if e := bad.Save(ctx); e == nil {
		t.Fatal("invalid SDK device unexpectedly saved")
	}
	var mapped sql.NullString
	if e := s.store.db.QueryRow("SELECT device_jid FROM "+p.table()+" WHERE instance_id=?", i1.ID).Scan(&mapped); e != nil || mapped.Valid {
		t.Fatal("device failure committed mapping")
	}
	b.Device.MeJID = a.Device.MeJID
	b.Device.MeLID = a.Device.MeLID
	d1, d2 := boundSynthetic(t, w1, a), boundSynthetic(t, w2, b)
	var wg sync.WaitGroup
	wg.Add(2)
	results := make(chan error, 2)
	go func() { defer wg.Done(); results <- d1.Save(ctx) }()
	go func() { defer wg.Done(); results <- d2.Save(ctx) }()
	wg.Wait()
	close(results)
	wins := 0
	for e := range results {
		if e == nil {
			wins++
		}
	}
	if wins != 1 {
		t.Fatal("concurrent duplicate device claim not exclusive", wins)
	}
	var count int
	if e := s.store.db.QueryRow("SELECT count(*) FROM " + p.table() + " WHERE device_jid IS NOT NULL").Scan(&count); e != nil || count != 1 {
		t.Fatal("non-atomic duplicate mapping")
	}
	var winner string
	if e := s.store.db.QueryRow("SELECT instance_id FROM "+p.table()+" WHERE device_jid=?", a.Device.MeJID).Scan(&winner); e != nil {
		t.Fatal(e)
	}
	var d *store.Device
	if winner == i1.ID {
		d = d1
	} else if winner == i2.ID {
		d = d2
	} else {
		t.Fatal("unknown winner")
	}
	// Simulate SDK Device.Delete after logout: atomically clear exact
	// binding and device, preserving other instance and shared tables.
	if e := d.Delete(ctx); e != nil {
		t.Fatal("atomic SDK logout", e)
	}
	if e := s.store.db.QueryRow("SELECT count(*) FROM " + p.deviceTable()).Scan(&count); e != nil || count != 0 {
		t.Fatal("logout left device")
	}
	if e := s.store.db.QueryRow("SELECT count(*) FROM " + p.table() + " WHERE device_jid IS NULL").Scan(&count); e != nil || count != 2 {
		t.Fatal("logout not atomic or removed unrelated binding")
	}
}
func TestPostgresAuthOrphanRefused(t *testing.T) {
	f := newPGAuthFixture(t)
	s := f.open()
	// Simulate damaged/incorrect backup with a device but no binding using
	// the raw shared SDK container exclusively inside the test fixture.
	synthetic := syntheticSessionEnvelope(t).Snapshot
	d, e := sessionDeviceFromSnapshot(s.store.pgSessions.container, synthetic.Device)
	if e != nil {
		t.Fatal(e)
	}
	if e = d.Save(context.Background()); e != nil {
		t.Fatal(e)
	}
	f.close()
	if _, e = NewServer(f.dir, adminKey, "", nil, nil); e == nil || !strings.Contains(e.Error(), "Unbound") {
		t.Fatal("orphan auth device not refused", e)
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
		t.Fatal("automatic SQLite session conversion allowed")
	}
	if _, e = os.Stat(filepath.Join(dir, pgSessionMarker)); !os.IsNotExist(e) {
		t.Fatal("created PostgreSQL auth marker over old system")
	}
}

func TestPostgresAuthMissingNativeTableRefused(t *testing.T) {
	f := newPGAuthFixture(t)
	s := f.open()
	create(t, s, "fixture", "fixture-token")
	f.close()
	db, e := sql.Open("postgres", f.o.uri)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("DROP TABLE " + pq.QuoteIdentifier(f.schema) + ".whatsmeow_sessions"); e != nil {
		t.Fatal("fixture table removal", e)
	}
	if _, e = NewServer(f.dir, adminKey, "", nil, nil); e == nil || !strings.Contains(e.Error(), "auth tables missing") {
		t.Fatal("missing native credential table silently rebuilt", e)
	}
}
