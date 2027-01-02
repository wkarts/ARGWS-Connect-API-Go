package connect

// In-process equivalent of the Node operations agent: numeric HTTP summaries
// only, not request URLs, headers, message contents or credentials.
import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/google/uuid"
)

const opsRetentionDays = 31
const opsMaximumRows = 50000
const opsLogicalLimit = 16 << 20

type opsCounter struct{ TS, Count, Errors, DurationMS int64 }
type nativeOperations struct {
	s                *Server
	started          time.Time
	loc              *time.Location
	mu, flushMu      sync.Mutex
	pending          map[int64]opsCounter
	dropped          int64
	maintenanceError bool
}

func newNativeOperations(s *Server) *nativeOperations {
	loc, _ := time.LoadLocation("America/Bahia")
	if loc == nil {
		loc = time.UTC
	}
	if zone := os.Getenv("TZ"); zone != "" {
		if l, e := time.LoadLocation(zone); e == nil {
			loc = l
		}
	}
	return &nativeOperations{s: s, started: time.Now(), loc: loc, pending: map[int64]opsCounter{}}
}
func (o *nativeOperations) observe(status int, duration time.Duration) {
	ts := time.Now().Truncate(time.Minute).Unix()
	o.mu.Lock()
	defer o.mu.Unlock()
	c, ok := o.pending[ts]
	if !ok && len(o.pending) >= 64 {
		o.dropped++
		return
	}
	c.TS = ts
	c.Count++
	if status >= 500 {
		c.Errors++
	}
	c.DurationMS += duration.Milliseconds()
	o.pending[ts] = c
}
func (o *nativeOperations) worker() {
	defer o.s.wg.Done()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			o.flush(false)
		case <-o.s.ctx.Done():
			o.flush(true)
			return
		}
	}
}
func (o *nativeOperations) flush(all bool) {
	o.flushMu.Lock()
	defer o.flushMu.Unlock()
	before := time.Now().Truncate(time.Minute).Unix()
	o.mu.Lock()
	batch := []opsCounter{}
	for k, v := range o.pending {
		if all || k < before {
			batch = append(batch, v)
			delete(o.pending, k)
		}
	}
	o.mu.Unlock()
	for _, v := range batch {
		// No retries on uncertain commits: avoid duplicate totals. Mark dropped.
		_, e := o.s.store.db.Exec("INSERT INTO operation_samples(id,ts,requests,errors,duration_ms) VALUES(?,?,?,?,?)", uuid.NewString(), v.TS, v.Count, v.Errors, v.DurationMS)
		if e != nil {
			o.mu.Lock()
			o.dropped++
			o.maintenanceError = true
			o.mu.Unlock()
		}
	}
	if len(batch) > 0 {
		if _, e := o.s.store.db.Exec("DELETE FROM operation_samples WHERE ts<?", time.Now().AddDate(0, 0, -opsRetentionDays).Unix()); e != nil {
			o.mu.Lock()
			o.maintenanceError = true
			o.mu.Unlock()
		}
	}
}
func (o *nativeOperations) span(from, to string) (time.Time, time.Time, error) {
	a, e := time.ParseInLocation("2006-01-02", from, o.loc)
	if e != nil || a.Format("2006-01-02") != from {
		return a, a, bad("Invalid date")
	}
	b, e := time.ParseInLocation("2006-01-02", to, o.loc)
	if e != nil || b.Format("2006-01-02") != to || b.Before(a) || !b.Before(a.AddDate(0, 0, 31)) {
		return a, b, bad("Use a period of up to 31 days")
	}
	return a, b.AddDate(0, 0, 1), nil
}
func (o *nativeOperations) rows(ctx context.Context, from, to time.Time) ([]opsCounter, error) {
	o.flushMu.Lock()
	defer o.flushMu.Unlock()
	query, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rs, e := o.s.store.db.QueryContext(query, "SELECT ts,requests,errors,duration_ms FROM operation_samples WHERE ts>=? AND ts<? ORDER BY ts LIMIT ?", from.Unix(), to.Unix(), opsMaximumRows+1)
	if e != nil {
		return nil, e
	}
	defer rs.Close()
	items := []opsCounter{}
	for rs.Next() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var c opsCounter
		if e = rs.Scan(&c.TS, &c.Count, &c.Errors, &c.DurationMS); e != nil {
			return nil, e
		}
		if c.Count < 0 || c.Errors < 0 || c.Errors > c.Count || c.DurationMS < 0 {
			return nil, fmt.Errorf("invalid operational sample")
		}
		items = append(items, c)
		if len(items) > opsMaximumRows {
			return nil, bad("Select a shorter period")
		}
	}
	if e = rs.Err(); e != nil {
		return nil, e
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, c := range o.pending {
		if c.TS >= from.Unix() && c.TS < to.Unix() {
			items = append(items, c)
		}
	}
	return items, nil
}

