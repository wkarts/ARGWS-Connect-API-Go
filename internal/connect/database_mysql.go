package connect

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
)

// MySQL metadata uses an explicitly provisioned dedicated database. Session
// material remains in the per-instance SQLite store, so this backend does not
// require a second service for ordinary standalone operation.
func mysqlConnection(o databaseOptions) (*mysql.Config, string, error) {
	u, e := url.Parse(o.uri)
	if e != nil || u == nil || u.Scheme != "mysql" || u.Hostname() == "" || u.User == nil || u.User.Username() == "" || u.Fragment != "" {
		return nil, "", errors.New("invalid MySQL connection URI")
	}
	name := strings.TrimPrefix(u.Path, "/")
	if !databaseSchema.MatchString(name) || name == "mysql" || name == "information_schema" || name == "performance_schema" || name == "sys" || (o.schema != "" && o.schema != name) {
		return nil, "", errors.New("MySQL requires a matching dedicated application database")
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return nil, "", errors.New("invalid MySQL URI options")
	}
	tlsMode := "true"
	for k, v := range q {
		if k != "tls" || len(v) != 1 || (v[0] != "true" && v[0] != "false") {
			return nil, "", errors.New("only explicit MySQL tls=true or tls=false URI option supported")
		}
		tlsMode = v[0]
	}
	port := u.Port()
	if port == "" {
		port = "3306"
	}
	password, _ := u.User.Password()
	cfg := mysql.NewConfig()
	cfg.User = u.User.Username()
	cfg.Passwd = password
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(u.Hostname(), port)
	cfg.DBName = name
	cfg.TLSConfig = tlsMode
	cfg.ParseTime = true
	cfg.Collation = "utf8mb4_0900_ai_ci" // handshake uses the one-byte collation ID; SET below selects binary/no-pad.
	cfg.Timeout = 10 * time.Second
	cfg.Params = map[string]string{"sql_mode": "'STRICT_TRANS_TABLES,ONLY_FULL_GROUP_BY,ERROR_FOR_DIVISION_BY_ZERO,NO_ENGINE_SUBSTITUTION'", "collation_connection": "'utf8mb4_0900_bin'"}
	// No multi-statements, local infile, found-rows or implicit fallback.
	return cfg, name, nil
}

func openMySQL(dir string, o databaseOptions, key []byte, marker string) (*portableDB, string, error) {
	cfg, name, e := mysqlConnection(o)
	if e != nil {
		return nil, "", e
	}
	c, e := mysql.NewConnector(cfg)
	if e != nil {
		return nil, "", errors.New("invalid MySQL configuration")
	}
	db := sql.OpenDB(&onceConnector{Connector: c})
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	ok := false
	defer func() {
		if !ok {
			db.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if e = db.PingContext(ctx); e != nil {
		return nil, "", errors.New("MySQL connection failed")
	}
	var actual, version string
	if e = db.QueryRowContext(ctx, "SELECT DATABASE(),VERSION()").Scan(&actual, &version); e != nil || actual != name || !strings.HasPrefix(version, "8.4.") {
		return nil, "", errors.New("MySQL 8.4 dedicated database required")
	}
	// GET_LOCK names are global to the server and limited to 64 characters.
	lockName := "connect-go:" + digest(name)[:48]
	var locked sql.NullInt64
	if e = db.QueryRowContext(ctx, "SELECT GET_LOCK(?,0)", lockName).Scan(&locked); e != nil || !locked.Valid || locked.Int64 != 1 {
		return nil, "", errors.New("MySQL database already in use or lock unavailable")
	}
	var existing bool
	if e = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='store_identity')").Scan(&existing); e != nil {
		return nil, "", errors.New("cannot verify MySQL store identity")
	}
	fingerprint := databaseKeyFingerprint(key)
	var id, stored string
	if existing {
		if e = db.QueryRowContext(ctx, "SELECT id,key_fingerprint FROM store_identity WHERE singleton=1").Scan(&id, &stored); e != nil || marker == "" || marker != id || !eq(stored, fingerprint) {
			return nil, "", errors.New("MySQL store identity or local encryption key mismatch; restore DATA_DIR backup")
		}
	} else {
		if marker != "" {
			return nil, "", errors.New("MySQL store missing; refusing to initialize replacement database")
		}
		var count int
		if e = db.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema=DATABASE()").Scan(&count); e != nil || count != 0 {
			return nil, "", errors.New("MySQL database is not empty; explicit migration required")
		}
		// MySQL DDL commits implicitly. Create only in a verified empty database;
		// incomplete initialization is intentionally fail-closed on retry.
		if _, e = db.ExecContext(ctx, "CREATE TABLE store_identity(singleton INT PRIMARY KEY CHECK(singleton=1),id VARCHAR(36) NOT NULL,key_fingerprint CHAR(64) NOT NULL) ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin"); e != nil {
			return nil, "", errors.New("cannot initialize MySQL store identity")
		}
		id = uuid.NewString()
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			return nil, "", errors.New("cannot initialize MySQL store identity")
		}
		defer tx.Rollback()
		if _, e = tx.ExecContext(ctx, "INSERT INTO store_identity(singleton,id,key_fingerprint) VALUES(1,?,?)", id, fingerprint); e != nil {
			return nil, "", errors.New("cannot initialize MySQL store identity")
		}
		if e = writeBackendMarker(dir, id); e != nil {
			return nil, "", e
		}
		if e = tx.Commit(); e != nil {
			return nil, "", errors.New("MySQL initialization uncertain; preserve marker and inspect backup")
		}
	}
	ok = true
	return &portableDB{DB: db, mysql: true}, id, nil
}

