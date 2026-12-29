package connect

import "fmt"

// A snapshot from the old application is useful while the new provider is
// unpaired. It is deliberately identified as historical, not live WhatsApp
// contact state. After connection, the existing native lookup remains the
// authoritative contact API.
func (s *Store) importedContacts(instance string, b Object) ([]Object, bool, error) {
	var migrated bool
	if e := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM node_migration_instances WHERE instance_id=?)", instance).Scan(&migrated); e != nil || !migrated {
		return nil, migrated, e
	}
	f, e := parseContactQuery(b)
	if e != nil {
		return nil, true, e
	}
	query := "SELECT body FROM node_contact_metadata WHERE instance_id=?"
	args := []any{instance}
	// MySQL's default collation can match names/IDs case-insensitively;
	// preserve exact Node equality before applying pagination.
	exact := func(column string) string {
		if s.db.provider() == "mysql" {
			return fmt.Sprintf("BINARY %s=BINARY ?", column)
		}
		return column + "=?"
	}
	for _, field := range []struct{ column, value string }{
		{"remote_jid", f.remote}, {"source_id", f.id}, {"push_name", f.name},
	} {
		if field.value != "" {
			query += " AND " + exact(field.column)
			args = append(args, field.value)
		}
	}
	query += " ORDER BY remote_jid"
	if f.take > 0 {
		query += " LIMIT ? OFFSET ?"
		args = append(args, f.take, f.skip)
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
		if row, e = decodeChatObject(raw); e != nil {
			return nil, true, e
		}
		out = append(out, contactClassification(row))
	}
	return out, true, rows.Err()
}
