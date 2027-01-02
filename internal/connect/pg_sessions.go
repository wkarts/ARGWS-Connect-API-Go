package connect

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"
	"go.mau.fi/util/dbutil"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/store/sqlstore/upgrades"
	"go.mau.fi/whatsmeow/types"
)

// One authentication schema and shared SDK tables per deployment. The
// metadata DB exclusive lock and the auth schema lock are both held on
// non-reconnecting connections until the server closes.
const pgSessionMarker = "whatsapp-session-postgres.v2"
const obsoletePGSessionMarker = "whatsapp-session-postgres.v1"
const pgSessionTable = "whatsapp_session_bindings"

type pgSessionStore struct {
	db         *Store
	options    databaseOptions
	schemaName string
	conn       *sql.DB
	wrapped    *dbutil.Database
	container  *sqlstore.Container
	mu         sync.Mutex
	active     map[string]*pgSessionBinding
	deleting   map[string]bool
	closed     bool
}

func pgSessionsSelected() bool {
	p := strings.ToLower(strings.TrimSpace(os.Getenv("WHATSAPP_SESSION_PROVIDER")))
	return p == "postgresql" || p == "postgres"
}
func ValidatePortableBackupSupported(dir string) error { return refusePostgresSessionPortable(dir) }
func refusePostgresSessionPortable(dir string) error {
	if pgSessionsSelected() {
		return &ResponseError{409, "Sessões WhatsApp em PostgreSQL: o backup portátil legado não inclui autenticação. Use backup-stack.py do pacote Docker, com serviço parado (guia BACKUP.md)."}
	}
	for _, name := range []string{pgSessionMarker, obsoletePGSessionMarker} {
		if _, e := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(e) {
			return &ResponseError{409, "Instalação com sessões WhatsApp PostgreSQL: backup/migração portátil legado bloqueado; use backup-stack.py do pacote Docker."}
		}
	}
	return nil
}
func (p *pgSessionStore) table() string {
	return pq.QuoteIdentifier(p.options.schema) + "." + pgSessionTable
}
func (p *pgSessionStore) instances() string {
	return pq.QuoteIdentifier(p.options.schema) + ".instances"
}
func (p *pgSessionStore) deviceTable() string {
	return pq.QuoteIdentifier(p.schemaName) + ".whatsmeow_device"
}