// Rewrite only repository-authored SQL identifiers, outside literals. SQL
// keywords are uppercase in the static queries. MySQL's KEY/CALL/RANK
// reserved words are valid existing column/alias names in SQLite/PostgreSQL.
func mysqlQuoteReserved(q string) string {
	reserved := map[string]bool{"key": true, "call": true, "rank": true, "instance": true}
	var b strings.Builder
	var quote byte
	for i := 0; i < len(q); {
		ch := q[i]
		if quote != 0 {
			b.WriteByte(ch)
			i++
			if ch == quote {
				if i < len(q) && q[i] == quote {
					b.WriteByte(q[i])
					i++
				} else {
					quote = 0
				}
			}
			continue
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			quote = ch
			b.WriteByte(ch)
			i++
			continue
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' {
			start := i
			i++
			for i < len(q) {
				x := q[i]
				if !((x >= 'a' && x <= 'z') || (x >= 'A' && x <= 'Z') || (x >= '0' && x <= '9') || x == '_') {
					break
				}
				i++
			}
			word := q[start:i]
			if reserved[word] {
				b.WriteByte('`')
				b.WriteString(word)
				b.WriteByte('`')
			} else {
				b.WriteString(word)
			}
			continue
		}
		b.WriteByte(ch)
		i++
	}
	return b.String()
}
func mysqlQuoteID(id string) string { return "`" + id + "`" }
func mysqlQuery(q string) string {
	// These bounded statements have direct single-table MySQL equivalents;
	// the original SQLite/PG self-subquery form is forbidden by MySQL 1093.
	q = strings.ReplaceAll(q, "DELETE FROM diagnostic_events WHERE seq IN (SELECT seq FROM diagnostic_events ORDER BY seq LIMIT 1000)", "DELETE FROM diagnostic_events ORDER BY seq LIMIT 1000")
	q = strings.ReplaceAll(q, "UPDATE speech_jobs SET audio=NULL WHERE id IN (SELECT id FROM speech_jobs WHERE status NOT IN ('queued','processing') AND audio IS NOT NULL AND updated<? ORDER BY id LIMIT ?)", "UPDATE speech_jobs SET audio=NULL WHERE status NOT IN ('queued','processing') AND audio IS NOT NULL AND updated<? ORDER BY id LIMIT ?")

	q = strings.ReplaceAll(q, "json_extract(body,'$.key.fromMe')=1", "(JSON_UNQUOTE(JSON_EXTRACT(body,'$.key.fromMe')) COLLATE utf8mb4_0900_bin)='true'")
	q = strings.ReplaceAll(q, "COALESCE(json_extract(body,'$.status'),'')<>'DELETED'", "COALESCE(JSON_UNQUOTE(JSON_EXTRACT(body,'$.status')) COLLATE utf8mb4_0900_bin,'')<>'DELETED'")
	q = strings.ReplaceAll(q, "ts DESC,rowid DESC", "ts DESC,seq DESC")
	q = strings.ReplaceAll(q, ") WHERE rank=1", ") AS ranked_rows WHERE rank=1")
	q = strings.ReplaceAll(q, "HAVING count(*)=?)", "HAVING count(*)=?) AS grouped_rows")
	q = strings.ReplaceAll(q, "length(body)", "char_length(body)")
	q = strings.ReplaceAll(q, "length(m.body)", "char_length(m.body)")
	return mysqlQuoteReserved(q)
}