type opsBucket struct {
	label                               string
	samples, requests, errors, duration int64
}

func (b *opsBucket) add(c opsCounter) {
	b.samples++
	b.requests += c.Count
	b.errors += c.Errors
	b.duration += c.DurationMS
}
func (b opsBucket) result() Object {
	var requests, errs, avg, rate any
	if b.samples > 0 {
		requests = b.requests
		errs = b.errors
	}
	if b.requests > 0 {
		avg = float64(b.duration) / float64(b.requests)
		rate = 100 * float64(b.errors) / float64(b.requests)
	}
	return Object{"label": b.label, "samples": b.samples, "requests": requests, "errors": errs, "averageMs": avg, "errorRate": rate, "gapBatches": 0}
}
func (o *nativeOperations) rowEvent(c opsCounter) Object {
	return Object{"id": fmt.Sprintf("http-%d", c.TS), "timestamp": time.Unix(c.TS, 0).UTC(), "title": "Resumo de requisições HTTP", "severity": "info", "service": "api", "count": c.Count, "errors": c.Errors, "durationMs": c.DurationMS, "event": "http.summary"}
}
func (o *nativeOperations) grouped(rows []opsCounter) []opsCounter {
	// Multiple service restarts in a single minute are summed, never duplicate IDs.
	buckets := map[int64]opsCounter{}
	for _, c := range rows {
		b := buckets[c.TS]
		b.TS = c.TS
		b.Count += c.Count
		b.Errors += c.Errors
		b.DurationMS += c.DurationMS
		buckets[c.TS] = b
	}
	out := make([]opsCounter, 0, len(buckets))
	for _, c := range buckets {
		out = append(out, c)
	}
	sortOps(out)
	return out
}
func sortOps(items []opsCounter) {
	sort.Slice(items, func(i, j int) bool { return items[i].TS > items[j].TS })
}
func (o *nativeOperations) archives(rows []opsCounter) []Object {
	size := map[string]int64{}
	counts := map[string]int64{}
	for _, c := range o.grouped(rows) {
		day := time.Unix(c.TS, 0).In(o.loc).Format("2006-01-02")
		raw, _ := json.Marshal(o.rowEvent(c))
		size[day] += int64(len(raw) + 1)
		counts[day]++
	}
	out := []Object{}
	for d, n := range size {
		out = append(out, Object{"day": d, "bytes": n, "count": counts[d], "archived": false})
	}
	sort.Slice(out, func(i, j int) bool { return str(out[i], "day") > str(out[j], "day") })
	return out
}
func (o *nativeOperations) handle(w http.ResponseWriter, r *http.Request, op string) {
	q := r.URL.Query()
	now := time.Now().In(o.loc)
	today := now.Format("2006-01-02")
	start, end, _ := o.span(now.AddDate(0, 0, -opsRetentionDays+1).Format("2006-01-02"), today)
	var err error
	if op == "statistics" || op == "history" {
		start, end, err = o.span(q.Get("from"), q.Get("to"))
	}
	if op == "export" {
		if q.Get("format") != "log" && q.Get("format") != "gzip" {
			writeError(w, bad("Invalid format"))
			return
		}
		start, end, err = o.span(q.Get("day"), q.Get("day"))
	}
	if err != nil {
		writeError(w, err)
		return
	}
	rows, err := o.rows(r.Context(), start, end)
	if err != nil {
		var re *ResponseError
		if errors.As(err, &re) {
			writeError(w, re)
		} else {
			write(w, 503, Object{"error": "Local operational records unavailable"})
		}
		return
	}
	rows = o.grouped(rows)
	o.mu.Lock()
	dropped, failed := o.dropped, o.maintenanceError
	o.mu.Unlock()
	switch op {
	case "snapshot":
		started := time.Now()
		ping, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		ok := o.s.store.db.PingContext(ping) == nil
		cancel()
		dbStatus := "unavailable"
		if ok {
			dbStatus = "reachable"
		}
		a := o.archives(rows)
		var size int64
		for _, v := range a {
			size += v["bytes"].(int64)
		}
		recent := []Object{}
		for i, c := range rows {
			if i >= 10 {
				break
			}
			recent = append(recent, o.rowEvent(c))
		}
		write(w, 200, Object{"enabled": true, "native": true, "checkedAt": now, "uptimeSeconds": int64(time.Since(o.started).Seconds()), "timezone": o.loc.String(), "diskBytes": size, "maxDiskBytes": opsLogicalLimit, "dropped": dropped, "maintenanceError": failed, "storageAccounting": "logical JSONL export bytes", "services": []Object{{"key": "api", "status": "reachable", "type": "http", "durationMs": 0, "checkedAt": now}, {"key": "database", "status": dbStatus, "type": "sql", "durationMs": time.Since(started).Milliseconds(), "checkedAt": now}}, "recent": recent})
	case "statistics":
		single := q.Get("from") == q.Get("to")
		granularity := "day"
		buckets := []opsBucket{}
		index := map[string]int{}
		if single {
			granularity = "hour"
			for h := 0; h < 24; h++ {
				v := fmt.Sprintf("%02d:00", h)
				index[v] = len(buckets)
				buckets = append(buckets, opsBucket{label: v})
			}
		} else {
			for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
				v := d.Format("2006-01-02")
				index[v] = len(buckets)
				buckets = append(buckets, opsBucket{label: v})
			}
		}
		total := opsBucket{label: "period"}
		for _, c := range rows {
			v := time.Unix(c.TS, 0).In(o.loc)
			key := v.Format("2006-01-02")
			if single {
				key = v.Format("15:00")
			}
			if i, ok := index[key]; ok {
				buckets[i].add(c)
				total.add(c)
			}
		}
		series := []Object{}
		for _, b := range buckets {
			series = append(series, b.result())
		}
		write(w, 200, Object{"from": q.Get("from"), "to": q.Get("to"), "timezone": o.loc.String(), "granularity": granularity, "generatedAt": now, "totals": total.result(), "series": series, "incomplete": dropped > 0 || failed, "archives": o.archives(rows)})
	case "archives":
		write(w, 200, Object{"archives": o.archives(rows), "native": true})
	case "history":
		limit := 100
		cursor := int64(0)
		if v := q.Get("limit"); v != "" {
			limit, err = strconv.Atoi(v)
			if err != nil || limit < 1 || limit > 200 {
				writeError(w, bad("Invalid limit"))
				return
			}
		}
		if v := q.Get("cursor"); v != "" {
			cursor, err = strconv.ParseInt(v, 10, 64)
			if err != nil || cursor <= 0 {
				writeError(w, bad("Invalid cursor"))
				return
			}
		}
		events := []Object{}
		var next any
		for _, c := range rows {
			if cursor > 0 && c.TS >= cursor {
				continue
			}
			if len(events) == limit {
				next = strconv.FormatInt(events[len(events)-1]["timestamp"].(time.Time).Unix(), 10)
				break
			}
			events = append(events, o.rowEvent(c))
		}
		write(w, 200, Object{"events": events, "nextCursor": next})
	case "export":
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Disposition", "attachment; filename=connect-operations-"+q.Get("day")+".log.gz")
		z := gzip.NewWriter(w)
		defer z.Close()
		enc := json.NewEncoder(z)
		for i := len(rows) - 1; i >= 0; i-- {
			if enc.Encode(o.rowEvent(rows[i])) != nil {
				return
			}
		}
	}
}
