package connect

import (
	"encoding/json"
	"strings"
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