func initPGSessionStore(dir string, s *Store) (*pgSessionStore, error) {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv("WHATSAPP_SESSION_PROVIDER")))
	if raw != "" && raw != "sqlite" && raw != "sqlite3" && raw != "postgresql" && raw != "postgres" {
		return nil, errors.New("invalid WhatsApp session provider")
	}
	if _, e := os.Lstat(filepath.Join(dir, obsoletePGSessionMarker)); !os.IsNotExist(e) {
		return nil, errors.New("Obsolete experimental PostgreSQL auth layout; explicit offline recovery required")
	}
	path := filepath.Join(dir, pgSessionMarker)
	markerExists := false
	var marker []byte
	if st, e := os.Lstat(path); e == nil {
		if !st.Mode().IsRegular() || st.Size() > 1024 {
			return nil, errors.New("invalid PostgreSQL WhatsApp session marker")
		}
		var x error
		marker, x = os.ReadFile(path)
		if x != nil {
			return nil, errors.New("session marker unreadable")
		}
		markerExists = true
	} else if !os.IsNotExist(e) {
		return nil, errors.New("session marker unavailable")
	}
	var tableExists bool
	if s.db.postgres {
		if e := s.db.QueryRow("SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema=current_schema() AND table_name=?)", pgSessionTable).Scan(&tableExists); e != nil {
			return nil, errors.New("cannot verify WhatsApp session registry")
		}
	}
	if !pgSessionsSelected() {
		if markerExists || tableExists {
			return nil, errors.New("Existing PostgreSQL WhatsApp sessions: refusing SQLite fallback")
		}
		return nil, nil
	}
	if !s.db.postgres {
		return nil, errors.New("PostgreSQL WhatsApp sessions require PostgreSQL metadata and exclusive database ownership")
	}
	opts, e := databaseOptionsFromEnvironment()
	if e != nil {
		return nil, e
	}
	var storeID string
	if e = s.db.QueryRow("SELECT id FROM store_identity WHERE singleton=1").Scan(&storeID); e != nil || storeID == "" {
		return nil, errors.New("cannot bind PostgreSQL session store to installation")
	}
	schema := "cag_wa_" + digest(opts.schema + "\x00" + storeID)[:48]
	expected := "postgresql-shared\n" + opts.schema + "\n" + storeID + "\n" + schema + "\n"
	if markerExists != tableExists || markerExists && string(marker) != expected {
		return nil, errors.New("PostgreSQL auth registry and local installation marker mismatch; restore consistent backup")
	}
	if entries, x := os.ReadDir(filepath.Join(dir, "sessions")); x == nil && len(entries) > 0 {
		return nil, errors.New("Existing local WhatsApp session files; explicit offline migration required")
	} else if x != nil && !os.IsNotExist(x) {
		return nil, errors.New("Cannot verify legacy session directory")
	}
	p := &pgSessionStore{db: s, options: opts, schemaName: schema, active: map[string]*pgSessionBinding{}, deleting: map[string]bool{}}
	if !markerExists {
		var n int
		if e = s.db.QueryRow("SELECT count(*) FROM instances").Scan(&n); e != nil || n != 0 {
			return nil, errors.New("Existing instances require explicit offline migration before switching WhatsApp session provider")
		}
		tx, e := s.db.Begin()
		if e != nil {
			return nil, errors.New("cannot initialize PostgreSQL session registry")
		}
		defer tx.Rollback()
		quoted := pq.QuoteIdentifier(schema)
		// Exactly one shared auth schema; never create/adopt a schema on
		// instance creation, never drop a table/schema on instance deletion.
		for _, q := range []string{
			"CREATE SCHEMA " + quoted,
			"CREATE TABLE " + quoted + ".connect_installation (installation_id TEXT PRIMARY KEY, metadata_schema TEXT NOT NULL)",
			// dbutil checks information_schema by unqualified name. Make
			// the SDK's empty version table explicitly local. The SDK
			// populates every version row and auth table itself.
			"CREATE TABLE " + quoted + ".whatsmeow_version (version INTEGER, compat INTEGER)",
			"CREATE TABLE " + pgSessionTable + " (instance_id TEXT PRIMARY KEY REFERENCES instances(id) ON DELETE CASCADE, device_jid TEXT UNIQUE)",
		} {
			if _, e = tx.Exec(q); e != nil {
				return nil, errors.New("cannot provision shared PostgreSQL auth schema and registry")
			}
		}
		if _, e = tx.Exec("INSERT INTO "+quoted+".connect_installation(installation_id,metadata_schema) VALUES(?,?)", storeID, opts.schema); e != nil {
			return nil, errors.New("cannot bind shared PostgreSQL auth schema")
		}
		if e = tx.Commit(); e != nil {
			return nil, errors.New("cannot persist shared PostgreSQL auth registry")
		}
	}
	if e = p.openShared(markerExists, storeID); e != nil {
		return nil, e
	}
	if e = p.verifyBindings(); e != nil {
		_ = p.close()
		return nil, e
	}
	if !markerExists {
		if e = createMigrationFile(path, []byte(expected)); e != nil {
			_ = p.close()
			return nil, errors.New("cannot persist PostgreSQL session marker; do not recreate registry")
		}
	}
	return p, nil
}

