package connect

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Source fetchChats ranks the messages after applying tenant, remoteJid and
// date filters. A stored contact or chat snapshot is not a live message.
type chatQuery struct {
	remote     string
	start, end *int64
	take, skip int
}

func parseChatQuery(b Object) (chatQuery, error) {
	var q chatQuery
	where, e := queryObject(b["where"])
	if e != nil {
		return q, e
	}
	for k, v := range where {
		if k != "remoteJid" && k != "messageTimestamp" && v != nil {
			return q, ErrUnsupported
		}
	}
	q.remote, e = queryText(where["remoteJid"])
	if e != nil {
		return q, e
	}
	if where["messageTimestamp"] != nil {
		d, er := queryObject(where["messageTimestamp"])
		if er != nil {
			return q, er
		}
		if len(d) != 2 || d["gte"] == nil || d["lte"] == nil {
			return q, bad("messageTimestamp requires gte and lte")
		}
		from, er := queryDate(d["gte"])
		if er != nil {
			return q, er
		}
		to, er := queryDate(d["lte"])
		if er != nil {
			return q, er
		}
		if from > to {
			return q, bad("messageTimestamp range is reversed")
		}
		q.start, q.end = &from, &to
	}
	// Node uses take/skip; the existing Manager uses offset as page size
	// and page as a one-based page index. Do not silently clip either.
	if b["take"] != nil || b["skip"] != nil {
		if b["offset"] != nil || b["page"] != nil {
			return q, bad("Conflicting chat pagination")
		}
		q.take, e = queryInteger(b["take"], 0, 1000000)
		if e != nil {
			return q, e
		}
		q.skip, e = queryInteger(b["skip"], 0, 1000000000)
		if e != nil {
			return q, e
		}
	} else if b["offset"] != nil || b["page"] != nil {
		q.take, e = queryInteger(b["offset"], 50, 1000000)
		if e != nil {
			return q, e
		}
		page, er := queryInteger(b["page"], 1, 10000)
		if er != nil {
			return q, er
		}
		if int64(page-1)*int64(q.take) > 1000000000 {
			return q, bad("Invalid chat pagination")
		}
		q.skip = (page - 1) * q.take
	}
	if q.remote != "" && !strings.Contains(q.remote, "@") {
		j, er := jid(q.remote)
		if er != nil {
			return q, er
		}
		q.remote = j.String()
	}
	return q, nil
}

func decodeChatObject(raw string) (Object, error) {
	var m Object
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	if e := d.Decode(&m); e != nil {
		return nil, e
	}
	if m == nil {
		return nil, errors.New("invalid stored chat projection")
	}
	return m, nil
}

func compactChatMessage(raw string, instance, remote, key string) (Object, any, error) {
	m, e := decodeChatObject(raw)
	if e != nil {
		return nil, nil, e
	}
	id := str(m, "id")
	if id == "" {
		id = fmt.Sprintf("go:%d:%s:%s", utf8.RuneCountInString(remote), remote, key)
	}
	out := Object{"id": id, "instanceId": instance}
	for _, field := range []string{"key", "pushName", "participant", "messageType", "message", "contextInfo", "source", "messageTimestamp", "sessionId", "status"} {
		out[field] = m[field]
	}
	if from, ok := asObject(m["key"])["fromMe"].(bool); ok && from {
		out["pushName"] = "Você"
	}
	// Compact only this decoded projection, preserving the original JSON
	// in messages and any large integer, caption or mediaUrl it contains.
	if body := asObject(out["message"]); body != nil {
		delete(body, "base64")
		for _, spec := range []struct {
			kind   string
			fields []string
		}{
			{"imageMessage", []string{"caption"}},
			{"videoMessage", []string{"caption"}},
			{"audioMessage", []string{"seconds"}},
			{"stickerMessage", nil},
			{"documentMessage", []string{"caption", "name"}},
			{"documentWithCaptionMessage", []string{"caption", "name"}},
		} {
			if value, found := body[spec.kind]; found && value != nil {
				short := Object{}
				for _, field := range spec.fields {
					if v, ok := asObject(value)[field]; ok {
						short[field] = v
					}
				}
				body[spec.kind] = short
			}
		}
	}
	return out, m["pushName"], nil
}

