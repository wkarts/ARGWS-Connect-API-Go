package connect

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Keep SQLite as the self-contained default. The optional PostgreSQL backend
// stores application metadata; WhatsMeow's separate per-instance auth database
// and the local token key intentionally remain in DATA_DIR.
type databaseOptions struct {
	provider, uri, schema string
}

func databaseOptionsFromEnvironment() (databaseOptions, error) {
	return parseDatabaseOptions(os.Getenv("DATABASE_PROVIDER"), os.Getenv("DATABASE_CONNECTION_URI"), os.Getenv("DATABASE_SCHEMA"))
}

func parseDatabaseOptions(provider, uri, schema string) (databaseOptions, error) {
	o := databaseOptions{provider: strings.ToLower(strings.TrimSpace(provider)), uri: uri, schema: schema}
	if o.provider == "" {
		o.provider = "sqlite"
	}
	switch o.provider {
	case "sqlite", "sqlite3":
		if o.uri != "" || o.schema != "" {
			return o, errors.New("SQLite uses DATA_DIR; remove remote database configuration")
		}
		o.provider = "sqlite"
	case "postgresql", "postgres":
		o.provider = "postgresql"
		if o.schema == "" {
			o.schema = "connect_api_go"
		}
		if _, e := postgresURI(o); e != nil {
			return o, e
		}
	case "mysql":
		_, name, e := mysqlConnection(o)
		if e != nil {
			return o, e
		}
		o.schema = name
	default:
		return o, errors.New("unsupported DATABASE_PROVIDER; use sqlite, postgresql or mysql")
	}
	return o, nil
}

var databaseSchema = regexp.MustCompile("^[a-z][a-z0-9_]{0,62}$")

