package connect

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
)

const storageMigrationBlock = "storage-migration.pending"
const storageMigrationReceipt = "storage-migration.receipt.json"

type StorageMigrationOptions struct {
	SourceDir, TargetDir                    string
	SourceProvider, SourceURI, SourceSchema string
	TargetProvider, TargetURI, TargetSchema string
	ExpectedPlan                            string
}
type StorageMigrationReport struct {
	PlanSHA256                            string           `json:"planSha256"`
	SourceProvider                        string           `json:"sourceProvider"`
	TargetProvider                        string           `json:"targetProvider"`
	Rows                                  map[string]int64 `json:"rows"`
	Pending                               map[string]int64 `json:"pending"`
	SessionFiles                          int              `json:"sessionFiles"`
	SessionBytes                          int64            `json:"sessionBytes"`
	MetadataSHA256                        string           `json:"metadataSha256"`
	FileSHA256                            string           `json:"fileSha256"`
	Applied                               bool             `json:"applied"`
	SourceLegacyWithoutIntegrationRecords bool             `json:"sourceLegacyWithoutIntegrationRecords,omitempty"`
	SourceLegacyWithoutGraphMedia         bool             `json:"sourceLegacyWithoutGraphMedia,omitempty"`
	ActivationRequired                    bool             `json:"activationRequired"`
}

func refuseIncompleteStorage(dir string) error {
	if _, e := os.Lstat(filepath.Join(dir, storageMigrationBlock)); !os.IsNotExist(e) {
		return errors.New("storage migration not activated; inspect migration receipt before starting")
	}
	return nil
}
func existingStorageKey(dir string) ([]byte, error) {
	p := filepath.Join(dir, "token.key")
	st, e := os.Lstat(p)
	if e != nil || !st.Mode().IsRegular() || st.Size() != 32 {
		return nil, errors.New("original storage encryption key unavailable")
	}
	key, e := os.ReadFile(p)
	if e != nil || len(key) != 32 {
		return nil, errors.New("original storage encryption key unavailable")
	}
	return key, nil
}
func storageMigrationOpenSource(dir string, o databaseOptions, key []byte) (*portableDB, error) {
	marker, e := markerFor(dir, o.provider != "sqlite")
	if e != nil {
		return nil, e
	}
	if o.provider != "sqlite" {
		if marker == "" {
			return nil, errors.New("source external storage identity missing")
		}
		if o.provider == "postgresql" {
			db, _, e := openPostgres(dir, o, key, marker)
			return db, e
		}
		db, _, e := openMySQL(dir, o, key, marker)
		return db, e
	}
	path := filepath.Join(dir, "connect.db")
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() {
		return nil, errors.New("source SQLite database unavailable")
	}
	slash := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash, RawQuery: "mode=ro&_query_only=1&_busy_timeout=5000&_foreign_keys=on"}
	db, e := sql.Open("sqlite3", u.String())
	if e != nil {
		return nil, errors.New("cannot open read-only source database")
	}
	db.SetMaxOpenConns(1)
	return &portableDB{DB: db}, nil
}
func storageMigrationTx(ctx context.Context, db *portableDB) (*sql.Tx, error) {
	opt := &sql.TxOptions{ReadOnly: true}
	if db.postgres || db.mysql {
		opt.Isolation = sql.LevelRepeatableRead
	}
	tx, e := db.DB.BeginTx(ctx, opt)
	if e != nil {
		return nil, errors.New("cannot open read-only storage snapshot")
	}
	return tx, nil
}
func storageMigrationFileDigest(key []byte, list []storageMigrationFile) string {
	h := sha256.New()
	nodeHash(h, "key", []byte(databaseKeyFingerprint(key)))
	for _, f := range list {
		nodeHash(h, f.name, []byte(f.SHA256))
	}
	return hex.EncodeToString(h.Sum(nil))
}
func createMigrationFile(path string, data []byte) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return errors.New("cannot create protected migration file")
	}
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	x := f.Close()
	if e != nil || x != nil {
		return errors.New("cannot persist protected migration file")
	}
	// On POSIX ensure the directory entry (especially the startup blocker)
	// is durable before opening the target database. Windows Sync flushes
	// the file handle; directory FlushFileBuffers is not supported.
	if runtime.GOOS != "windows" {
		d, err := os.Open(filepath.Dir(path))
		if err != nil {
			return errors.New("cannot persist migration directory")
		}
		err = d.Sync()
		closeErr := d.Close()
		if err != nil || closeErr != nil {
			return errors.New("cannot persist migration directory")
		}
	}
	return nil
}
func storageTargetEmpty(dir string) error {
	entries, e := os.ReadDir(dir)
	if e != nil {
		return errors.New("target storage directory unavailable")
	}
	for _, entry := range entries {
		if entry.Name() != ".server.lock" {
			return errors.New("target storage directory must be empty")
		}
	}
	return nil
}
func storageMigrationRebaseSequences(ctx context.Context, tx *sql.Tx, provider string) error {
	if provider != "postgresql" {
		return nil
	}
	for _, pair := range [][2]string{{"diagnostic_events", "seq"}, {"messages", "seq"}, {"message_updates", "seq"}, {"outbox", "id"}} {
		table, col := pair[0], pair[1]
		query := "SELECT setval(pg_get_serial_sequence($1,$2), GREATEST(COALESCE(MAX(" + col + "),0),1), COALESCE(MAX(" + col + "),0)>0) FROM " + table
		var value int64
		if e := tx.QueryRowContext(ctx, query, table, col).Scan(&value); e != nil {
			return errors.New("cannot rebase target sequence: " + table)
		}
	}
	return nil
}

