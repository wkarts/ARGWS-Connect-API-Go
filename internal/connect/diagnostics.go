package connect

import (
	"compress/gzip"
	"encoding/json"
	"github.com/google/uuid"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type diagnosticPlan struct {
	mode           string
	days           int
	maxSeq, cutoff int64
	expires        time.Time
}
type Diagnostics struct {
	s       *Server
	mu      sync.Mutex
	plans   map[string]diagnosticPlan
	window  time.Time
	count   int
	started string
}

func newDiagnostics(s *Server) *Diagnostics {
	return &Diagnostics{s: s, plans: map[string]diagnosticPlan{}, started: nowISO()}
}
func (d *Diagnostics) config() Object {
	v, e := d.s.store.config("diagnostics", Object{"version": 1, "retentionDays": 7, "maxDiskMB": 64})
	if e != nil {
		return Object{"version": 1, "retentionDays": 7, "maxDiskMB": 64}
	}
	return v
}
func (d *Diagnostics) record(level, category, code, summary string, fields Object) {
	v := Object{"id": uuid.NewString(), "timestamp": nowISO(), "level": level, "category": category, "code": code, "summary": summary}
	for _, k := range []string{"traceId", "callId", "instanceId", "component", "details"} {
		if x, ok := fields[k]; ok {
			v[k] = x
		}
	}
	b, e := json.Marshal(v)
	if e != nil {
		return
	}
	_, _ = d.s.store.db.Exec("INSERT INTO diagnostic_events(ts,level,category,code,trace,call,instance,body) VALUES(?,?,?,?,?,?,?,?)", time.Now().Unix(), level, category, code, str(v, "traceId"), str(v, "callId"), str(v, "instanceId"), string(b))
	// Bounded local technical metadata retention. No request URLs, bodies, headers, keys or user content.
	cfg := d.config()
	_, _ = d.s.store.db.Exec("DELETE FROM diagnostic_events WHERE ts<?", time.Now().Add(-time.Duration(intv(cfg, "retentionDays"))*24*time.Hour).Unix())
	var size int64
	if d.s.store.db.QueryRow("SELECT coalesce(sum(length(body)),0) FROM diagnostic_events").Scan(&size) == nil && size > int64(intv(cfg, "maxDiskMB"))<<20 {
		_, _ = d.s.store.db.Exec("DELETE FROM diagnostic_events WHERE seq IN (SELECT seq FROM diagnostic_events ORDER BY seq LIMIT 1000)")
	}
}
func (d *Diagnostics) status() Object {
	cfg := d.config()
	var count, size int64
	err := d.s.store.db.QueryRow("SELECT count(*),coalesce(sum(length(body)),0) FROM diagnostic_events").Scan(&count, &size)
	counts := Object{"info": 0, "warn": 0, "error": 0}
	categories := Object{}
	if rs, e := d.s.store.db.Query("SELECT level,category,count(*) FROM diagnostic_events GROUP BY level,category"); e == nil {
		for rs.Next() {
			var l, c string
			var n int
			if rs.Scan(&l, &c, &n) == nil {
				counts[l] = intv(counts, l) + n
				categories[c] = intv(categories, c) + n
			}
		}
		rs.Close()
	}
	return Object{"ready": err == nil, "persistent": true, "storageError": err != nil, "diskBytes": size, "maxDiskBytes": intv(cfg, "maxDiskMB") << 20, "retentionDays": cfg["retentionDays"], "storedEvents": count, "dropped": 0, "counts": counts, "categories": categories, "version": Version, "startedAt": d.started, "schemaVersion": 1, "service": "ARGWS Connect API Go", "privacy": "technical_metadata_only", "storageAccounting": "logical JSON bytes; database allocation may differ"}
}
func (d *Diagnostics) filter(r *http.Request, paged bool) (string, []any, int, error) {
	q := " WHERE 1=1"
	args := []any{}
	limit := 100
	columns := map[string]string{"level": "level", "category": "category", "code": "code", "traceId": "trace", "callId": "call", "instanceId": "instance"}
	for name, vs := range r.URL.Query() {
		if len(vs) != 1 || len(vs[0]) > 512 {
			return "", nil, 0, bad("Invalid filter")
		}
		v := vs[0]
		if k, ok := columns[name]; ok {
			q += " AND " + k + "=?"
			args = append(args, v)
			continue
		}
		switch name {
		case "from", "to":
			t, e := time.Parse(time.RFC3339Nano, v)
			if e != nil {
				return "", nil, 0, bad("Invalid time filter")
			}
			if name == "from" {
				q += " AND ts>=?"
			} else {
				q += " AND ts<=?"
			}
			args = append(args, t.Unix())
		case "cursor":
			if !paged {
				return "", nil, 0, bad("Invalid cursor")
			}
			n, e := strconv.ParseInt(v, 10, 64)
			if e != nil || n < 1 {
				return "", nil, 0, bad("Invalid cursor")
			}
			q += " AND seq<?"
			args = append(args, n)
		case "limit":
			if !paged {
				return "", nil, 0, bad("Invalid limit")
			}
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || n > 200 {
				return "", nil, 0, bad("Invalid limit")
			}
			limit = n
		case "format":
			if paged || (v != "gzip" && v != "jsonl") {
				return "", nil, 0, bad("Invalid format")
			}
		default:
			return "", nil, 0, bad("Unknown filter")
		}
	}
	return q, args, limit, nil
}
func (d *Diagnostics) action(w http.ResponseWriter, r *http.Request) {
	if !d.s.managerAdmin(w, r) {
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/diagnostics/")
	switch op {
	case "status":
		write(w, 200, d.status())
	case "events", "export":
		paged := op == "events"
		q, args, limit, e := d.filter(r, paged)
		if e != nil {
			writeError(w, e)
			return
		}
		status := d.status()
		q = "SELECT seq,body FROM diagnostic_events" + q + " ORDER BY seq DESC"
		if paged {
			q += " LIMIT ?"
			args = append(args, limit+1)
		}
		rs, e := d.s.store.db.QueryContext(r.Context(), q, args...)
		if e != nil {
			writeError(w, e)
			return
		}
		defer rs.Close()
		if paged {
			entries := []json.RawMessage{}
			var cursor any
			var last int64
			for rs.Next() {
				var seq int64
				var raw string
				if rs.Scan(&seq, &raw) != nil {
					break
				}
				if len(entries) == limit {
					cursor = strconv.FormatInt(last, 10)
					break
				}
				entries = append(entries, json.RawMessage(raw))
				last = seq
			}
			write(w, 200, Object{"events": entries, "nextCursor": cursor})
			return
		}
		format := r.URL.Query().Get("format")
		if format == "" {
			format = "gzip"
		}
		if format == "gzip" {
			w.Header().Set("Content-Type", "application/gzip")
		} else {
			w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		}
		name := "connect-diagnostics-" + time.Now().UTC().Format("20060102") + ".jsonl"
		if format == "gzip" {
			name += ".gz"
		}
		w.Header().Set("Content-Disposition", "attachment; filename=\""+name+"\"")
		var writer interface{ Write([]byte) (int, error) } = w
		if format == "gzip" {
			gz := gzip.NewWriter(w)
			defer gz.Close()
			writer = gz
		}
		enc := json.NewEncoder(writer)
		_ = enc.Encode(Object{"type": "manifest", "schemaVersion": 1, "exportedAt": nowISO(), "diagnostics": status})
		for rs.Next() {
			var seq int64
			var raw string
			if rs.Scan(&seq, &raw) != nil || r.Context().Err() != nil {
				break
			}
			if _, e = writer.Write([]byte(raw + "\n")); e != nil {
				break
			}
		}
	case "settings":
		var b Object
		if e := decode(w, r, &b); e != nil {
			writeError(w, e)
			return
		}
		days, mb := intv(b, "retentionDays"), intv(b, "maxDiskMB")
		if len(b) != 2 || days < 1 || days > 30 || mb < 32 || mb > 512 {
			writeError(w, bad("Invalid diagnostic retention"))
			return
		}
		d.mu.Lock()
		cfg := d.config()
		e := d.s.store.saveConfig("diagnostics", intv(cfg, "version"), Object{"retentionDays": days, "maxDiskMB": mb})
		d.mu.Unlock()
		if e != nil {
			writeError(w, e)
			return
		}
		d.record("info", "system", "diagnostics.settings", "Diagnostic retention settings updated", nil)
		write(w, 200, d.status())
	case "client-events":
		var b Object
		if e := decode(w, r, &b); e != nil {
			writeError(w, e)
			return
		}
		kind, page, trace := str(b, "kind"), str(b, "page"), str(b, "traceId")
		valid := func(xs []string, v string) bool {
			for _, s := range xs {
				if s == v {
					return true
				}
			}
			return false
		}
		if !valid([]string{"window_error", "unhandled_rejection", "vue_error"}, kind) || !valid([]string{"calls", "diagnostics", "instances", "login", "settings", "unknown"}, page) || len(trace) > 128 {
			writeError(w, bad("Invalid client event"))
			return
		}
		for k := range b {
			if k != "kind" && k != "page" && k != "traceId" {
				writeError(w, bad("Unsupported client metadata"))
				return
			}
		}
		for _, c := range trace {
			if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.:-", c) {
				writeError(w, bad("Invalid trace"))
				return
			}
		}
		d.mu.Lock()
		if time.Since(d.window) >= time.Minute {
			d.window = time.Now()
			d.count = 0
		}
		d.count++
		n := d.count
		d.mu.Unlock()
		if n > 60 {
			w.Header().Set("Retry-After", "60")
			writeError(w, &ResponseError{429, "Diagnostic rate limit"})
			return
		}
		d.record("error", "frontend", "frontend.error", "Frontend error", Object{"traceId": trace, "details": Object{"kind": kind, "page": page}})
		write(w, 202, Object{"accepted": true})
	case "cleanup/preview":
		var b Object
		if e := decode(w, r, &b); e != nil {
			writeError(w, e)
			return
		}
		mode, days := str(b, "mode"), intv(b, "olderThanDays")
		if len(b) != 2 || !(mode == "all" && days == 0 || mode == "older-than" && days >= 1 && days <= 30) {
			writeError(w, bad("Invalid cleanup mode"))
			return
		}
		p := diagnosticPlan{mode: mode, days: days, cutoff: time.Now().Add(-time.Duration(days)*24*time.Hour).Unix() + 1, expires: time.Now().Add(5 * time.Minute)}
		var n, size int64
		_ = d.s.store.db.QueryRow("SELECT coalesce(max(seq),0),count(*),coalesce(sum(length(body)),0) FROM diagnostic_events WHERE ts<?", p.cutoff).Scan(&p.maxSeq, &n, &size)
		id := uuid.NewString()
		d.mu.Lock()
		for k, v := range d.plans {
			if time.Now().After(v.expires) {
				delete(d.plans, k)
			}
		}
		if len(d.plans) >= 100 {
			d.mu.Unlock()
			writeError(w, &ResponseError{429, "Too many pending plans"})
			return
		}
		d.plans[id] = p
		d.mu.Unlock()
		cfg := d.config()
		write(w, 200, Object{"planId": id, "expiresAt": p.expires.UTC().Format(time.RFC3339Nano), "mode": mode, "olderThanDays": days, "eligibleEvents": n, "estimatedBytes": size, "affectedSegments": 0, "automaticRetentionDays": cfg["retentionDays"], "automaticMaxDiskMB": cfg["maxDiskMB"]})
	case "cleanup/execute":
		var b Object
		if e := decode(w, r, &b); e != nil {
			writeError(w, e)
			return
		}
		id := str(b, "planId")
		if len(b) != 2 || str(b, "confirmation") != "LIMPAR LOGS" {
			writeError(w, bad("Explicit cleanup confirmation required"))
			return
		}
		d.mu.Lock()
		p, ok := d.plans[id]
		delete(d.plans, id)
		d.mu.Unlock()
		if !ok || time.Now().After(p.expires) {
			writeError(w, &ResponseError{409, "Cleanup plan expired"})
			return
		}
		tx, e := d.s.store.db.Begin()
		if e != nil {
			writeError(w, e)
			return
		}
		defer tx.Rollback()
		var n, size int64
		e = tx.QueryRow("SELECT count(*),coalesce(sum(length(body)),0) FROM diagnostic_events WHERE seq<=? AND ts<?", p.maxSeq, p.cutoff).Scan(&n, &size)
		if e == nil {
			_, e = tx.Exec("DELETE FROM diagnostic_events WHERE seq<=? AND ts<?", p.maxSeq, p.cutoff)
		}
		if e == nil {
			e = tx.Commit()
		}
		if e != nil {
			writeError(w, e)
			return
		}
		d.record("info", "system", "diagnostics.cleanup", "Local diagnostics cleanup completed", nil)
		cfg := d.config()
		write(w, 200, Object{"mode": p.mode, "olderThanDays": p.days, "removedEvents": n, "releasedBytes": size, "skippedSegments": 0, "partial": false, "automaticRetentionDays": cfg["retentionDays"], "automaticMaxDiskMB": cfg["maxDiskMB"], "status": d.status()})
	default:
		writeError(w, ErrUnsupported)
	}
}
