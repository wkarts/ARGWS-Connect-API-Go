package connect

import (
	"database/sql"
	"encoding/json"
	"github.com/google/uuid"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type cleanupItem struct {
	ID, Instance, Name string
	TS                 int64
	Bytes              int
	BodyHash           string
}
type storagePlan struct {
	scope, instance string
	expires         time.Time
	items           []cleanupItem
}
type ManagerStorage struct {
	s     *Server
	mu    sync.Mutex
	plans map[string]storagePlan
}

func newManagerStorage(s *Server) *ManagerStorage {
	return &ManagerStorage{s: s, plans: map[string]storagePlan{}}
}
func (m *ManagerStorage) policy() (Object, error) {
	return m.s.store.config("storage", Object{"version": 1, "enabled": false, "statusRetentionHours": 24, "runEveryHours": 24, "orphanCleanupEnabled": false, "orphanRetentionHours": 168, "rules": []Object{}, "lastRunAt": nil, "nextRunAt": nil, "updatedAt": nil})
}
func (m *ManagerStorage) overview(id string) (Object, error) {
	rows, e := m.s.store.db.Query("SELECT i.id,i.name,count(m.id),coalesce(sum(length(m.body)),0),coalesce(g.n,0),coalesce(g.b,0) FROM instances i LEFT JOIN messages m ON m.instance_id=i.id AND m.remote_jid='status@broadcast' LEFT JOIN (SELECT instance_id,count(*) n,sum(size) b FROM graph_media GROUP BY instance_id) g ON g.instance_id=i.id WHERE (?='' OR i.id=?) GROUP BY i.id,i.name,g.n,g.b", id, id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	instances := []Object{}
	total, count := 0, 0
	var graphCount, graphBytes int64
	for rows.Next() {
		var iid, name string
		var n, b int
		var gn, gb int64
		if e = rows.Scan(&iid, &name, &n, &b, &gn, &gb); e != nil {
			return nil, e
		}
		count += n
		total += b
		graphCount += gn
		graphBytes += gb
		instances = append(instances, Object{"id": iid, "name": name, "databaseMediaCount": gn, "objectCount": 0, "bytes": gb, "graphMediaCount": gn, "graphMediaBytes": gb, "missingObjectCount": 0, "statusRecords": n, "statusLogicalBytes": b})
	}
	if id != "" && len(instances) == 0 {
		return nil, sql.ErrNoRows
	}
	return Object{"enabled": true, "backend": m.s.store.db.provider() + "-status-metadata", "bucket": nil, "managedPrefix": m.s.store.db.provider() + ":status", "generatedAt": nowISO(), "truncated": false, "objectCount": 0, "totalBytes": graphBytes, "managedObjectCount": 0, "managedBytes": graphBytes, "untrackedObjectCount": 0, "untrackedBytes": 0, "databaseMediaCount": graphCount, "graphMediaCount": graphCount, "graphMediaBytes": graphBytes, "missingObjectCount": 0, "statusRecords": count, "statusLogicalBytes": total, "resources": []Object{{"key": "status-broadcast", "label": "Status/broadcast", "objectCount": 0, "mediaCount": count, "bytes": total, "cleanable": true, "note": "Registros locais; bytes lógicos do banco"}, {"key": "graph-media", "label": "Mídia Graph (banco)", "objectCount": 0, "mediaCount": graphCount, "bytes": graphBytes, "cleanable": false, "note": "Arquivos persistentes por instância; não são removidos pela limpeza de status."}}, "instances": instances, "cleanup": Object{"supportedResources": []Object{{"key": "status-broadcast", "label": "Status/broadcast (local)", "safe": true}}, "policy": "Only local status metadata; external files, media, sessions and remote WhatsApp are untouched."}}, rows.Err()
}
func (m *ManagerStorage) candidates(id string, cutoff int64, limit int) ([]cleanupItem, error) {
	rows, e := m.s.store.db.Query("SELECT m.id,m.instance_id,i.name,m.ts,m.body FROM messages m JOIN instances i ON i.id=m.instance_id WHERE m.remote_jid='status@broadcast' AND m.ts<=? AND (?='' OR m.instance_id=?) ORDER BY m.ts,m.id LIMIT ?", cutoff, id, id, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []cleanupItem{}
	for rows.Next() {
		var i cleanupItem
		var body string
		if e = rows.Scan(&i.ID, &i.Instance, &i.Name, &i.TS, &body); e != nil {
			return nil, e
		}
		i.Bytes = len(body)
		i.BodyHash = digest(body)
		out = append(out, i)
	}
	return out, rows.Err()
}
func (m *ManagerStorage) remove(plan storagePlan, source string) (Object, error) {
	tx, e := m.s.store.db.Begin()
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	removed, skipped, freed := 0, 0, 0
	for _, c := range plan.items {
		var body string
		var ts int64
		e = tx.QueryRow("SELECT body,ts FROM messages WHERE instance_id=? AND id=? AND remote_jid='status@broadcast'", c.Instance, c.ID).Scan(&body, &ts)
		if e == sql.ErrNoRows || e == nil && (ts != c.TS || digest(body) != c.BodyHash) {
			skipped++
			continue
		}
		if e != nil {
			return nil, e
		}
		if _, e = tx.Exec("DELETE FROM message_updates WHERE instance_id=? AND key_id=? AND remote_jid='status@broadcast'", c.Instance, c.ID); e != nil {
			return nil, e
		}
		if _, e = tx.Exec("DELETE FROM status_views WHERE instance_id=? AND status_id=?", c.Instance, c.ID); e != nil {
			return nil, e
		}
		if _, e = tx.Exec("DELETE FROM messages WHERE instance_id=? AND id=? AND remote_jid='status@broadcast'", c.Instance, c.ID); e != nil {
			return nil, e
		}
		removed++
		freed += c.Bytes
	}
	result := Object{"id": uuid.NewString(), "source": source, "scope": plan.scope, "instanceId": plan.instance, "resource": "status-broadcast", "createdAt": nowISO(), "status": "completed", "removedMessages": removed, "removed": removed, "deletedMessages": removed, "skipped": skipped, "freedBytes": freed, "removedObjects": 0, "deletedMedia": 0, "failures": []Object{}, "logicalBytes": freed}
	b, _ := json.Marshal(result)
	_, e = tx.Exec("INSERT INTO storage_executions(id,ts,body) VALUES(?,?,?)", result["id"], time.Now().Unix(), string(b))
	if e != nil {
		return nil, e
	}
	return result, tx.Commit()
}
func (m *ManagerStorage) worker() {
	defer m.s.wg.Done()
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-m.s.ctx.Done():
			return
		case <-t.C:
			m.mu.Lock()
			p, e := m.policy()
			if e == nil && boolv(p, "enabled") {
				next, _ := time.Parse(time.RFC3339Nano, str(p, "nextRunAt"))
				if next.IsZero() || time.Now().After(next) {
					items, e := m.candidates("", time.Now().Add(-time.Duration(intv(p, "statusRetentionHours"))*time.Hour).Unix(), 500)
					if e == nil {
						_, e = m.remove(storagePlan{scope: "global", items: items}, "automatic")
					}
					if e == nil {
						p["lastRunAt"] = nowISO()
						p["nextRunAt"] = time.Now().Add(time.Duration(intv(p, "runEveryHours")) * time.Hour).UTC().Format(time.RFC3339Nano)
						_ = m.s.store.saveConfig("storage", intv(p, "version"), p)
					}
				}
			}
			m.mu.Unlock()
		}
	}
}
func (m *ManagerStorage) action(w http.ResponseWriter, r *http.Request) {
	if !m.s.managerAdmin(w, r) {
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/manager-api/v1/storage/")
	switch op {
	case "overview":
		v, e := m.overview(r.URL.Query().Get("instanceId"))
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, v)
	case "policy":
		m.mu.Lock()
		defer m.mu.Unlock()
		p, e := m.policy()
		if e != nil {
			writeError(w, e)
			return
		}
		if r.Method == "PUT" {
			var b Object
			if e = decode(w, r, &b); e != nil {
				writeError(w, e)
				return
			}
			v := intv(b, "version")
			enabled, ok := b["enabled"].(bool)
			orphan, ok2 := b["orphanCleanupEnabled"].(bool)
			rules, ok3 := b["rules"].([]any)
			ret, run, orphanRet := intv(b, "statusRetentionHours"), intv(b, "runEveryHours"), intv(b, "orphanRetentionHours")
			if !ok || !ok2 || !ok3 || orphan || len(rules) > 0 || ret < 24 || ret > 87600 || run < 1 || run > 720 || orphanRet < 24 || orphanRet > 87600 || v < 1 {
				writeError(w, bad("Only status metadata retention is supported; orphan/media storage is not configured"))
				return
			}
			e = m.s.store.saveConfig("storage", v, Object{"enabled": enabled, "statusRetentionHours": ret, "runEveryHours": run, "orphanCleanupEnabled": false, "orphanRetentionHours": orphanRet, "rules": []Object{}, "lastRunAt": p["lastRunAt"], "nextRunAt": nil})
			if e != nil {
				writeError(w, e)
				return
			}
			p, e = m.policy()
			if e != nil {
				writeError(w, e)
				return
			}
		}
		write(w, 200, p)
	case "executions":
		page, limit := 1, 100
		var e error
		if v := r.URL.Query().Get("page"); v != "" {
			page, e = strconv.Atoi(v)
			if e != nil || page < 1 || page > 100000 {
				writeError(w, bad("Invalid page"))
				return
			}
		}
		if v := r.URL.Query().Get("limit"); v != "" {
			limit, e = strconv.Atoi(v)
			if e != nil || limit != 25 && limit != 50 && limit != 100 && limit != 200 {
				writeError(w, bad("Invalid limit"))
				return
			}
		}
		until := time.Now()
		if v := r.URL.Query().Get("until"); v != "" {
			until, e = time.Parse(time.RFC3339Nano, v)
			if e != nil || time.Since(until) > 24*time.Hour || time.Until(until) > time.Minute {
				writeError(w, bad("Invalid until"))
				return
			}
		}
		from := until.Add(-24 * time.Hour)
		var total int
		_ = m.s.store.db.QueryRow("SELECT count(*) FROM storage_executions WHERE ts BETWEEN ? AND ?", from.Unix(), until.Unix()).Scan(&total)
		rows, e := m.s.store.db.Query("SELECT body FROM storage_executions WHERE ts BETWEEN ? AND ? ORDER BY ts DESC,id DESC LIMIT ? OFFSET ?", from.Unix(), until.Unix(), limit, (page-1)*limit)
		if e != nil {
			writeError(w, e)
			return
		}
		defer rows.Close()
		items := []json.RawMessage{}
		for rows.Next() {
			var b string
			if rows.Scan(&b) == nil {
				items = append(items, json.RawMessage(b))
			}
		}
		write(w, 200, Object{"items": items, "total": total, "page": page, "pageSize": limit, "totalPages": (total + limit - 1) / limit, "from": from.UTC().Format(time.RFC3339Nano), "until": until.UTC().Format(time.RFC3339Nano)})
	case "cleanup/preview":
		var b Object
		if e := decode(w, r, &b); e != nil {
			writeError(w, e)
			return
		}
		scope, id, resource := str(b, "scope"), str(b, "instanceId"), str(b, "resource")
		if scope == "" {
			scope = "global"
		}
		if resource == "" {
			resource = "status-broadcast"
		}
		if resource != "status-broadcast" {
			writeError(w, &ResponseError{409, "Only local status metadata is managed"})
			return
		}
		if scope != "global" && scope != "instance" || scope == "instance" && id == "" || scope == "global" && id != "" {
			writeError(w, bad("Invalid cleanup scope"))
			return
		}
		if id != "" {
			if _, e := m.overview(id); e != nil {
				writeError(w, e)
				return
			}
		}
		days, limit := intv(b, "olderThanDays"), intv(b, "limit")
		if b["olderThanDays"] == nil {
			days = 1
		}
		if limit == 0 {
			limit = 100
		}
		if days < 0 || days > 3650 || limit < 1 || limit > 500 {
			writeError(w, bad("Invalid cleanup limits"))
			return
		}
		items, e := m.candidates(id, time.Now().Add(-time.Duration(days)*24*time.Hour).Unix(), limit)
		if e != nil {
			writeError(w, e)
			return
		}
		plan := storagePlan{scope: scope, instance: id, items: items, expires: time.Now().Add(5 * time.Minute)}
		pid := uuid.NewString()
		m.mu.Lock()
		for k, p := range m.plans {
			if time.Now().After(p.expires) {
				delete(m.plans, k)
			}
		}
		if len(m.plans) >= 100 {
			m.mu.Unlock()
			writeError(w, &ResponseError{429, "Too many cleanup plans"})
			return
		}
		m.plans[pid] = plan
		m.mu.Unlock()
		out := []Object{}
		size := 0
		for _, i := range items {
			size += i.Bytes
			out = append(out, Object{"messageId": i.ID, "instanceId": i.Instance, "instanceName": i.Name, "fileName": nil, "resource": "status-broadcast", "bytes": i.Bytes, "messageTimestamp": i.TS, "timestamp": time.Unix(i.TS, 0).UTC().Format(time.RFC3339Nano)})
		}
		write(w, 200, Object{"planId": pid, "expiresAt": plan.expires.UTC().Format(time.RFC3339Nano), "scope": scope, "instanceId": id, "resource": resource, "count": len(items), "bytes": size, "candidates": out, "warning": "Remove somente metadados de status locais; não exclui status remoto, mídias ou sessões."})
	case "cleanup":
		var b Object
		if e := decode(w, r, &b); e != nil {
			writeError(w, e)
			return
		}
		if !boolv(b, "confirm") {
			writeError(w, bad("Explicit cleanup confirmation required"))
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		id := str(b, "planId")
		plan, ok := m.plans[id]
		delete(m.plans, id)
		if !ok || time.Now().After(plan.expires) {
			writeError(w, &ResponseError{409, "Cleanup plan expired"})
			return
		}
		v, e := m.remove(plan, "manual")
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, v)
	default:
		writeError(w, ErrUnsupported)
	}
}