// Validate absolute disjoint directories. Callers acquire the existing process
// lock for the source and, for apply, the target before entering MigrateStorage.
// Paths are canonicalized by the command before locking and are rechecked here.
func StorageMigrationPaths(source, target string) (string, string, error) {
	if !filepath.IsAbs(source) || !filepath.IsAbs(target) {
		return "", "", errors.New("explicit absolute source and target storage directories required")
	}
	src, e := filepath.EvalSymlinks(filepath.Clean(source))
	if e != nil {
		return "", "", errors.New("source storage directory unavailable")
	}
	st, e := os.Stat(src)
	if e != nil || !st.IsDir() {
		return "", "", errors.New("source storage directory unavailable")
	}
	dst, e := filepath.EvalSymlinks(filepath.Clean(target))
	if os.IsNotExist(e) {
		parent, x := filepath.EvalSymlinks(filepath.Dir(filepath.Clean(target)))
		if x != nil {
			return "", "", errors.New("target parent directory unavailable")
		}
		dst = filepath.Join(parent, filepath.Base(target))
	} else if e != nil {
		return "", "", errors.New("target storage directory unavailable")
	}
	inside := func(a, b string) bool {
		rel, x := filepath.Rel(a, b)
		return x == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
	}
	if inside(src, dst) || inside(dst, src) {
		return "", "", errors.New("source and target storage directories must be disjoint")
	}
	if a, x := os.Stat(src); x == nil {
		if b, x := os.Stat(dst); x == nil && os.SameFile(a, b) {
			return "", "", errors.New("source and target storage directories are identical")
		}
	}
	return src, dst, nil
}

