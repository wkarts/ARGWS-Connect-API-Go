package connect

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lib/pq"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
)

// The metadata DB's exclusive ownership lock remains authoritative. Each
// instance gets its own deterministic PostgreSQL schema and a second
// session-scoped lock, never a shared GetFirstDevice across instances.
const pgSessionMarker = "whatsapp-session-postgres.v1"
const pgSessionTable = "whatsapp_session_bindings"

type pgSessionStore struct {
	db      *Store
	options databaseOptions
}

func pgSessionsSelected() bool {
	p := strings.ToLower(strings.TrimSpace(os.Getenv("WHATSAPP_SESSION_PROVIDER")))
	return p == "postgresql" || p == "postgres"
}

// ValidatePortableBackupSupported is also called before the Manager pauses its service.
func ValidatePortableBackupSupported(dir string) error { return refusePostgresSessionPortable(dir) }
func refusePostgresSessionPortable(dir string) error {
	if pgSessionsSelected() {
		return &ResponseError{409, "Sessões WhatsApp em PostgreSQL: o backup portátil legado não inclui os schemas de autenticação. Use backup consistente de PostgreSQL e DATA_DIR com serviço parado."}
	}
	if _, e := os.Lstat(filepath.Join(dir, pgSessionMarker)); !os.IsNotExist(e) {
		return &ResponseError{409, "Instalação com sessões WhatsApp PostgreSQL: backup/migração portátil legado bloqueado."}
	}
	return nil
}
func (p *pgSessionStore) schema(instance string) string {
	return "cag_wa_" + digest(p.options.schema + "\x00" + instance)[:48]
}
func initPGSessionStore(dir string, s *Store) (*pgSessionStore, error) {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv("WHATSAPP_SESSION_PROVIDER")))
	if raw != "" && raw != "sqlite" && raw != "sqlite3" && raw != "postgresql" && raw != "postgres" {
		return nil, errors.New("invalid WhatsApp session provider")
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
	expected := "postgresql\n" + opts.schema + "\n" + storeID + "\n"
	if markerExists != tableExists || markerExists && string(marker) != expected {
		return nil, errors.New("PostgreSQL auth registry and local installation marker mismatch; restore consistent backup")
	}
	// No automatic SQLite -> PostgreSQL conversion. Even an old unpaired
	// auth DB may hold state. An existing installation must migrate explicitly.
	if entries, x := os.ReadDir(filepath.Join(dir, "sessions")); x == nil && len(entries) > 0 {
		return nil, errors.New("Existing local WhatsApp session files; explicit offline migration required")
	} else if x != nil && !os.IsNotExist(x) {
		return nil, errors.New("Cannot verify legacy session directory")
	}
	p := &pgSessionStore{db: s, options: opts}
	if !markerExists {
		var n int
		if e = s.db.QueryRow("SELECT count(*) FROM instances").Scan(&n); e != nil || n != 0 {
			return nil, errors.New("Existing instances require explicit offline migration before switching WhatsApp session provider")
		}
		if _, e = s.db.Exec("CREATE TABLE " + pgSessionTable + " (instance_id TEXT PRIMARY KEY REFERENCES instances(id) ON DELETE CASCADE, schema_name TEXT UNIQUE NOT NULL, state TEXT NOT NULL CHECK(state IN ('pending','ready')), device_pin TEXT NOT NULL DEFAULT '')"); e != nil {
			return nil, errors.New("cannot initialize PostgreSQL session registry")
		}
		if e = createMigrationFile(path, []byte(expected)); e != nil {
			return nil, errors.New("cannot persist PostgreSQL session marker; do not recreate the registry")
		}
	}
	if e = p.verifyBindings(); e != nil {
		return nil, e
	}
	return p, nil
}
func (p *pgSessionStore) verifyBindings() error {
	var invalid int
	if e := p.db.db.QueryRow("SELECT count(*) FROM instances i LEFT JOIN " + pgSessionTable + " b ON b.instance_id=i.id WHERE i.integration='WHATSAPP-WHATSMEOW' AND (b.instance_id IS NULL OR NOT EXISTS (SELECT 1 FROM information_schema.schemata q WHERE q.schema_name=b.schema_name) OR NOT EXISTS (SELECT 1 FROM information_schema.tables t WHERE t.table_schema=b.schema_name AND t.table_name='connect_session_binding') OR (b.state='ready' AND (NOT EXISTS (SELECT 1 FROM information_schema.tables t WHERE t.table_schema=b.schema_name AND t.table_name='whatsmeow_device') OR NOT EXISTS (SELECT 1 FROM information_schema.tables t WHERE t.table_schema=b.schema_name AND t.table_name='whatsmeow_version'))))").Scan(&invalid); e != nil || invalid != 0 {
		return errors.New("PostgreSQL WhatsApp session schema or binding missing; refusing to rebuild auth")
	}
	// Validate deterministic schema names before attempting any engine.
	rows, e := p.db.db.Query("SELECT b.instance_id,b.schema_name,b.state,b.device_pin,i.owner_jid FROM " + pgSessionTable + " b JOIN instances i ON i.id=b.instance_id")
	if e != nil {
		return errors.New("cannot verify session bindings")
	}
	type bindingRow struct{ i, schema, state, pin, owner string }
	var bindings []bindingRow
	for rows.Next() {
		var r bindingRow
		if e = rows.Scan(&r.i, &r.schema, &r.state, &r.pin, &r.owner); e != nil || r.schema != p.schema(r.i) {
			rows.Close()
			return errors.New("PostgreSQL WhatsApp session binding mismatch")
		}
		bindings = append(bindings, r)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return errors.New("cannot verify session bindings")
	}
	for _, r := range bindings {
		var bound string
		schema := pq.QuoteIdentifier(r.schema)
		if e = p.db.db.QueryRow("SELECT instance_id FROM " + schema + ".connect_session_binding").Scan(&bound); e != nil || bound != r.i {
			return errors.New("PostgreSQL auth schema ownership mismatch")
		}
		if r.state == "ready" {
			var n int
			var jid string
			if e = p.db.db.QueryRow("SELECT count(*),coalesce(min(jid),'') FROM "+schema+".whatsmeow_device").Scan(&n, &jid); e != nil || n > 1 || n == 0 && (r.pin != "" || r.owner != "") || n == 1 && (r.pin != "" && r.pin != digest(jid) || r.owner != "" && r.owner != jid) {
				return errors.New("Expected PostgreSQL auth device missing or changed; restore verified backup")
			}
		} else if r.state != "pending" || r.pin != "" || r.owner != "" {
			return errors.New("Unexpected PostgreSQL auth provisioning state")
		}
	}
	return nil
}
func (p *pgSessionStore) provision(tx *portableTx, i Instance) error {
	if p == nil || i.Integration != "WHATSAPP-WHATSMEOW" {
		return nil
	}
	schema := p.schema(i.ID)
	quoted := pq.QuoteIdentifier(schema)
	// New schema only, never adopt a pre-existing unrelated or orphan schema.
	if _, e := tx.Exec("CREATE SCHEMA " + quoted); e != nil {
		return errors.New("cannot provision isolated PostgreSQL auth schema")
	}
	if _, e := tx.Exec("CREATE TABLE " + quoted + ".connect_session_binding (instance_id TEXT PRIMARY KEY)"); e != nil {
		return errors.New("cannot provision auth binding")
	}
	if _, e := tx.Exec("INSERT INTO "+quoted+".connect_session_binding(instance_id) VALUES(?)", i.ID); e != nil {
		return errors.New("cannot bind auth schema")
	}
	_, e := tx.Exec("INSERT INTO "+pgSessionTable+" (instance_id,schema_name,state) VALUES(?,?,'pending')", i.ID, schema)
	return e
}
func (p *pgSessionStore) remove(tx *portableTx, id string) error {
	if p == nil {
		return nil
	}
	var schema string
	e := tx.QueryRow("SELECT schema_name FROM "+pgSessionTable+" WHERE instance_id=?", id).Scan(&schema)
	if errors.Is(e, sql.ErrNoRows) {
		return errors.New("auth binding missing; refusing deletion")
	}
	if e != nil || schema != p.schema(id) {
		return errors.New("invalid auth binding; refusing deletion")
	}
	var bound string
	if e = tx.QueryRow("SELECT instance_id FROM " + pq.QuoteIdentifier(schema) + ".connect_session_binding").Scan(&bound); e != nil || bound != id {
		return errors.New("auth schema ownership mismatch; refusing deletion")
	}
	if _, e = tx.Exec("DROP SCHEMA " + pq.QuoteIdentifier(schema) + " CASCADE"); e != nil {
		return errors.New("cannot remove exact instance auth schema")
	}
	return nil
}