func (s *Store) findChats(instance string, f chatQuery) ([]Object, error) {
	q := `WITH ranked AS (SELECT remote_jid,ts,id,body,row_number() OVER(PARTITION BY remote_jid ORDER BY ts DESC,rowid DESC) AS rank FROM messages WHERE instance_id=?`
	args := []any{instance}
	if f.remote != "" {
		q += " AND remote_jid=?"
		args = append(args, f.remote)
	}
	if f.start != nil {
		q += " AND ts>=? AND ts<=?"
		args = append(args, *f.start, *f.end)
	}
	q += `),latest AS (SELECT remote_jid,ts,id,body FROM ranked WHERE rank=1),meta AS (SELECT remote_jid,updated_ts,body FROM node_chat_metadata WHERE instance_id=?`
	args = append(args, instance)
	if f.remote != "" {
		q += " AND remote_jid=?"
		args = append(args, f.remote)
	}
	q += `),combined AS (SELECT latest.remote_jid,latest.ts,latest.id AS message_key,latest.body AS message,meta.body AS metadata FROM latest LEFT JOIN meta ON latest.remote_jid=meta.remote_jid`
	if f.start == nil {
		// An explicitly historical extension: migrated conversations that
		// have no messages remain visible in the undated Manager list.
		q += ` UNION ALL SELECT meta.remote_jid,meta.updated_ts,NULL,NULL,meta.body FROM meta WHERE NOT EXISTS(SELECT 1 FROM latest WHERE latest.remote_jid=meta.remote_jid)`
	}
	q += `) SELECT c.remote_jid,c.ts,c.message_key,c.message,c.metadata,contact.body FROM combined c LEFT JOIN node_contact_metadata contact ON contact.instance_id=? AND contact.remote_jid=c.remote_jid ORDER BY c.ts DESC,c.remote_jid`
	args = append(args, instance)
	if f.take > 0 {
		q += " LIMIT ? OFFSET ?"
		args = append(args, f.take, f.skip)
	} else if f.skip > 0 {
		// SQLite/MySQL require LIMIT when OFFSET exists; the maximal
		// signed SQL integer expresses no effective limit.
		if s.db.postgres {
			q += " OFFSET ?"
		} else {
			q += " LIMIT 9223372036854775807 OFFSET ?"
		}
		args = append(args, f.skip)
	}
	rows, e := s.db.Query(q, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Object{}
	now := time.Now().UTC()
	for rows.Next() {
		var remote string
		var ts int64
		var key, raw, meta, contact sql.NullString
		if e = rows.Scan(&remote, &ts, &key, &raw, &meta, &contact); e != nil {
			return nil, e
		}
		row := Object{"id": nil, "remoteJid": remote, "pushName": nil, "profilePicUrl": nil, "updatedAt": nil, "windowStart": nil, "windowExpires": nil, "windowActive": false, "lastMessage": nil, "unreadCount": nil, "isSaved": false, "instanceId": instance}
		var chat, person Object
		if meta.Valid {
			chat, e = decodeChatObject(meta.String)
			if e != nil {
				return nil, e
			}
			// Keep the previously exposed snapshot fields, but keep Chat
			// and Contact source identities distinct as in the Node API.
			for _, field := range []string{"name", "labels", "unreadMessages", "createdAt", "metadataSource"} {
				if v, ok := chat[field]; ok {
					row[field] = v
				}
			}
			row["chatId"] = chat["id"]
			row["unreadCount"] = chat["unreadMessages"]
			if d, er := time.Parse(time.RFC3339Nano, str(chat, "createdAt")); er == nil {
				row["windowStart"] = d.UTC().Format(time.RFC3339Nano)
				exp := d.Add(24 * time.Hour).UTC()
				row["windowExpires"] = exp.Format(time.RFC3339Nano)
				row["windowActive"] = exp.After(now)
			}
		}
		if contact.Valid {
			person, e = decodeChatObject(contact.String)
			if e != nil {
				return nil, e
			}
			row["id"] = person["id"]
			row["isSaved"] = str(person, "id") != ""
			row["profilePicUrl"] = person["profilePicUrl"]
		}
		if raw.Valid {
			message, originalPushName, er := compactChatMessage(raw.String, instance, remote, key.String)
			if er != nil {
				return nil, er
			}
			row["lastMessage"] = message
			row["updatedAt"] = time.Unix(ts, 0).UTC().Format(time.RFC3339)
			// Conversation title must not become "Você" when the last
			// message was outgoing; use original sender/contact data.
			row["pushName"] = originalPushName
		} else if meta.Valid {
			row["updatedAt"] = chat["updatedAt"]
			if row["updatedAt"] == nil && ts > 0 {
				row["updatedAt"] = time.Unix(ts, 0).UTC().Format(time.RFC3339)
			}
		}
		if name := str(person, "pushName"); name != "" {
			row["pushName"] = name
		}
		if strings.HasSuffix(remote, "@g.us") || !raw.Valid {
			if name := str(chat, "name"); name != "" {
				row["pushName"] = name
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
