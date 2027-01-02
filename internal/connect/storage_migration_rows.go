package connect

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// All identifiers originate in the static manifest, never from an operator.
func migrationQuote(provider, name string) string {
	if provider == "mysql" {
		return "`" + name + "`"
	}
	return "\"" + name + "\""
}
func (t storageMigrationTable) names(provider string) ([]string, []string) {
	var names, kinds []string
	for _, field := range strings.Split(t.columns, ",") {
		n, k, _ := strings.Cut(field, ":")
		if t.name == "messages" && n == "seq" && provider == "sqlite" {
			n = "rowid"
		}
		names = append(names, n)
		kinds = append(kinds, k)
	}
	return names, kinds
}
func migrationColumns(provider string, names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = migrationQuote(provider, n)
	}
	return strings.Join(quoted, ",")
}
func (t storageMigrationTable) selection(provider string) (string, []string) {
	names, kinds := t.names(provider)
	var order []string
	for _, key := range strings.Split(t.key, ",") {
		if t.name == "messages" && key == "seq" && provider == "sqlite" {
			key = "rowid"
		}
		token := migrationQuote(provider, key)
		// PostgreSQL cluster collation need not match the binary local order.
		// The text columns' bytes are otherwise preserved without normalization.
		if provider == "postgresql" {
			for i, n := range names {
				if n == key && kinds[i] == "s" {
					token += " COLLATE \"C\""
				}
			}
		}
		order = append(order, token)
	}
	return "SELECT " + migrationColumns(provider, names) + " FROM " + migrationQuote(provider, t.name) + " ORDER BY " + strings.Join(order, ","), kinds
}
func (t storageMigrationTable) insertion(provider string) string {
	names, _ := t.names(provider)
	values := make([]string, len(names))
	for i := range values {
		values[i] = "?"
		if provider == "postgresql" {
			values[i] = fmt.Sprintf("$%d", i+1)
		}
	}
	return "INSERT INTO " + migrationQuote(provider, t.name) + "(" + migrationColumns(provider, names) + ") VALUES(" + strings.Join(values, ",") + ")"
}

type storageMigrationRows struct {
	Counts map[string]int64
	SHA256 string
}

// Validate every table and column before copying. A newer/unknown schema
// must not be silently projected into an older release.
func storageMigrationCheckSchema(ctx context.Context, tx *sql.Tx, provider, schema string, legacyGraphMedia ...bool) error {
	skipGraphMedia := len(legacyGraphMedia) > 0 && legacyGraphMedia[0]
	skipIntegration := len(legacyGraphMedia) > 1 && legacyGraphMedia[1]
	var query string
	var args []any
	switch provider {
	case "sqlite":
		query = "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'"
	case "postgresql":
		query = "SELECT table_name FROM information_schema.tables WHERE table_schema=$1 AND table_type='BASE TABLE'"
		args = []any{schema}
	case "mysql":
		query = "SELECT table_name FROM information_schema.tables WHERE table_schema=DATABASE() AND table_type='BASE TABLE'"
	default:
		return errors.New("unsupported storage migration database")
	}
	rows, e := tx.QueryContext(ctx, query, args...)
	if e != nil {
		return errors.New("cannot enumerate application storage schema")
	}
	found := map[string]bool{}
	for rows.Next() {
		var n string
		if e = rows.Scan(&n); e != nil {
			rows.Close()
			return errors.New("cannot inspect application storage schema")
		}
		found[n] = true
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return errors.New("cannot inspect application storage schema")
	}
	if provider != "sqlite" {
		if !found["store_identity"] {
			return errors.New("external store identity missing")
		}
		delete(found, "store_identity")
	}
	expected := len(storageMigrationTables)
	if skipGraphMedia {
		if found["graph_media"] {
			return errors.New("legacy storage layout changed")
		}
		expected--
	}
	if skipIntegration {
		if found["integration_records"] {
			return errors.New("legacy integration layout changed")
		}
		expected--
	}
	if skipGraphMedia && !skipIntegration {
		return errors.New("unrecognized legacy storage layout")
	}
	if len(found) != expected {
		return errors.New("storage schema differs from this application release")
	}
	for _, t := range storageMigrationTables {
		if (skipGraphMedia && t.name == "graph_media") || (skipIntegration && t.name == "integration_records") {
			continue
		}
		if !found[t.name] {
			return errors.New("storage table missing: " + t.name)
		}
		rows, e = tx.QueryContext(ctx, "SELECT * FROM "+migrationQuote(provider, t.name)+" WHERE 1=0")
		if e != nil {
			return errors.New("cannot inspect storage table: " + t.name)
		}
		columns, x := rows.Columns()
		rows.Close()
		if x != nil {
			return errors.New("cannot inspect storage columns: " + t.name)
		}
		n, _ := t.names(provider)
		want := map[string]bool{}
		for _, k := range n {
			if !(provider == "sqlite" && t.name == "messages" && k == "rowid") {
				want[k] = true
			}
		}
		if len(columns) != len(want) {
			return errors.New("storage table columns differ: " + t.name)
		}
		for _, k := range columns {
			if !want[k] {
				return errors.New("storage table columns differ: " + t.name)
			}
		}
	}
	return nil
}

