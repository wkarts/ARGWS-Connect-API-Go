package connect

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
)

// The source channel.service.ts fetchMessages queries the persisted database,
// never WhatsApp itself. Keep filters tenant-bound and perform count, paging
// and joins inside the same local database transaction.
type messageQuery struct {
	id, source, kind, status, keyID, remoteJID, participants string
	fromMe                                                   *bool
	start, end                                               *int64
	page, size                                               int
}

func queryObject(v any) (Object, error) {
	if v == nil {
		return Object{}, nil
	}
	b, ok := v.(map[string]any)
	if !ok {
		return nil, bad("Invalid message query object")
	}
	return b, nil
}
func queryText(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok || strings.ContainsRune(s, 0) {
		return "", bad("Invalid message query text")
	}
	return s, nil
}
func queryDate(v any) (int64, error) {
	switch t := v.(type) {
	case string:
		// JS Date accepts ISO date or datetime; timezone-free ISO values
		// are interpreted in the server's UTC convention.
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02", "2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05"} {
			if d, e := time.Parse(layout, t); e == nil {
				return d.Unix(), nil
			}
		}
	case float64:
		// Date(number) uses milliseconds, not seconds.
		if math.Abs(t) <= 8640000000000000 && math.Trunc(t) == t {
			return int64(math.Floor(t / 1000)), nil
		}
	}
	return 0, bad("Invalid messageTimestamp date")
}
func queryInteger(v any, def, max int) (int, error) {
	if v == nil {
		return def, nil
	}
	n, ok := v.(float64)
	if !ok || n < 0 || n > float64(max) || math.Trunc(n) != n {
		return 0, bad("Invalid message pagination")
	}
	if n == 0 {
		return def, nil
	}
	return int(n), nil
}
func parseMessageQuery(b Object) (messageQuery, error) {
	var q messageQuery
	var e error
	q.page, e = queryInteger(b["page"], 1, 10000)
	if e != nil {
		return q, e
	}
	// The previous ceiling of 100 silently truncated Manager requests of
	// 150/250. Reject oversized requests instead of reporting false pages.
	q.size, e = queryInteger(b["offset"], 50, 1000)
	if e != nil {
		return q, e
	}
	w, e := queryObject(b["where"])
	if e != nil {
		return q, e
	}
	k, e := queryObject(w["key"])
	if e != nil {
		return q, e
	}
	for name, v := range w {
		switch name {
		case "key", "messageTimestamp": // handled separately
		case "id", "source", "messageType", "status", "remoteJid":
			x, er := queryText(v)
			if er != nil {
				return q, er
			}
			switch name {
			case "id":
				q.id = x
			case "source":
				q.source = x
			case "messageType":
				q.kind = x
			case "status":
				q.status = x
			case "remoteJid":
				q.remoteJID = x
			}
		default:
			if v != nil {
				return q, ErrUnsupported
			}
		}
	}
	for name, v := range k {
		switch name {
		case "id", "remoteJid", "participants":
			x, er := queryText(v)
			if er != nil {
				return q, er
			}
			switch name {
			case "id":
				q.keyID = x
			case "remoteJid":
				if q.remoteJID != "" && x != "" && q.remoteJID != x {
					return q, bad("Conflicting remoteJid filters")
				}
				if x != "" {
					q.remoteJID = x
				}
			case "participants":
				q.participants = x
			}
		case "fromMe":
			if v == nil {
				continue
			}
			x, ok := v.(bool)
			if !ok {
				return q, bad("fromMe must be boolean")
			}
			// The original mistakenly ignored false due to its truthiness
			// check. Honor an explicit false without broadening the result.
			q.fromMe = &x
		default:
			if v != nil {
				return q, ErrUnsupported
			}
		}
	}
	if w["messageTimestamp"] != nil {
		d, e := queryObject(w["messageTimestamp"])
		if e != nil {
			return q, e
		}
		if len(d) != 2 || d["gte"] == nil || d["lte"] == nil {
			return q, bad("messageTimestamp requires gte and lte")
		}
		start, e := queryDate(d["gte"])
		if e != nil {
			return q, e
		}
		end, e := queryDate(d["lte"])
		if e != nil {
			return q, e
		}
		if start > end {
			return q, bad("messageTimestamp range is reversed")
		}
		q.start, q.end = &start, &end
	}
	return q, nil
}