func MigrateStorage(ctx context.Context, o StorageMigrationOptions) (StorageMigrationReport, error) {
	r := StorageMigrationReport{}
	if e := refusePostgresSessionPortable(o.SourceDir); e != nil {
		return r, e
	}
	if e := refusePostgresSessionPortable(o.TargetDir); e != nil {
		return r, e
	}
	src, dst, e := StorageMigrationPaths(o.SourceDir, o.TargetDir)
	if e != nil {
		return r, e
	}
	source, e := parseDatabaseOptions(o.SourceProvider, o.SourceURI, o.SourceSchema)
	if e != nil {
		return r, e
	}
	target, e := parseDatabaseOptions(o.TargetProvider, o.TargetURI, o.TargetSchema)
	if e != nil {
		return r, e
	}
	r.SourceProvider, r.TargetProvider = source.provider, target.provider
	if e = refuseIncompleteStorage(src); e != nil {
		return r, e
	}
	key, e := existingStorageKey(src)
	if e != nil {
		return r, e
	}
	defer clear(key)
	db, e := storageMigrationOpenSource(src, source, key)
	if e != nil {
		return r, e
	}
	defer db.Close()
	snapshot, e := storageMigrationTx(ctx, db)
	if e != nil {
		return r, e
	}
	defer snapshot.Rollback()
	legacyGraphMedia, e := storageMigrationLegacyGraphMedia(ctx, snapshot, source.provider, source.schema)
	if e != nil {
		return r, e
	}
	r.SourceLegacyWithoutGraphMedia = legacyGraphMedia
	hasIntegration, e := storageMigrationHasTable(ctx, snapshot, source.provider, source.schema, "integration_records")
	if e != nil {
		return r, e
	}
	legacyIntegration := !hasIntegration
	r.SourceLegacyWithoutIntegrationRecords = legacyIntegration

	if e = storageMigrationCheckSchema(ctx, snapshot, source.provider, source.schema, legacyGraphMedia, legacyIntegration); e != nil {
		return r, e
	}
	r.Pending, e = storageMigrationPending(ctx, snapshot)
	if e != nil {
		return r, e
	}
	rows, e := storageMigrationVisit(ctx, snapshot, source.provider, nil, legacyGraphMedia, legacyIntegration)
	if e != nil {
		return r, e
	}
	r.Rows, r.MetadataSHA256 = rows.Counts, rows.SHA256
	files, e := storageMigrationFiles(src)
	if e != nil {
		return r, e
	}
	r.SessionFiles = len(files)
	for _, f := range files {
		r.SessionBytes += f.size
	}
	r.FileSHA256 = storageMigrationFileDigest(key, files)
	h := sha256.New()
	for _, part := range []string{"storage-plan/v1", src, dst, source.provider, source.schema, digest(source.uri), target.provider, target.schema, digest(target.uri), strconv.FormatBool(legacyGraphMedia), strconv.FormatBool(legacyIntegration), r.MetadataSHA256, r.FileSHA256} {
		nodeHash(h, "plan", []byte(part))
	}
	r.PlanSHA256 = hex.EncodeToString(h.Sum(nil))
	if o.ExpectedPlan == "" {
		return r, nil
	}
	if !eq(o.ExpectedPlan, r.PlanSHA256) {
		return r, errors.New("storage plan changed; repeat dry-run")
	}
	if len(r.Pending) != 0 {
		return r, errors.New("pending or uncertain work must be reconciled on source before migration")
	}
	if e = storageTargetEmpty(dst); e != nil {
		return r, e
	}
	// Once this exists the target cannot start until exact migration receipt
	// is verified and operator explicitly activates. On failure preserve it.
	if e = createMigrationFile(filepath.Join(dst, storageMigrationBlock), []byte(r.PlanSHA256+"\n")); e != nil {
		return r, e
	}
	if e = createMigrationFile(filepath.Join(dst, "token.key"), key); e != nil {
		return r, e
	}
	store, e := openStoreWithOptions(dst, target)
	if e != nil {
		return r, errors.New("cannot initialize dedicated target storage; preserve blocked target")
	}
	defer store.Close()
	tx, e := store.db.DB.BeginTx(ctx, nil)
	if e != nil {
		return r, errors.New("cannot start target storage transaction")
	}
	defer tx.Rollback()
	if e = storageMigrationCheckSchema(ctx, tx, target.provider, target.schema); e != nil {
		return r, e
	}
	empty, e := storageMigrationVisit(ctx, tx, target.provider, nil)
	if e != nil {
		return r, e
	}
	for _, n := range empty.Counts {
		if n != 0 {
			return r, errors.New("target metadata is not empty")
		}
	}
	copied, e := storageMigrationVisit(ctx, snapshot, source.provider, func(t storageMigrationTable, args []any) error {
		if _, x := tx.ExecContext(ctx, t.insertion(target.provider), args...); x != nil {
			return errors.New("cannot copy target table: " + t.name)
		}
		return nil
	}, legacyGraphMedia, legacyIntegration)
	if e != nil {
		return r, e
	}
	verified, e := storageMigrationVisit(ctx, tx, target.provider, nil)
	if e != nil {
		return r, e
	}
	if !eq(copied.SHA256, r.MetadataSHA256) || !eq(verified.SHA256, r.MetadataSHA256) || !reflect.DeepEqual(verified.Counts, r.Rows) {
		return r, errors.New("target metadata verification differs; target remains blocked")
	}
	if e = storageMigrationRebaseSequences(ctx, tx, target.provider); e != nil {
		return r, e
	}
	if e = storageMigrationCopyFiles(src, dst, files); e != nil {
		return r, e
	}
	targetFiles, e := storageMigrationFiles(dst)
	if e != nil || storageMigrationFileDigest(key, targetFiles) != r.FileSHA256 {
		return r, errors.New("target session manifest verification differs")
	}
	// Re-read every source session file before commit, refusing a changed
	// source even if a non-cooperating program ignored the process lock.
	lastFiles, e := storageMigrationFiles(src)
	lastKey, keyErr := existingStorageKey(src)
	sameKey := keyErr == nil && eq(databaseKeyFingerprint(lastKey), databaseKeyFingerprint(key))
	clear(lastKey)
	if e != nil || !sameKey || storageMigrationFileDigest(key, lastFiles) != r.FileSHA256 {
		return r, errors.New("source session manifest changed; target remains blocked")
	}
	if e = tx.Commit(); e != nil {
		return r, errors.New("target commit not confirmed; target remains blocked")
	}
	r.Applied, r.ActivationRequired = true, true
	raw, e := json.Marshal(r)
	if e != nil {
		return r, errors.New("cannot encode migration receipt")
	}
	if e = createMigrationFile(filepath.Join(dst, storageMigrationReceipt), raw); e != nil {
		return r, e
	}
	return r, nil
}