func (p *pgSessionStore) openShared(existing bool, storeID string) error {
	uri, e := postgresURI(p.options)
	if e != nil {
		return e
	}
	u, e := url.Parse(uri)
	if e != nil {
		return errors.New("session PostgreSQL connection configuration invalid")
	}
	q := u.Query()
	q.Set("search_path", p.schemaName)
	q.Set("application_name", "connect-api-go-whatsapp")
	u.RawQuery = q.Encode()
	connector, e := pq.NewConnector(u.String())
	if e != nil {
		return errors.New("session PostgreSQL connection configuration invalid")
	}
	db := sql.OpenDB(&onceConnector{Connector: connector})
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	success := false
	defer func() {
		if !success {
			_ = db.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var actual, id, meta string
	var locked bool
	if e = db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&actual); e != nil || actual != p.schemaName {
		return errors.New("shared PostgreSQL auth schema missing")
	}
	if e = db.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1,0))", "connect-api-go-auth:"+p.schemaName).Scan(&locked); e != nil || !locked {
		return errors.New("shared PostgreSQL WhatsApp auth already owned")
	}
	if e = db.QueryRowContext(ctx, "SELECT installation_id,metadata_schema FROM connect_installation").Scan(&id, &meta); e != nil || id != storeID || meta != p.options.schema {
		return errors.New("shared PostgreSQL auth schema ownership mismatch")
	}
	var versionColumns int
	if e = db.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='whatsmeow_version' AND column_name IN ('version','compat') AND data_type='integer'").Scan(&versionColumns); e != nil || versionColumns != 2 {
		return errors.New("isolated WhatsMeow version table invalid; refusing rebuild")
	}
	if existing {
		var present bool
		if e = db.QueryRowContext(ctx, "SELECT to_regclass('whatsmeow_device') IS NOT NULL").Scan(&present); e != nil || !present {
			return errors.New("PostgreSQL auth tables missing; refusing rebuild")
		}
		// An initialized schema's version table may never be empty.
		var n, valid int
		if e = db.QueryRowContext(ctx, "SELECT count(*),count(*) FILTER (WHERE version>0 AND compat>0 AND compat<=version) FROM whatsmeow_version").Scan(&n, &valid); e != nil || n != 1 || valid != 1 {
			return errors.New("PostgreSQL auth schema version missing; refusing rebuild")
		}
		// The initialized deployment's pinned native schema must be complete.
		// Never recreate missing Signal, identity, contact or retry stores.
		required := []string{"whatsmeow_device", "whatsmeow_identity_keys", "whatsmeow_pre_keys", "whatsmeow_sessions", "whatsmeow_sender_keys", "whatsmeow_app_state_sync_keys", "whatsmeow_app_state_version", "whatsmeow_app_state_mutation_macs", "whatsmeow_contacts", "whatsmeow_chat_settings", "whatsmeow_message_secrets", "whatsmeow_privacy_tokens", "whatsmeow_nct_salt", "whatsmeow_lid_map", "whatsmeow_event_buffer", "whatsmeow_retry_buffer"}
		if e = db.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name=ANY($1)", pq.Array(required)).Scan(&n); e != nil || n != len(required) {
			return errors.New("PostgreSQL auth tables missing; refusing rebuild")
		}

	}
	wrapped, e := dbutil.NewWithDB(db, "postgres")
	if e != nil {
		return errors.New("cannot configure PostgreSQL WhatsMeow dialect")
	}
	wrapped.VersionTable = "whatsmeow_version"
	wrapped.UpgradeTable = upgrades.Table
	c := sqlstore.NewWithWrappedDB(wrapped, nil)
	if e = c.Upgrade(ctx); e != nil {
		var pgErr *pq.Error
		if errors.As(e, &pgErr) {
			slog.Warn("WhatsMeow PostgreSQL schema upgrade refused", "stage", "upgrade", "sqlstate", string(pgErr.Code))
		} else {
			slog.Warn("WhatsMeow PostgreSQL schema upgrade refused", "stage", "upgrade")
		}
		return &ResponseError{502, "WhatsMeow PostgreSQL schema upgrade failed; verify isolated auth schema"}
	}
	p.conn = db
	p.wrapped = wrapped
	p.container = c
	success = true
	return nil
}
func (p *pgSessionStore) verifyBindings() error {
	// An unbound instance may only have an empty owner; existing bindings
	// must match exact full device JIDs. Orphans are never adopted.
	var n int
	query := "SELECT count(*) FROM " + p.instances() + " i LEFT JOIN " + p.table() + " b ON i.id=b.instance_id LEFT JOIN " + p.deviceTable() + " d ON d.jid=b.device_jid WHERE i.integration='WHATSAPP-WHATSMEOW' AND (b.instance_id IS NULL OR (b.device_jid IS NULL AND i.owner_jid<>'') OR (b.device_jid IS NOT NULL AND (d.jid IS NULL OR (i.owner_jid<>'' AND i.owner_jid<>b.device_jid))))"
	if e := p.db.db.QueryRow(query).Scan(&n); e != nil || n != 0 {
		return errors.New("Expected PostgreSQL auth device missing or changed; restore verified backup")
	}
	if e := p.db.db.QueryRow("SELECT count(*) FROM " + p.deviceTable() + " d LEFT JOIN " + p.table() + " b ON d.jid=b.device_jid WHERE b.instance_id IS NULL").Scan(&n); e != nil || n != 0 {
		return errors.New("Unbound PostgreSQL auth device found; explicit offline recovery required")
	}
	rows, e := p.db.db.Query("SELECT device_jid FROM " + p.table() + " WHERE device_jid IS NOT NULL")
	if e != nil {
		return errors.New("cannot verify bound PostgreSQL devices")
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if e = rows.Scan(&raw); e != nil {
			return errors.New("cannot verify bound PostgreSQL device")
		}
		if _, e = fullAuthJID(raw); e != nil {
			return e
		}
	}
	return rows.Err()
}
func fullAuthJID(raw string) (types.JID, error) {
	jid, e := types.ParseJID(raw)
	if e != nil || jid.User == "" || jid.Device == 0 || jid.String() != raw || (jid.Server != types.DefaultUserServer && jid.Server != types.HiddenUserServer) {
		return types.EmptyJID, errors.New("invalid full WhatsApp device identity")
	}
	return jid, nil
}
func (p *pgSessionStore) provision(tx *portableTx, i Instance) error {
	if p == nil || i.Integration != "WHATSAPP-WHATSMEOW" {
		return nil
	}
	_, e := tx.Exec("INSERT INTO "+p.table()+" (instance_id,device_jid) VALUES(?,NULL)", i.ID)
	return e
}
func (p *pgSessionStore) beginDelete(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.active[id] != nil || p.deleting[id] {
		return errors.New("Cannot delete active WhatsApp auth binding")
	}
	p.deleting[id] = true
	return nil
}
func (p *pgSessionStore) endDelete(id string) { p.mu.Lock(); delete(p.deleting, id); p.mu.Unlock() }
func (p *pgSessionStore) remove(tx *portableTx, id string) error {
	var mapped sql.NullString
	var owner string
	e := tx.QueryRow("SELECT b.device_jid,i.owner_jid FROM "+p.table()+" b JOIN "+p.instances()+" i ON i.id=b.instance_id WHERE b.instance_id=? FOR UPDATE", id).Scan(&mapped, &owner)
	if e != nil {
		return errors.New("auth binding missing; refusing deletion")
	}
	if !mapped.Valid {
		if owner != "" {
			return errors.New("auth binding missing; refusing deletion")
		}
		return nil
	}
	if _, e = fullAuthJID(mapped.String); e != nil || owner != "" && owner != mapped.String {
		return errors.New("auth binding mismatch; refusing deletion")
	}
	result, e := tx.Exec("DELETE FROM "+p.deviceTable()+" WHERE jid=?", mapped.String)
	if e != nil {
		return errors.New("cannot delete exact mapped auth device")
	}
	n, e := result.RowsAffected()
	if e != nil || n != 1 {
		return errors.New("expected auth device missing; refusing deletion")
	}
	return nil
}
func (p *pgSessionStore) close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.mu.Unlock()
	if p.container != nil {
		return p.container.Close()
	}
	return nil
}