// Paths are repository constants only, never interpolated from an HTTP input.
func messageJSONText(db *portableDB, path string) string {
	if db.postgres {
		return "body::jsonb #>> '{" + strings.ReplaceAll(path, ".", ",") + "}'"
	}
	if db.mysql {
		return "JSON_UNQUOTE(JSON_EXTRACT(body,'$." + path + "')) COLLATE utf8mb4_0900_bin"
	}
	return "json_extract(body,'$." + path + "')"
}
func messageFromMe(db *portableDB, v bool) string {
	literal := "false"
	if v {
		literal = "true"
	}
	if db.postgres {
		return "(body::jsonb->'key'->'fromMe')='" + literal + "'::jsonb"
	}
	if db.mysql {
		// Compare native JSON booleans, not collated JSON_UNQUOTE text.
		// MySQL 8.4 reports 1267 when utf8mb4_bin and the connection's
		// utf8mb4_0900_bin are both COERCIBLE. JSON boolean comparison
		// also excludes the string "false" and absent/null fields.
		return "JSON_EXTRACT(body,'$.key.fromMe')=CAST('" + literal + "' AS JSON)"
	}
	return "json_type(body,'$.key.fromMe')='" + literal + "'"
}
func messageRecordID(db *portableDB) string {
	// Imported source IDs remain exact. Existing Go rows have no separate
	// database ID: derive a stable local identity from the actual row key,
	// distinguished from a Prisma CUID. Length-prefix JID to avoid collisions.
	fallback := "'go:' || length(remote_jid) || ':' || remote_jid || ':' || id"
	if db.mysql {
		fallback = "CONCAT('go:',CHAR_LENGTH(remote_jid),':',remote_jid,':',id)"
	}
	return "COALESCE(NULLIF(" + messageJSONText(db, "id") + ",'')," + fallback + ")"
}
func (q messageQuery) sql(db *portableDB, instance string) (string, []any) {
	where := " WHERE instance_id=?"
	args := []any{instance}
	add := func(clause string, v any) { where += " AND " + clause + "=?"; args = append(args, v) }
	if q.id != "" {
		add(messageRecordID(db), q.id)
	}
	if q.keyID != "" {
		add("id", q.keyID)
	}
	if q.remoteJID != "" {
		add("remote_jid", q.remoteJID)
	}
	for _, x := range []struct{ path, value string }{{"source", q.source}, {"messageType", q.kind}, {"status", q.status}, {"key.participants", q.participants}} {
		if x.value != "" {
			add(messageJSONText(db, x.path), x.value)
		}
	}
	if q.fromMe != nil {
		where += " AND (" + messageFromMe(db, *q.fromMe) + ")"
	}
	if q.start != nil {
		where += " AND ts>=? AND ts<=?"
		args = append(args, *q.start, *q.end)
	}
	return where, args
}

type messagePageRow struct {
	record             Object
	key, jid, sourceID string
}

