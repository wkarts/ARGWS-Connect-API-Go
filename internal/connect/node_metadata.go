package connect

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// A snapshot from the old application is useful while the new provider is
// unpaired. It is deliberately identified as historical, not live WhatsApp
// contact state. After connection, the existing native lookup remains the
// authoritative contact API.
func (s *Store) importedContacts(instance string, b Object) ([]Object, bool, error) {
	var migrated bool
	if e := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM node_migration_instances WHERE instance_id=?)", instance).Scan(&migrated); e != nil || !migrated {
		return nil, migrated, e
	}
	where, _ := b["where"].(map[string]any)
	for k, v := range where {
		if v != nil && k != "remoteJid" && k != "id" && k != "pushName" {
			return nil, true, ErrUnsupported
		}
	}
	query := "SELECT body FROM node_contact_metadata WHERE instance_id=?"
	args := []any{instance}
	if remote := str(where, "remoteJid"); remote != "" {
		if !strings.Contains(remote, "@") {
			if j, e := jid(remote); e == nil {
				remote = j.String()
			}
		}
		query += " AND remote_jid=?"
		args = append(args, remote)
	}
	if name := str(where, "pushName"); name != "" {
		query += " AND push_name=?"
		args = append(args, name)
	}
	if id := str(where, "id"); id != "" {
		query += " AND (source_id=? OR remote_jid=?)"
		args = append(args, id, id)
	}
	query += " ORDER BY remote_jid"
	if take := intv(b, "offset"); take > 0 {
		take = min(take, 1000)
		page := max(intv(b, "page"), 1)
		if uint64(page-1) > uint64(^uint(0)>>1)/uint64(take) {
			return nil, true, bad("invalid page")
		}
		query += " LIMIT ? OFFSET ?"
		args = append(args, take, (page-1)*take)
	}
	rows, e := s.db.Query(query, args...)
	if e != nil {
		return nil, true, e
	}
	defer rows.Close()
	out := []Object{}
	for rows.Next() {
		var raw string
		var row Object
		if e = rows.Scan(&raw); e != nil {
			return nil, true, e
		}
		if e = json.Unmarshal([]byte(raw), &row); e != nil {
			return nil, true, e
		}
		out = append(out, row)
	}
	return out, true, rows.Err()
}

func (s *Store) chatsWithImportedMetadata(instance, remote string, limit, offset int) ([]Object, error) {
	// Preserve chats with no messages and their historical metadata. The newest
	// actual message still takes precedence for lastMessage and update time.
	q := `WITH ranked AS (SELECT remote_jid,ts,body,row_number() OVER(PARTITION BY remote_jid ORDER BY ts DESC,rowid DESC) AS rank FROM messages WHERE instance_id=?`
	args := []any{instance}
	if remote != "" {
		q += " AND remote_jid=?"
		args = append(args, remote)
	}
	q += `),latest AS (SELECT remote_jid,ts,body FROM ranked WHERE rank=1), meta AS (SELECT remote_jid,updated_ts,body FROM node_chat_metadata WHERE instance_id=?`
	args = append(args, instance)
	if remote != "" {
		q += " AND remote_jid=?"
		args = append(args, remote)
	}
	q += `), combined AS (
	SELECT latest.remote_jid,CASE WHEN meta.updated_ts>latest.ts THEN meta.updated_ts ELSE latest.ts END AS ts,latest.body AS message,meta.body AS metadata FROM latest LEFT JOIN meta ON latest.remote_jid=meta.remote_jid
	UNION ALL SELECT meta.remote_jid,meta.updated_ts,NULL,meta.body FROM meta WHERE NOT EXISTS(SELECT 1 FROM latest WHERE latest.remote_jid=meta.remote_jid))
	SELECT remote_jid,ts,message,metadata FROM combined ORDER BY ts DESC,remote_jid LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, e := s.db.Query(q, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Object{}
	for rows.Next() {
		var rid string
		var ts int64
		var raw, meta sql.NullString
		if e = rows.Scan(&rid, &ts, &raw, &meta); e != nil {
			return nil, e
		}
		row := Object{"remoteJid": rid, "instanceId": instance, "lastMessage": nil}
		if meta.Valid {
			if e = json.Unmarshal([]byte(meta.String), &row); e != nil {
				return nil, e
			}
			row["lastMessage"] = nil
		}
		if raw.Valid {
			var m Message
			if e = json.Unmarshal([]byte(raw.String), &m); e != nil {
				return nil, e
			}
			row["lastMessage"] = m
			row["pushName"] = m.PushName
		}
		if ts > 0 {
			// Preserve the original fractional timestamp when it is the
			// newest available metadata; a newer actual message supersedes it.
			original, err := time.Parse(time.RFC3339Nano, str(row, "updatedAt"))
			if err != nil || original.Unix() < ts {
				row["updatedAt"] = time.Unix(ts, 0).UTC().Format(time.RFC3339)
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
