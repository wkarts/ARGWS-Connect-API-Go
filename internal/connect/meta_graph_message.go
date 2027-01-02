package connect

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"time"
)

// A Graph message ID is scoped to the authenticated instance. Refuse
// ambiguous IDs rather than guessing which chat/direction to mark or react to.
func (s *Store) graphMessage(instance, id string) (Message, error) {
	var out Message
	if strings.TrimSpace(id) == "" {
		return out, bad("message_id is required")
	}
	rows, e := s.db.Query("SELECT body FROM messages WHERE instance_id=? AND id=? ORDER BY ts DESC LIMIT 2", instance, id)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	if !rows.Next() {
		if e = rows.Err(); e != nil {
			return out, e
		}
		return out, sql.ErrNoRows
	}
	var raw string
	if e = rows.Scan(&raw); e != nil {
		return out, e
	}
	if e = json.Unmarshal([]byte(raw), &out); e != nil {
		return out, e
	}
	if rows.Next() {
		return Message{}, conflict("Message ID matches multiple chats")
	}
	return out, rows.Err()
}
func (s *Server) graphMarkRead(w http.ResponseWriter, r *http.Request, i Instance, engine Engine, v Object) {
	id := str(v, "message_id")
	m, e := s.store.graphMessage(i.ID, id)
	if e != nil {
		writeError(w, e)
		return
	}
	if boolv(m.Key, "fromMe") {
		writeError(w, bad("Only received messages can be marked read"))
		return
	}
	key := Object{"id": id, "remoteJid": str(m.Key, "remoteJid"), "fromMe": false}
	if p := str(m.Key, "participant"); p != "" {
		key["participant"] = p
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if _, e = engine.Call(ctx, "markMessageAsRead", Object{"readMessages": []any{key}}); e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, Object{"success": true})
}
func graphContacts(raw any) ([]Object, error) {
	rows := objectArray(raw)
	if len(rows) == 0 {
		return nil, bad("contacts must not be empty")
	}
	out := []Object{}
	for _, row := range rows {
		c := asObject(row)
		phones := objectArray(c["phones"])
		if len(phones) == 0 {
			return nil, bad("Each contact requires a name and phone")
		}
		first := asObject(phones[0])
		phone := digitsPhone(str(first, "phone"))
		if phone == "" {
			phone = digitsPhone(str(first, "wa_id"))
		}
		n := asObject(c["name"])
		name := str(n, "formatted_name")
		if name == "" {
			name = strings.TrimSpace(str(n, "first_name") + " " + str(n, "last_name"))
		}
		if name == "" {
			name = phone
		}
		if phone == "" || name == "" {
			return nil, bad("Each contact requires a name and phone")
		}
		contact := Object{"fullName": name, "phoneNumber": phone, "wuid": phone, "organization": str(asObject(c["org"]), "company")}
		if list := objectArray(c["emails"]); len(list) > 0 {
			contact["email"] = str(asObject(list[0]), "email")
		}
		if list := objectArray(c["urls"]); len(list) > 0 {
			contact["url"] = str(asObject(list[0]), "url")
		}
		out = append(out, contact)
	}
	return out, nil
}
func graphInteractive(body Object, q *Request) (string, error) {
	action := asObject(body["action"])
	title, description, footer := str(asObject(body["header"]), "text"), str(asObject(body["body"]), "text"), str(asObject(body["footer"]), "text")
	switch str(body, "type") {
	case "button":
		q.Title = description
		if q.Title == "" {
			q.Title = title
		}
		if q.Title == "" {
			q.Title = "WhatsApp"
		}
		q.Description = title
		q.Footer = footer
		rows := objectArray(action["buttons"])
		if len(rows) == 0 {
			return "", bad("interactive.action.buttons is required")
		}
		for _, raw := range rows {
			b := asObject(raw)
			if str(b, "type") != "reply" {
				return "", ErrUnsupported
			}
			reply := asObject(b["reply"])
			q.Buttons = append(q.Buttons, Object{"type": "reply", "id": str(reply, "id"), "displayText": str(reply, "title")})
		}
		if _, e := buildInteractive(context.Background(), nil, *q, nil); e != nil {
			return "", e
		}
		return "sendButtons", nil
	case "list":
		q.Title = title
		if q.Title == "" {
			q.Title = description
		}
		if q.Title == "" {
			q.Title = "WhatsApp"
		}
		q.Description = description
		q.FooterText = footer
		q.ButtonText = str(action, "button")
		if q.ButtonText == "" {
			q.ButtonText = "Opções"
		}
		for _, raw := range objectArray(action["sections"]) {
			x := asObject(raw)
			rows := []any{}
			for _, v := range objectArray(x["rows"]) {
				r := asObject(v)
				rows = append(rows, Object{"rowId": str(r, "id"), "title": str(r, "title"), "description": str(r, "description")})
			}
			q.Sections = append(q.Sections, Object{"title": str(x, "title"), "rows": rows})
		}
		if _, e := buildList(*q, nil); e != nil {
			return "", e
		}
		return "sendList", nil
	}
	return "", ErrUnsupported
}
func graphLocation(body Object, q *Request) error {
	lat, ok := body["latitude"].(float64)
	lon, ok2 := body["longitude"].(float64)
	if !ok || !ok2 || math.IsNaN(lat) || math.IsNaN(lon) || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return bad("Valid location.latitude and location.longitude are required")
	}
	q.Latitude, q.Longitude = lat, lon
	q.Name, q.Address = str(body, "name"), str(body, "address")
	return nil
}