func (s *Store) findMessagesPage(instance string, q messageQuery) (Object, error) {
	tx, e := s.db.Begin()
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	where, args := q.sql(s.db, instance)
	var total int
	if e = tx.QueryRow("SELECT count(*) FROM messages"+where, args...).Scan(&total); e != nil {
		return nil, e
	}
	pagedArgs := append(append([]any{}, args...), q.size, (q.page-1)*q.size)
	rows, e := tx.Query("SELECT body,id,remote_jid,"+messageRecordID(s.db)+" FROM messages"+where+" ORDER BY ts DESC,id,remote_jid LIMIT ? OFFSET ?", pagedArgs...)
	if e != nil {
		return nil, e
	}
	page := []messagePageRow{}
	for rows.Next() {
		var raw, recordID string
		var r messagePageRow
		if e = rows.Scan(&raw, &r.key, &r.jid, &recordID); e != nil {
			rows.Close()
			return nil, e
		}
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.UseNumber()
		if e = dec.Decode(&r.record); e != nil {
			rows.Close()
			return nil, e
		}
		if r.record == nil {
			rows.Close()
			return nil, errors.New("invalid stored message")
		}
		r.sourceID = str(r.record, "id")
		r.record["id"] = recordID
		r.record["instanceId"] = instance
		for _, field := range []string{"pushName", "contextInfo", "status"} {
			if _, ok := r.record[field]; !ok {
				r.record[field] = nil
			}
		}
		r.record["MessageUpdate"] = []Object{}
		// No recovered binary is implied by the historical Media metadata.
		r.record["Media"] = nil
		page = append(page, r)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	if e = s.messagePageReceipts(tx, instance, page); e != nil {
		return nil, e
	}
	if e = s.messagePageMedia(tx, instance, page); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	records := make([]Object, 0, len(page))
	for _, r := range page {
		records = append(records, r.record)
	}
	return Object{"total": total, "pages": (total + q.size - 1) / q.size, "currentPage": q.page, "records": records}, nil
}
func (s *Store) messagePageReceipts(tx *portableTx, instance string, page []messagePageRow) error {
	if len(page) == 0 {
		return nil
	}
	// Bound OR depth for SQLite even on a full 1,000-row page.
	for len(page) > 200 {
		if e := s.messagePageReceipts(tx, instance, page[:200]); e != nil {
			return e
		}
		page = page[200:]
	}
	type key struct{ id, jid string }
	byKey := map[key]Object{}
	args := []any{instance}
	clauses := []string{}
	for _, r := range page {
		byKey[key{r.key, r.jid}] = r.record
		clauses = append(clauses, "(key_id=? AND remote_jid=?)")
		args = append(args, r.key, r.jid)
	}
	rows, e := tx.Query("SELECT key_id,remote_jid,status FROM message_updates WHERE instance_id=? AND ("+strings.Join(clauses, " OR ")+") ORDER BY seq", args...)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var k key
		var status string
		if e = rows.Scan(&k.id, &k.jid, &status); e != nil {
			return e
		}
		r := byKey[k]
		if r == nil {
			return errors.New("invalid receipt association")
		}
		r["MessageUpdate"] = append(r["MessageUpdate"].([]Object), Object{"status": status})
	}
	return rows.Err()
}
func (s *Store) messagePageMedia(tx *portableTx, instance string, page []messagePageRow) error {
	byID := map[string]messagePageRow{}
	placeholders := []string{}
	args := []any{instance, historicalMediaRecord}
	for _, r := range page {
		if r.sourceID == "" {
			continue
		}
		if _, exists := byID[r.sourceID]; exists {
			return errors.New("duplicate source message identity")
		}
		byID[r.sourceID] = r
		placeholders = append(placeholders, "?")
		args = append(args, r.sourceID)
	}
	if len(placeholders) == 0 {
		return nil
	}
	rows, e := tx.Query("SELECT id,remote_id,cipher FROM integration_records WHERE instance_id=? AND record_kind=? AND remote_id IN ("+strings.Join(placeholders, ",")+")", args...)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, cipher string
		if e = rows.Scan(&id, &parent, &cipher); e != nil {
			return e
		}
		r, ok := byID[parent]
		if !ok {
			return errors.New("invalid media association")
		}
		raw, e := s.openValue(integrationRecordAAD(instance, historicalMediaRecord, id), cipher)
		if e != nil {
			return errors.New("historical media unavailable")
		}
		var body Object
		if e = json.Unmarshal([]byte(raw), &body); e != nil || str(body, "messageId") != parent || str(body, "instanceId") != instance || str(body, "parentKeyId") != r.key || str(body, "parentRemoteJid") != r.jid || r.record["Media"] != nil {
			return errors.New("invalid historical media association")
		}
		r.record["Media"] = Object{"fileName": body["fileName"], "mimetype": body["mimetype"]}
	}
	return rows.Err()
}