var mysqlTextColumn = regexp.MustCompile(`\b([a-z_][a-z0-9_]*) TEXT\b`)
var mysqlTextDefault = regexp.MustCompile(`(LONGTEXT NOT NULL DEFAULT) ('[^']*')`)
var mysqlIndex = regexp.MustCompile(`^CREATE INDEX IF NOT EXISTS ([a-z_][a-z0-9_]*) ON ([a-z_][a-z0-9_]*)\((.+)\)$`)
var mysqlIdentifier = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// Only indexed identifiers use a finite VARCHAR, sized to exceed the
// existing API/Prisma identifiers while fitting InnoDB's 3072-byte four-part
// key. All message bodies, Base64, history, configurations and media are
// LONGTEXT/LONGBLOB. Strict SQL mode rejects, never truncates, an incompatible
// external identifier. No new application-level message limits.
var mysqlIndexed = map[string]bool{
	"id": true, "record_kind": true, "instance_id": true, "name": true, "provider": true, "jid": true, "message_id": true, "conversation_id": true, "remote_name": true, "mode": true, "status": true, "idem": true, "token_hash": true, "phone_id": true, "event_id": true, "request_hash": true, "key_id": true, "remote_jid": true, "status_id": true, "viewer": true, "language": true, "plan_sha256": true, "key": true, "bot_id": true,
}

func mysqlTableDDL(q string) string {
	q = strings.ReplaceAll(q, "INTEGER PRIMARY KEY AUTOINCREMENT", "BIGINT AUTO_INCREMENT PRIMARY KEY")
	q = strings.ReplaceAll(q, " INTEGER", " BIGINT")
	q = strings.ReplaceAll(q, " BLOB", " LONGBLOB")
	q = mysqlTextColumn.ReplaceAllStringFunc(q, func(m string) string {
		col := strings.TrimSuffix(m, " TEXT")
		if mysqlIndexed[col] {
			return col + " VARCHAR(191)"
		}
		return col + " LONGTEXT"
	})
	q = mysqlTextDefault.ReplaceAllString(q, "$1 ($2)")
	q = strings.ReplaceAll(q, "CREATE TABLE IF NOT EXISTS messages(instance_id", "CREATE TABLE IF NOT EXISTS messages(seq BIGINT AUTO_INCREMENT UNIQUE,instance_id")
	return mysqlQuoteReserved(q) + " ENGINE=InnoDB DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_bin"
}

func initializeMySQL(db *sql.DB, ddl string) error {
	// MySQL doesn't accept CREATE INDEX IF NOT EXISTS. Verify each index
	// under the already-held database ownership lock before creating it.
	for _, raw := range strings.Split(ddl, ";") {
		q := strings.TrimSpace(raw)
		if q == "" {
			continue
		}
		if strings.HasPrefix(q, "CREATE TABLE IF NOT EXISTS ") {
			if _, e := db.Exec(mysqlTableDDL(q)); e != nil {
				return fmt.Errorf("cannot create MySQL table %s (%s)", strings.SplitN(strings.TrimPrefix(q, "CREATE TABLE IF NOT EXISTS "), "(", 2)[0], mysqlErrorNumber(e))
			}
		} else if p := mysqlIndex.FindStringSubmatch(q); p != nil {
			var present bool
			if e := db.QueryRow("SELECT EXISTS(SELECT 1 FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name=? AND index_name=?)", p[2], p[1]).Scan(&present); e != nil {
				return errors.New("cannot verify MySQL index")
			}
			if !present {
				if _, e := db.Exec(mysqlQuoteReserved("CREATE INDEX " + p[1] + " ON " + p[2] + "(" + p[3] + ")")); e != nil {
					return fmt.Errorf("cannot create MySQL index %s (%s)", p[1], mysqlErrorNumber(e))
				}
			}
		} else {
			return errors.New("unrecognized MySQL schema statement")
		}
	}
	return nil
}

type mysqlExecutor interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}

func mysqlErrorNumber(e error) string {
	var m *mysql.MySQLError
	if errors.As(e, &m) {
		return fmt.Sprintf("MySQL %d", m.Number)
	}
	return "connection or driver error"
}
func mysqlDuplicate(e error) bool {
	var m *mysql.MySQLError
	return errors.As(e, &m) && m.Number == 1062
}

var mysqlUpsertPattern = regexp.MustCompile(`^INSERT INTO ([a-z_][a-z0-9_]*)\(([^)]+)\) VALUES\(([^)]+)\) ON CONFLICT\(([^)]+)\) DO UPDATE SET (.+)$`)