func postgresURI(o databaseOptions) (string, error) {
	if !databaseSchema.MatchString(o.schema) || strings.HasPrefix(o.schema, "pg_") || o.schema == "public" || o.schema == "information_schema" {
		return "", errors.New("PostgreSQL requires a dedicated application schema")
	}
	u, e := url.Parse(o.uri)
	if e != nil || u == nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || u.User == nil || u.User.Username() == "" || u.Path == "" || u.Path == "/" || u.Fragment != "" {
		return "", errors.New("invalid PostgreSQL connection URI")
	}
	q := u.Query()
	// Prisma's schema parameter is not a PostgreSQL connection option. Never
	// point Go at a Node/Prisma public schema implicitly.
	if old := q.Get("schema"); old != "" && old != "public" && old != o.schema {
		return "", errors.New("PostgreSQL URI schema differs from DATABASE_SCHEMA")
	}
	q.Del("schema")
	if q.Has("search_path") || q.Has("options") || q.Has("service") {
		return "", errors.New("PostgreSQL schema/session overrides are not supported")
	}
	q.Set("search_path", o.schema)
	if !q.Has("connect_timeout") {
		q.Set("connect_timeout", "10")
	}
	if !q.Has("application_name") {
		q.Set("application_name", "connect-api-go")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// database/sql owns the transaction/rows lifetime and single connection.
// Refuse to silently reestablish a PostgreSQL connection after loss: the
// session-scoped advisory lock must not silently disappear while the process
// still owns WhatsMeow runtimes. A restart must revalidate exclusive ownership.
type onceConnector struct {
	driver.Connector
	used atomic.Bool
}

func (c *onceConnector) Connect(ctx context.Context) (driver.Conn, error) {
	if !c.used.CompareAndSwap(false, true) {
		return nil, errors.New("database connection lost; restart required")
	}
	return c.Connector.Connect(ctx)
}

// All SQL belongs to our static repository, never user-supplied query text.
// This small adapter rebinds placeholders outside literals and translates the
// explicitly enumerated SQLite expressions. It is not a general SQL parser.
func postgresQuery(q string) string {
	q = strings.ReplaceAll(q, "INTEGER PRIMARY KEY AUTOINCREMENT", "BIGSERIAL PRIMARY KEY")
	if strings.Contains(q, "CREATE TABLE IF NOT EXISTS") {
		q = strings.ReplaceAll(q, " INTEGER", " BIGINT")
		q = strings.ReplaceAll(q, " BLOB", " BYTEA")
		q = strings.ReplaceAll(q, "CREATE TABLE IF NOT EXISTS messages(instance_id", "CREATE TABLE IF NOT EXISTS messages(seq BIGSERIAL UNIQUE,instance_id")
	}
	if strings.HasPrefix(strings.TrimSpace(q), "INSERT OR IGNORE INTO ") {
		q = strings.Replace(q, "INSERT OR IGNORE INTO ", "INSERT INTO ", 1) + " ON CONFLICT DO NOTHING"
	}
	q = strings.ReplaceAll(q, "json_extract(body,'$.key.fromMe')=1", "(body::jsonb->'key'->>'fromMe')='true'")
	q = strings.ReplaceAll(q, "COALESCE(json_extract(body,'$.status'),'')<>'DELETED'", "COALESCE(body::jsonb->>'status','')<>'DELETED'")
	q = strings.ReplaceAll(q, "MAX(ts,excluded.ts)", "GREATEST(status_views.ts,excluded.ts)")
	q = strings.ReplaceAll(q, "ts DESC,rowid DESC", "ts DESC,seq DESC")
	var b strings.Builder
	var quote byte
	n := 0
	for i := 0; i < len(q); i++ {
		ch := q[i]
		switch {
		case quote != 0:
			b.WriteByte(ch)
			if ch == quote {
				if i+1 < len(q) && q[i+1] == quote {
					i++
					b.WriteByte(q[i])
				} else {
					quote = 0
				}
			}
		case ch == '\'' || ch == '"':
			quote = ch
			b.WriteByte(ch)
		case ch == '?':
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

type portableDB struct {
	*sql.DB
	postgres bool
	mysql    bool
}
type portableTx struct {
	*sql.Tx
	postgres bool
	mysql    bool
}

func portableQuery(pg bool, q string, args []any) (string, []any) {
	if !pg {
		return q, args
	}
	var result []any
	for i, a := range args {
		if v, ok := a.(bool); ok {
			if result == nil {
				result = append([]any(nil), args...)
			}
			if v {
				result[i] = int64(1)
			} else {
				result[i] = int64(0)
			}
		}
	}
	if result == nil {
		result = args
	}
	return postgresQuery(q), result
}

func (d *portableDB) Exec(q string, a ...any) (sql.Result, error) {
	if d.mysql {
		if !mysqlUpsert(q) {
			return mysqlExec(d.DB, q, a...)
		}
		tx, e := d.DB.Begin()
		if e != nil {
			return nil, e
		}
		defer tx.Rollback()
		r, e := mysqlExec(tx, q, a...)
		if e != nil {
			return nil, e
		}
		if e = tx.Commit(); e != nil {
			return nil, e
		}
		return r, nil
	}

	q, a = portableQuery(d.postgres, q, a)
	return d.DB.Exec(q, a...)
}
func (d *portableDB) Query(q string, a ...any) (*sql.Rows, error) {
	if d.mysql {
		q = mysqlQuery(q)
	} else {
		q, a = portableQuery(d.postgres, q, a)
	}
	return d.DB.Query(q, a...)
}
func (d *portableDB) QueryContext(ctx context.Context, q string, a ...any) (*sql.Rows, error) {
	if d.mysql {
		q = mysqlQuery(q)
	} else {
		q, a = portableQuery(d.postgres, q, a)
	}
	return d.DB.QueryContext(ctx, q, a...)
}
func (d *portableDB) QueryRow(q string, a ...any) *sql.Row {
	if d.mysql {
		q = mysqlQuery(q)
	} else {
		q, a = portableQuery(d.postgres, q, a)
	}
	return d.DB.QueryRow(q, a...)
}
func (d *portableDB) QueryRowContext(ctx context.Context, q string, a ...any) *sql.Row {
	if d.mysql {
		q = mysqlQuery(q)
	} else {
		q, a = portableQuery(d.postgres, q, a)
	}
	return d.DB.QueryRowContext(ctx, q, a...)
}
func (d *portableDB) Begin() (*portableTx, error) {
	t, e := d.DB.Begin()
	if e != nil {
		return nil, e
	}
	return &portableTx{Tx: t, postgres: d.postgres, mysql: d.mysql}, nil
}
func (t *portableTx) Exec(q string, a ...any) (sql.Result, error) {
	if t.mysql {
		return mysqlExec(t.Tx, q, a...)
	}
	q, a = portableQuery(t.postgres, q, a)
	return t.Tx.Exec(q, a...)
}
func (t *portableTx) Query(q string, a ...any) (*sql.Rows, error) {
	if t.mysql {
		q = mysqlQuery(q)
	} else {
		q, a = portableQuery(t.postgres, q, a)
	}
	return t.Tx.Query(q, a...)
}
func (t *portableTx) QueryRow(q string, a ...any) *sql.Row {
	if t.mysql {
		q = mysqlQuery(q)
	} else {
		q, a = portableQuery(t.postgres, q, a)
	}
	return t.Tx.QueryRow(q, a...)
}

const backendMarker = "database.backend"

// An existing local store is never silently replaced by an empty external
// one, nor can a PostgreSQL installation fall back to SQLite on failure.
func markerFor(dir string, pg bool) (string, error) {
	p, e := os.ReadFile(filepath.Join(dir, backendMarker))
	if e == nil {
		id := strings.TrimSpace(string(p))
		if !pg {
			return "", errors.New("DATA_DIR belongs to an external database installation; explicit migration required")
		}
		if _, e := uuid.Parse(id); e != nil {
			return "", errors.New("invalid database backend marker")
		}
		return id, nil
	}
	if !os.IsNotExist(e) {
		return "", errors.New("cannot read database backend marker")
	}
	if pg {
		for _, f := range []string{"connect.db", "connect.db-wal", "connect.db-shm"} {
			if _, e := os.Lstat(filepath.Join(dir, f)); !os.IsNotExist(e) {
				return "", errors.New("existing SQLite database; explicit migration required")
			}
		}
		if entries, e := os.ReadDir(filepath.Join(dir, "sessions")); e == nil && len(entries) > 0 {
			return "", errors.New("existing session directory; explicit migration required")
		} else if e != nil && !os.IsNotExist(e) {
			return "", errors.New("cannot inspect existing session directory")
		}
	}
	return "", nil
}

func writeBackendMarker(dir, id string) error {
	// The application owns DATA_DIR exclusively in production. Exclusive
	// create avoids overwriting ownership of another installation.
	f, e := os.OpenFile(filepath.Join(dir, backendMarker), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return errors.New("cannot record database backend identity")
	}
	_, e = f.WriteString(id + "\n")
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil || closeErr != nil {
		return errors.New("cannot persist database backend identity")
	}
	return nil
}

func databaseKeyFingerprint(key []byte) string {
	h := sha256.New()
	h.Write([]byte("connect-api-go/database-key/v1\x00"))
	h.Write(key)
	return hex.EncodeToString(h.Sum(nil))
}

// PostgreSQL's dedicated application schema and session lock prevent another
// process opening the same shared metadata while using different local auth
// material. The marker and key fingerprint prevent accidental empty stores,
// wrong database endpoints and unrecoverable token decryption.
func openPostgres(dir string, o databaseOptions, key []byte, marker string) (*portableDB, string, error) {
	uri, e := postgresURI(o)
	if e != nil {
		return nil, "", e
	}
	c, e := pq.NewConnector(uri)
	if e != nil {
		return nil, "", errors.New("invalid PostgreSQL configuration")
	}
	db := sql.OpenDB(&onceConnector{Connector: c})
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	success := false
	defer func() {
		if !success {
			db.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if e = db.PingContext(ctx); e != nil {
		return nil, "", errors.New("PostgreSQL connection failed")
	}
	var locked bool
	if e = db.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1,0))", "connect-api-go:"+o.schema).Scan(&locked); e != nil || !locked {
		return nil, "", errors.New("PostgreSQL backend already in use or lock unavailable")
	}
	if marker != "" {
		var present bool
		if e = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM information_schema.schemata WHERE schema_name=$1)", o.schema).Scan(&present); e != nil || !present {
			return nil, "", errors.New("PostgreSQL application schema missing; refusing to create replacement")
		}
	}
	if marker == "" {
		if _, e = db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+pq.QuoteIdentifier(o.schema)); e != nil {
			return nil, "", errors.New("PostgreSQL application schema unavailable")
		}
	}
	// search_path was supplied for the connection, including before schema
	// creation. Verify it resolved to the exact dedicated schema.
	var actual string
	if e = db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&actual); e != nil || actual != o.schema {
		return nil, "", errors.New("PostgreSQL application schema mismatch")
	}
	var existing bool
	if e = db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema=$1 AND table_name='store_identity')", o.schema).Scan(&existing); e != nil {
		return nil, "", errors.New("cannot verify PostgreSQL store identity")
	}
	fingerprint := databaseKeyFingerprint(key)
	var id, stored string
	if existing {
		if e = db.QueryRowContext(ctx, "SELECT id,key_fingerprint FROM store_identity WHERE singleton=1").Scan(&id, &stored); e != nil || marker == "" || marker != id || !eq(stored, fingerprint) {
			return nil, "", errors.New("PostgreSQL store identity or local encryption key mismatch; restore DATA_DIR backup")
		}
	} else {
		if marker != "" {
			return nil, "", errors.New("PostgreSQL store missing; refusing to initialize replacement database")
		}
		var count int
		if e = db.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema=$1", o.schema).Scan(&count); e != nil || count != 0 {
			return nil, "", errors.New("PostgreSQL schema is not empty; explicit migration required")
		}
		id = uuid.NewString()
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			return nil, "", errors.New("cannot initialize PostgreSQL store identity")
		}
		defer tx.Rollback()
		if _, e = tx.ExecContext(ctx, "CREATE TABLE store_identity(singleton INTEGER PRIMARY KEY CHECK(singleton=1), id TEXT NOT NULL, key_fingerprint TEXT NOT NULL)"); e == nil {
			_, e = tx.ExecContext(ctx, "INSERT INTO store_identity(singleton,id,key_fingerprint) VALUES(1,$1,$2)", id, fingerprint)
		}
		if e != nil {
			return nil, "", errors.New("cannot initialize PostgreSQL store identity")
		}
		if e = writeBackendMarker(dir, id); e != nil {
			return nil, "", e
		}
		if e = tx.Commit(); e != nil {
			return nil, "", errors.New("PostgreSQL store initialization uncertain; preserve marker and inspect backup")
		}
	}
	success = true
	return &portableDB{DB: db, postgres: true}, id, nil
}