type pgSessionBinding struct {
	storage  *pgSessionStore
	instance string
	mu       sync.Mutex
	released bool
}

func (p *pgSessionStore) open(i Instance) (*sqlstore.Container, *pgSessionBinding, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.active[i.ID] != nil || p.deleting[i.ID] {
		return nil, nil, errors.New("WhatsApp instance auth already attached or unavailable")
	}
	b := &pgSessionBinding{storage: p, instance: i.ID}
	p.active[i.ID] = b
	return p.container, b, nil
}
func (b *pgSessionBinding) release() {
	b.mu.Lock()
	b.released = true
	b.mu.Unlock()
	p := b.storage
	p.mu.Lock()
	if p.active[b.instance] == b {
		delete(p.active, b.instance)
	}
	p.mu.Unlock()
}
func (b *pgSessionBinding) readMapping(ctx context.Context, lock bool) (sql.NullString, string, error) {
	p := b.storage
	q := "SELECT b.device_jid,i.owner_jid FROM " + p.table() + " b JOIN " + p.instances() + " i ON i.id=b.instance_id WHERE b.instance_id=$1"
	if lock {
		q += " FOR UPDATE"
	}
	var jid sql.NullString
	var owner string
	if e := p.wrapped.QueryRow(ctx, q, b.instance).Scan(&jid, &owner); e != nil {
		return jid, "", errors.New("cannot verify PostgreSQL auth binding")
	}
	return jid, owner, nil
}
func (b *pgSessionBinding) device(ctx context.Context) (*waStore.Device, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.released {
		return nil, errors.New("auth binding released")
	}
	p := b.storage
	var d *waStore.Device
	e := p.wrapped.DoTxn(ctx, nil, func(ctx context.Context) error {
		mapped, owner, e := b.readMapping(ctx, true)
		if e != nil {
			return e
		}
		if !mapped.Valid {
			if owner != "" {
				return errors.New("expected PostgreSQL auth device missing")
			}
			// No credential rows are created until a successful pairing calls
			// the guarded DeviceContainer.PutDevice transaction below.
			d = p.container.NewDevice()
			return nil
		}
		jid, e := fullAuthJID(mapped.String)
		if e != nil || owner != "" && owner != mapped.String {
			return errors.New("PostgreSQL auth binding mismatch")
		}
		d, e = p.container.GetDevice(ctx, jid)
		if e != nil || d == nil || d.ID == nil || d.ID.String() != mapped.String {
			return errors.New("expected PostgreSQL auth device missing; refusing fresh login")
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	d.Container = b
	return d, nil
}

// DeviceContainer wrapper persists binding and SDK device atomically in the
// same PostgreSQL transaction. PairSuccess callback timing is not relied on.
var _ waStore.DeviceContainer = (*pgSessionBinding)(nil)

func (b *pgSessionBinding) PutDevice(ctx context.Context, d *waStore.Device) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.released || d == nil || d.ID == nil || d.Container != b {
		return errors.New("invalid or released PostgreSQL auth device")
	}
	if d.Account == nil || d.NoiseKey == nil || d.NoiseKey.Priv == nil || d.IdentityKey == nil || d.IdentityKey.Priv == nil || d.SignedPreKey == nil || d.SignedPreKey.Priv == nil || d.SignedPreKey.Signature == nil {
		return errors.New("incomplete PostgreSQL auth device material")
	}

	jid, e := fullAuthJID(d.ID.String())
	if e != nil {
		return e
	}
	raw := jid.String()
	p := b.storage
	initialized := d.Initialized
	e = p.wrapped.DoTxn(ctx, nil, func(ctx context.Context) error {
		mapped, owner, e := b.readMapping(ctx, true)
		if e != nil {
			return e
		}
		if mapped.Valid && mapped.String != raw || owner != "" && owner != raw {
			return errors.New("different auth device already bound to instance")
		}
		var present bool
		if e = p.wrapped.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM whatsmeow_device WHERE jid=$1)", raw).Scan(&present); e != nil {
			return errors.New("cannot verify exact auth device")
		}
		if mapped.Valid && !present {
			return errors.New("bound auth device missing; refusing recreation")
		}
		if !mapped.Valid {
			if present {
				return errors.New("auth device already exists; refusing orphan or another tenant's identity")
			}
			// UNIQUE(device_jid) guards concurrent claims, before SDK upsert.
			r, e := p.wrapped.Exec(ctx, "UPDATE "+p.table()+" SET device_jid=$1 WHERE instance_id=$2 AND device_jid IS NULL", raw, b.instance)
			if e != nil {
				return errors.New("auth identity already bound or registry update failed")
			}
			if n, x := r.RowsAffected(); x != nil || n != 1 {
				return errors.New("auth binding changed during pairing")
			}
		}
		// The SDK's initializeDevice mutates Device.Container to its raw
		// container. Use a shallow read-only shadow marked initialized during
		// the SQL save, then initialize the real device using the SDK's public
		// store constructor only after commit. The guard must never be bypassed.
		shadow := *d
		shadow.Initialized = true
		if e = p.container.PutDevice(ctx, &shadow); e != nil {
			return errors.New("cannot persist exact PostgreSQL auth device")
		}
		return nil
	})
	if e != nil {
		return e
	}
	if !initialized {
		d.SetAllStores(sqlstore.NewSQLStore(p.container, *d.ID))
		d.LIDs = p.container.LIDMap
		d.Initialized = true
	}
	return nil
}
func (b *pgSessionBinding) DeleteDevice(ctx context.Context, d *waStore.Device) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.released || d == nil || d.ID == nil || d.Container != b {
		return errors.New("invalid or released PostgreSQL auth device")
	}
	jid, e := fullAuthJID(d.ID.String())
	if e != nil {
		return e
	}
	raw := jid.String()
	p := b.storage
	return p.wrapped.DoTxn(ctx, nil, func(ctx context.Context) error {
		mapped, owner, e := b.readMapping(ctx, true)
		if e != nil {
			return e
		}
		if !mapped.Valid || mapped.String != raw || owner != "" && owner != raw {
			return errors.New("auth ownership mismatch; refusing logout")
		}
		var found string
		if e = p.wrapped.QueryRow(ctx, "SELECT jid FROM whatsmeow_device WHERE jid=$1 FOR UPDATE", raw).Scan(&found); e != nil || found != raw {
			return errors.New("expected auth device missing; refusing logout")
		}
		// SDK deletes only this device; its FK cascade cleans dependent rows.
		if e = p.container.DeleteDevice(ctx, d); e != nil {
			return errors.New("cannot delete exact auth device")
		}
		r, e := p.wrapped.Exec(ctx, "UPDATE "+p.table()+" SET device_jid=NULL WHERE instance_id=$1 AND device_jid=$2", b.instance, raw)
		if e != nil {
			return errors.New("cannot release auth device binding")
		}
		if n, x := r.RowsAffected(); x != nil || n != 1 {
			return errors.New("auth binding changed during logout")
		}

		if _, e = p.wrapped.Exec(ctx, "UPDATE "+p.instances()+" SET owner_jid='',profile_name='' WHERE id=$1", b.instance); e != nil {
			return errors.New("cannot release auth device identity")
		}
		return nil
	})
}
func (b *pgSessionBinding) verifyJID(jid string) error {
	if _, e := fullAuthJID(jid); e != nil {
		return e
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.released {
		return errors.New("auth binding released")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mapped, owner, e := b.readMapping(ctx, false)
	if e != nil || !mapped.Valid || mapped.String != jid || owner != "" && owner != jid {
		return errors.New("PostgreSQL auth identity not bound")
	}
	var present bool
	if e = b.storage.wrapped.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM whatsmeow_device WHERE jid=$1)", jid).Scan(&present); e != nil || !present {
		return errors.New("expected PostgreSQL auth device missing")
	}
	return nil
}
func (b *pgSessionBinding) verifyUnpaired() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.released {
		return errors.New("auth binding released")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mapped, owner, e := b.readMapping(ctx, false)
	if e != nil || mapped.Valid || owner != "" {
		return errors.New("Cannot confirm PostgreSQL session logout")
	}
	return nil
}