func mysqlUpsert(q string) bool { return strings.Contains(q, " ON CONFLICT(") }
func mysqlSplitAssignments(raw string) []string {
	parts := []string{}
	start, depth := 0, 0
	for i, c := range raw {
		if c == '(' {
			depth++
		}
		if c == ')' {
			depth--
		}
		if c == ',' && depth == 0 {
			parts = append(parts, raw[start:i])
			start = i + 1
		}
	}
	return append(parts, raw[start:])
}

// MySQL ON DUPLICATE KEY UPDATE targets *any* unique collision, unlike
// SQLite/PG ON CONFLICT(columns). This adapter first attempts a plain INSERT;
// only duplicate-key 1062 with the exact requested conflict row is updated.
// FK/type/truncation errors are never suppressed by INSERT IGNORE.
func mysqlExec(t mysqlExecutor, q string, a ...any) (sql.Result, error) {
	if strings.HasPrefix(strings.TrimSpace(q), "INSERT OR IGNORE INTO ") {
		r, e := t.Exec(mysqlQuery(strings.Replace(q, "INSERT OR IGNORE INTO ", "INSERT INTO ", 1)), a...)
		if mysqlDuplicate(e) {
			return driver.RowsAffected(0), nil
		}
		return r, e
	}
	if !mysqlUpsert(q) {
		return t.Exec(mysqlQuery(q), a...)
	}
	plan, e := mysqlUpsertPlan(q, a)
	if e != nil {
		return nil, e
	}
	r, e := t.Exec(plan.insert, a...)
	if !mysqlDuplicate(e) {
		return r, e
	}
	insertError := e
	var one int
	if e = t.QueryRow(plan.lookup, plan.keys...).Scan(&one); e != nil {
		if errors.Is(e, sql.ErrNoRows) {
			return nil, insertError
		}
		return nil, e
	}
	return t.Exec(plan.update, plan.updateArgs...)
}

type mysqlPlan struct {
	insert, lookup, update string
	keys, updateArgs       []any
}

func mysqlUpsertPlan(q string, a []any) (mysqlPlan, error) {
	match := mysqlUpsertPattern.FindStringSubmatch(q)
	if match == nil {
		return mysqlPlan{}, errors.New("unsupported MySQL conflict query")
	}
	table := mysqlQuoteID(match[1])
	columns := strings.Split(match[2], ",")
	placeholder := strings.Split(match[3], ",")
	if len(columns) != len(a) || len(placeholder) != len(a) {
		return mysqlPlan{}, errors.New("invalid MySQL conflict arguments")
	}
	bind := map[string]any{}
	for i, column := range columns {
		if !mysqlIdentifier.MatchString(column) || strings.TrimSpace(placeholder[i]) != "?" {
			return mysqlPlan{}, errors.New("unsupported MySQL conflict value")
		}
		bind[column] = a[i]
	}
	var where, sets []string
	var keys, values []any
	for _, k := range strings.Split(match[4], ",") {
		value, ok := bind[k]
		if !ok || !mysqlIdentifier.MatchString(k) {
			return mysqlPlan{}, errors.New("invalid MySQL conflict target")
		}
		where = append(where, mysqlQuoteID(k)+"=?")
		keys = append(keys, value)
	}
	for _, assignment := range mysqlSplitAssignments(match[5]) {
		k, expr, ok := strings.Cut(assignment, "=")
		if !ok || !mysqlIdentifier.MatchString(k) {
			return mysqlPlan{}, errors.New("invalid MySQL conflict assignment")
		}
		source := strings.TrimPrefix(expr, "excluded.")
		if strings.HasPrefix(expr, "excluded.") && mysqlIdentifier.MatchString(source) {
			value, ok := bind[source]
			if !ok {
				return mysqlPlan{}, errors.New("unknown MySQL excluded value")
			}
			sets = append(sets, mysqlQuoteID(k)+"=?")
			values = append(values, value)
		} else if k == "ts" && expr == "MAX(ts,excluded.ts)" {
			sets = append(sets, "`ts`=GREATEST(`ts`,?)")
			values = append(values, bind["ts"])
		} else {
			return mysqlPlan{}, errors.New("unsupported MySQL conflict expression")
		}
	}
	prefix := q[:strings.Index(q, " ON CONFLICT(")]
	filter := strings.Join(where, " AND ")
	return mysqlPlan{insert: mysqlQuery(prefix), lookup: "SELECT 1 FROM " + table + " WHERE " + filter + " FOR UPDATE", update: "UPDATE " + table + " SET " + strings.Join(sets, ",") + " WHERE " + filter, keys: keys, updateArgs: append(values, keys...)}, nil
}