// Explicit cutover only after stopping/decommissioning the old installation.
// Recheck target metadata, key and copied files before unblocking startup.
func verifyStorageMigration(ctx context.Context, dir, provider, uri, schema, plan string) error {
	b, e := os.ReadFile(filepath.Join(dir, storageMigrationBlock))
	if e != nil || !eq(strings.TrimSpace(string(b)), plan) || !migrationDigest.MatchString(plan) {
		return errors.New("target migration plan not matched")
	}
	raw, e := os.ReadFile(filepath.Join(dir, storageMigrationReceipt))
	if e != nil {
		return errors.New("complete migration receipt missing")
	}
	var r StorageMigrationReport
	if e = json.Unmarshal(raw, &r); e != nil || !r.Applied || !r.ActivationRequired || !eq(r.PlanSHA256, plan) {
		return errors.New("invalid migration receipt")
	}
	o, e := parseDatabaseOptions(provider, uri, schema)
	if e != nil || o.provider != r.TargetProvider {
		return errors.New("target backend mismatch")
	}
	key, e := existingStorageKey(dir)
	if e != nil {
		return e
	}
	defer clear(key)
	db, e := storageMigrationOpenSource(dir, o, key)
	if e != nil {
		return e
	}
	defer db.Close()
	tx, e := storageMigrationTx(ctx, db)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = storageMigrationCheckSchema(ctx, tx, o.provider, o.schema); e != nil {
		return e
	}
	rows, e := storageMigrationVisit(ctx, tx, o.provider, nil)
	if e != nil || !eq(rows.SHA256, r.MetadataSHA256) || !reflect.DeepEqual(rows.Counts, r.Rows) {
		return errors.New("target metadata no longer matches receipt")
	}
	files, e := storageMigrationFiles(dir)
	if e != nil || !eq(storageMigrationFileDigest(key, files), r.FileSHA256) {
		return errors.New("target encryption key or sessions no longer match receipt")
	}
	return nil
}

func ActivateStorageMigration(ctx context.Context, dir, provider, uri, schema, plan string) error {
	if e := refusePostgresSessionPortable(dir); e != nil {
		return e
	}
	if e := verifyStorageMigration(ctx, dir, provider, uri, schema, plan); e != nil {
		return e
	}
	if e := os.Remove(filepath.Join(dir, storageMigrationBlock)); e != nil {
		return errors.New("cannot activate migrated storage")
	}
	return nil
}