// ValidateDatabaseConfiguration is shared by Windows configuration and runtime.
func ValidateDatabaseConfiguration(provider, uri, schema string) error {
	_, e := parseDatabaseOptions(provider, uri, schema)
	return e
}
func (d *portableDB) provider() string {
	if d.mysql {
		return "mysql"
	}
	if d.postgres {
		return "postgresql"
	}
	return "sqlite"
}
func probeDatabase(ctx context.Context) error {
	o, e := databaseOptionsFromEnvironment()
	if e != nil {
		return e
	}
	if o.provider == "sqlite" {
		return nil
	}
	if o.provider == "mysql" {
		cfg, _, e := mysqlConnection(o)
		if e != nil {
			return e
		}
		conn, e := mysql.NewConnector(cfg)
		if e != nil {
			return errors.New("invalid MySQL configuration")
		}
		db := sql.OpenDB(conn)
		defer db.Close()
		probe, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if e = db.PingContext(probe); e != nil {
			return errors.New("MySQL authentication or connection failed")
		}
		return nil
	}
	uri, e := postgresURI(o)
	if e != nil {
		return e
	}
	db, e := sql.Open("postgres", uri)
	if e != nil {
		return errors.New("PostgreSQL configuration invalid")
	}
	defer db.Close()
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Never initialize a schema, take ownership, or read application data.
	if e = db.PingContext(probe); e != nil {
		return errors.New("PostgreSQL authentication or connection failed")
	}
	return nil
}