// Both source and destination rows are visited through the same canonical,
// typed representation. Numeric IDs stay int64 (not JSON float), binary
// values remain bytes, and explicit SQLite rowids map to remote seq.
func storageMigrationVisit(ctx context.Context, tx *sql.Tx, provider string, visit func(storageMigrationTable, []any) error, legacyGraphMedia ...bool) (storageMigrationRows, error) {
	skipGraphMedia := len(legacyGraphMedia) > 0 && legacyGraphMedia[0]
	skipIntegration := len(legacyGraphMedia) > 1 && legacyGraphMedia[1]
	r := storageMigrationRows{Counts: map[string]int64{}}
	h := sha256.New()
	nodeHash(h, "storage-format", []byte("connect-api-go/v1"))
	for _, t := range storageMigrationTables {
		query, kinds := t.selection(provider)
		nodeHash(h, t.name, []byte(t.columns))
		if (skipGraphMedia && t.name == "graph_media") || (skipIntegration && t.name == "integration_records") {
			r.Counts[t.name] = 0
			continue
		}
		rows, e := tx.QueryContext(ctx, query)
		if e != nil {
			return r, errors.New("cannot read storage table: " + t.name)
		}
		r.Counts[t.name] = 0
		for rows.Next() {
			dest := make([]any, len(kinds))
			values := make([]any, len(kinds))
			for i, k := range kinds {
				switch k {
				case "s":
					dest[i] = new(sql.NullString)
				case "i":
					dest[i] = new(sql.NullInt64)
				case "b":
					dest[i] = new(any)
				}
			}
			if e = rows.Scan(dest...); e != nil {
				rows.Close()
				return r, errors.New("cannot decode storage row: " + t.name)
			}
			for i, k := range kinds {
				switch k {
				case "s":
					v := dest[i].(*sql.NullString)
					if !v.Valid || !utf8.ValidString(v.String) {
						rows.Close()
						return r, errors.New("invalid text in storage table: " + t.name)
					}
					values[i] = v.String
				case "i":
					v := dest[i].(*sql.NullInt64)
					if !v.Valid {
						rows.Close()
						return r, errors.New("invalid integer in storage table: " + t.name)
					}
					values[i] = v.Int64
				case "b":
					v := *dest[i].(*any)
					if v != nil {
						b, ok := v.([]byte)
						if !ok {
							rows.Close()
							return r, errors.New("invalid binary in storage table: " + t.name)
						}
						values[i] = append([]byte{}, b...)
					}
				}
			}
			encoded, e := json.Marshal(values)
			if e != nil {
				rows.Close()
				return r, errors.New("cannot verify storage row: " + t.name)
			}
			nodeHash(h, t.name, encoded)
			if visit != nil {
				if e = visit(t, values); e != nil {
					rows.Close()
					return r, e
				}
			}
			r.Counts[t.name]++
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return r, errors.New("cannot finish storage table: " + t.name)
		}
	}
	r.SHA256 = hex.EncodeToString(h.Sum(nil))
	return r, nil
}

// Fail closed on active work. No migration action restarts uncertain
// dispatch or silently erases pending jobs. Terminal records are copied.
func storageMigrationPending(ctx context.Context, tx *sql.Tx) (map[string]int64, error) {
	queries := map[string]string{
		"outbox":             "attempts<6",
		"external_events":    "status IN ('queued','processing')",
		"speech_jobs":        "status IN ('queued','processing')",
		"bot_jobs":           "status IN ('queued','processing')",
		"chatwoot_jobs":      "status IN ('queued','processing')",
		"chatwoot_incoming":  "status='processing'",
		"media_jobs":         "status IN ('queued','processing')",
		"meta_flow_requests": "state='processing'",
	}
	blocked := map[string]int64{}
	for table, condition := range queries {
		var n int64
		if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE "+condition).Scan(&n); e != nil {
			return nil, errors.New("cannot verify pending work: " + table)
		}
		if n > 0 {
			blocked[table] = n
		}
	}
	return blocked, nil
}

// Only exact preceding additive schemas may omit new tables, and only
// during a read-only source migration. Unknown partial schemas remain errors.
func storageMigrationHasTable(ctx context.Context, tx *sql.Tx, provider, schema, table string) (bool, error) {
	var n int64
	var e error
	switch provider {
	case "sqlite":
		e = tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&n)
	case "postgresql":
		e = tx.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema=$1 AND table_type='BASE TABLE' AND table_name=$2", schema, table).Scan(&n)
	case "mysql":
		e = tx.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_type='BASE TABLE' AND table_name=?", table).Scan(&n)
	default:
		return false, errors.New("unsupported storage migration database")
	}
	if e != nil {
		return false, errors.New("cannot determine source additive layout")
	}
	return n == 1, nil
}
func storageMigrationLegacyGraphMedia(ctx context.Context, tx *sql.Tx, provider, schema string) (bool, error) {
	present, e := storageMigrationHasTable(ctx, tx, provider, schema, "graph_media")
	return !present, e
}