type pgSessionBinding struct {
	storage    *pgSessionStore
	instance   string
	connection *sql.DB
}

func (p *pgSessionStore) open(i Instance) (*sqlstore.Container, *pgSessionBinding, error) {
	var schema, state string
	if e := p.db.db.QueryRow("SELECT schema_name,state FROM "+pgSessionTable+" WHERE instance_id=?", i.ID).Scan(&schema, &state); e != nil || schema != p.schema(i.ID) {
		return nil, nil, errors.New("PostgreSQL WhatsApp session binding not found")
	}
	uri, e := postgresURI(p.options)
	if e != nil {
		return nil, nil, e
	}
	u, e := url.Parse(uri)
	if e != nil {
		return nil, nil, errors.New("session PostgreSQL connection configuration invalid")
	}
	q := u.Query()
	q.Set("search_path", schema)
	q.Set("application_name", "connect-api-go-whatsapp")
	u.RawQuery = q.Encode()
	connector, e := pq.NewConnector(u.String())
	if e != nil {
		return nil, nil, errors.New("session PostgreSQL connection configuration invalid")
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
	var actual, bound string
	var locked bool
	if e = db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&actual); e != nil || actual != schema {
		return nil, nil, errors.New("PostgreSQL auth schema missing")
	}
	if e = db.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1,0))", "connect-api-go-auth:"+schema).Scan(&locked); e != nil || !locked {
		return nil, nil, errors.New("PostgreSQL WhatsApp session already owned")
	}
	if e = db.QueryRowContext(ctx, "SELECT instance_id FROM connect_session_binding").Scan(&bound); e != nil || bound != i.ID {
		return nil, nil, errors.New("PostgreSQL auth schema ownership mismatch")
	}
	if state == "ready" {
		var hasTables bool
		if e = db.QueryRowContext(ctx, "SELECT to_regclass('whatsmeow_version') IS NOT NULL AND to_regclass('whatsmeow_device') IS NOT NULL").Scan(&hasTables); e != nil || !hasTables {
			return nil, nil, errors.New("PostgreSQL auth tables missing; refusing rebuild")
		}
	} else if state != "pending" {
		return nil, nil, errors.New("unknown PostgreSQL auth binding state")
	}
	container := sqlstore.NewWithDB(db, "postgres", nil)
	if e = container.Upgrade(ctx); e != nil {
		return nil, nil, errors.New("WhatsMeow PostgreSQL schema upgrade failed")
	}
	devices, e := container.GetAllDevices(ctx)
	if e != nil || len(devices) > 1 || state == "pending" && len(devices) > 0 {
		return nil, nil, errors.New("Unexpected PostgreSQL auth devices; restore verified backup")
	}
	binding := &pgSessionBinding{storage: p, instance: i.ID, connection: db}
	if e = binding.validate(devices); e != nil {
		return nil, nil, e
	}
	if state == "pending" {
		if _, e = p.db.db.Exec("UPDATE "+pgSessionTable+" SET state='ready' WHERE instance_id=? AND state='pending'", i.ID); e != nil {
			return nil, nil, errors.New("cannot complete PostgreSQL auth provisioning")
		}
	}
	success = true
	return container, binding, nil
}
func (b *pgSessionBinding) validate(devices []*waStore.Device) error {
	if len(devices) > 1 {
		return errors.New("multiple auth devices in an isolated instance schema")
	}
	var pin, owner string
	if e := b.storage.db.db.QueryRow("SELECT b.device_pin,i.owner_jid FROM "+pgSessionTable+" b JOIN instances i ON i.id=b.instance_id WHERE b.instance_id=?", b.instance).Scan(&pin, &owner); e != nil {
		return errors.New("cannot verify expected PostgreSQL auth device")
	}
	if len(devices) == 0 {
		if pin != "" || owner != "" {
			return errors.New("Expected PostgreSQL auth device missing; refusing fresh login")
		}
		return nil
	}
	if devices[0].ID == nil {
		return errors.New("invalid PostgreSQL auth device")
	}
	jid := devices[0].ID.String()
	if pin != "" && pin != digest(jid) || owner != "" && owner != jid {
		return errors.New("PostgreSQL auth device changed; restore verified backup")
	}
	return b.pin(jid)
}
func (b *pgSessionBinding) pin(jid string) error {
	if jid == "" {
		return errors.New("cannot bind missing auth device")
	}
	fp := digest(jid)
	result, e := b.storage.db.db.Exec("UPDATE "+pgSessionTable+" SET device_pin=? WHERE instance_id=? AND (device_pin='' OR device_pin=?)", fp, b.instance, fp)
	if e != nil {
		return errors.New("cannot persist PostgreSQL auth device pin")
	}
	n, e := result.RowsAffected()
	if e != nil || n != 1 {
		return errors.New("PostgreSQL auth device pin mismatch")
	}
	return nil
}
func (b *pgSessionBinding) clearAfterLogout(container *sqlstore.Container) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	devices, e := container.GetAllDevices(ctx)
	if e != nil || len(devices) != 0 {
		return errors.New("Cannot confirm PostgreSQL session logout")
	}
	tx, e := b.storage.db.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("UPDATE "+pgSessionTable+" SET device_pin='' WHERE instance_id=?", b.instance); e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE instances SET owner_jid='',profile_name='' WHERE id=?", b.instance); e != nil {
		return e
	}
	return tx.Commit()
}
