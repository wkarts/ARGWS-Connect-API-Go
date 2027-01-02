package connect

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type graphIdentity struct{ Phone, Business, Display string }

func (s *Server) graphIdentity(i Instance) (graphIdentity, error) {
	if i.Integration != "WHATSAPP-WHATSMEOW" {
		return graphIdentity{}, ErrUnsupported
	}
	p := digitsPhone(i.Number)
	if p == "" {
		p = digitsPhone(i.OwnerJID)
	}
	if p == "" {
		return graphIdentity{}, bad("Stable phone identity required")
	}
	return graphIdentity{p, p, p}, nil
}
func (s *Server) graphEnabled() bool {
	// Graph is the internal REST-compatible facade, not an optional external integration.
	return true
}

// The local API is native. Imported outbound webhook destinations remain
// disabled until explicitly approved. An intentional instance opt-out is preserved.
func (s *Server) graphState(i Instance) (Object, string, error) {
	var u, raw sql.NullString
	e := s.store.db.QueryRow("SELECT c.url,m.body FROM instances i LEFT JOIN meta_compat c ON c.instance_id=i.id LEFT JOIN manager_settings m ON m.key=? WHERE i.id=?", graphConfigKey(i.ID), i.ID).Scan(&u, &raw)
	if e != nil {
		return nil, "", e
	}
	cfg := Object{"enabled": true}
	if raw.Valid {
		if e = json.Unmarshal([]byte(raw.String), &cfg); e != nil {
			return nil, "", errors.New("invalid Meta compatibility configuration")
		}
		if _, ok := cfg["enabled"].(bool); !ok {
			return nil, "", errors.New("invalid Meta compatibility state")
		}
	}
	return cfg, u.String, nil
}
func graphRequestEnabled(cfg Object) bool {
	if boolv(cfg, "coreDisabled") {
		return false
	}
	if boolv(cfg, "migrationRequiresActivation") {
		// Do not force activation of a migrated webhook to use the local API;
		// preserve a source instance that explicitly disabled compatibility.
		return boolv(cfg, "sourceEnabled")
	}
	return boolv(cfg, "enabled")
}
func (s *Server) graphWebhookURL(i Instance) string {
	cfg, u, e := s.graphState(i)
	if e != nil || !boolv(cfg, "enabled") {
		return ""
	}
	return u
}
func (s *Server) graphConfig(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	id, e := s.graphIdentity(i)
	if e != nil {
		writeError(w, e)
		return
	}
	cfg, u, e := s.graphState(i)
	if e != nil {
		writeError(w, e)
		return
	}
	if r.Method == "PUT" {
		if !s.graphEnabled() {
			writeError(w, conflict("Meta compatibility disabled"))
			return
		}
		var v Object
		if e = decode(w, r, &v); e != nil {
			writeError(w, e)
			return
		}
		if value, ok := v["webhookUrl"]; ok {
			if value == nil {
				u = ""
			} else {
				var yes bool
				u, yes = value.(string)
				if !yes || (u != "" && validURL(u) != nil) {
					writeError(w, bad("Invalid webhook URL"))
					return
				}
			}
		}
		if value, exists := v["enabled"]; exists {
			enabled, ok := value.(bool)
			if !ok {
				writeError(w, bad("enabled must be boolean"))
				return
			}
			cfg["enabled"] = enabled
			if enabled {
				delete(cfg, "migrationRequiresActivation")
				delete(cfg, "coreDisabled")
			} else {
				cfg["coreDisabled"] = true
			}
		}
		raw, e := json.Marshal(cfg)
		if e != nil {
			writeError(w, e)
			return
		}
		tx, e := s.store.db.Begin()
		if e != nil {
			writeError(w, e)
			return
		}
		defer tx.Rollback()
		if _, e = tx.Exec("INSERT INTO meta_compat(instance_id,url) VALUES(?,?) ON CONFLICT(instance_id) DO UPDATE SET url=excluded.url", i.ID, u); e != nil {
			writeError(w, e)
			return
		}
		if _, e = tx.Exec("INSERT INTO manager_settings(key,version,body) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET version=excluded.version,body=excluded.body", graphConfigKey(i.ID), 1, string(raw)); e != nil {
			writeError(w, e)
			return
		}
		if e = tx.Commit(); e != nil {
			writeError(w, e)
			return
		}
		if !graphRequestEnabled(cfg) && s.graphMediaTickets != nil {
			s.graphMediaTickets.revokeInstance(i.ID)
		}
	}
	var webhook any
	if u != "" {
		webhook = u
	}
	write(w, 200, Object{"enabled": graphRequestEnabled(cfg), "webhookEnabled": boolv(cfg, "enabled") && u != "", "instanceName": i.Name, "provider": i.Integration, "phoneNumberId": id.Phone, "businessAccountId": id.Business, "displayPhoneNumber": id.Display, "graphUrl": strings.TrimRight(s.serverURL, "/") + "/graph", "webhookUrl": webhook, "migrationRequiresActivation": boolv(cfg, "migrationRequiresActivation")})
}
func (s *Server) graphAuthorize(r *http.Request) (Instance, error) {
	return s.graphAuthorizeScoped(r, false)
}
func (s *Server) graphAuthorizeScoped(r *http.Request, business bool) (Instance, error) {
	if !s.graphEnabled() {
		return Instance{}, ErrUnsupported
	}
	if !graphVersion.MatchString(r.PathValue("version")) {
		return Instance{}, bad("Invalid Graph version")
	}
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return Instance{}, unauthorized()
	}
	token := strings.TrimPrefix(header, "Bearer ")
	if token == "" {
		return Instance{}, unauthorized()
	}
	instances, e := s.store.List()
	if e != nil {
		return Instance{}, e
	}
	var matches []Instance
	for _, i := range instances {
		if !eq(i.TokenHash, digest(token)) {
			continue
		}
		cfg, _, stateErr := s.graphState(i)
		if stateErr != nil || !graphRequestEnabled(cfg) {
			continue
		}
		id, e := s.graphIdentity(i)
		if e == nil && ((!business && id.Phone == r.PathValue("phoneNumberId")) || (business && id.Business == r.PathValue("businessAccountId"))) {
			matches = append(matches, i)
		}
	}
	if len(matches) != 1 {
		return Instance{}, unauthorized()
	}
	return matches[0], nil
}
func (s *Server) graphSend(w http.ResponseWriter, r *http.Request) {
	i, e := s.graphAuthorize(r)
	if e != nil {
		writeError(w, e)
		return
	}
	engine, e := s.engine(i)
	if e != nil {
		writeError(w, e)
		return
	}
	if engine.State() != "open" {
		writeError(w, ErrDisconnected)
		return
	}
	var v Object
	if e = decode(w, r, &v); e != nil {
		writeError(w, e)
		return
	}
	if product, exists := v["messaging_product"]; exists && product != "whatsapp" {
		writeError(w, bad("messaging_product must be whatsapp"))
		return
	}
	if str(v, "status") == "read" {
		s.graphMarkRead(w, r, i, engine, v)
		return
	}
	number := digitsPhone(str(v, "to"))
	if number == "" {
		writeError(w, bad("Invalid recipient"))
		return
	}
	typ := str(v, "type")
	body := asObject(v[typ])
	if typ == "template" || (typ == "interactive" && str(body, "type") == "flow") {
		s.graphTemplateOrFlow(w, r, i, number, v)
		return
	}
	q := Request{Number: number}
	op := ""
	switch typ {
	case "text":
		op = "sendText"
		q.Text = str(body, "body")
		if q.Text == "" {
			writeError(w, bad("Text required"))
			return
		}
	case "location":
		op = "sendLocation"
		if e = graphLocation(body, &q); e != nil {
			writeError(w, e)
			return
		}
	case "contacts":
		op = "sendContact"
		q.Contact, e = graphContacts(v["contacts"])
		if e != nil {
			writeError(w, e)
			return
		}
	case "interactive":
		if i.Integration != "WHATSAPP-BUSINESS" {
			header := asObject(body["header"])
			if typ := str(header, "type"); typ != "" && typ != "text" {
				writeError(w, ErrUnsupported)
				return
			}
		}
		op, e = graphInteractive(body, &q)
		if e != nil {
			writeError(w, e)
			return
		}
	case "image", "video", "document":
		op = "sendMedia"
		q.MediaType = typ
		q.Media = str(body, "link")
		q.Caption = str(body, "caption")
		q.Filename = str(body, "filename")
		q.MIME = str(body, "mime_type")
	case "audio":
		op = "sendWhatsAppAudio"
		q.Audio = str(body, "link")
		q.MIME = str(body, "mime_type")
		if boolv(body, "voice") {
			q.Intent = "voice_note"
		} else {
			q.Intent = "generic_audio"
		}
	case "sticker":
		op = "sendSticker"
		q.Sticker = str(body, "link")
	case "reaction":
		op = "sendReaction"
		id := str(body, "message_id")
		emoji, ok := body["emoji"].(string)
		if id == "" || !ok {
			writeError(w, bad("reaction.message_id and reaction.emoji are required"))
			return
		}
		q.Key = Object{"id": id, "remoteJid": number + "@s.whatsapp.net", "fromMe": false}
		if i.Integration != "WHATSAPP-BUSINESS" {
			m, x := s.store.Message(i.ID, id, number+"@s.whatsapp.net")
			if x != nil {
				writeError(w, x)
				return
			}
			q.Key = m.Key
		}
		q.Reaction = emoji
	default:
		writeError(w, ErrUnsupported)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if typ == "image" || typ == "video" || typ == "document" || typ == "audio" || typ == "sticker" {
		if str(body, "link") == "" && str(body, "id") != "" {
			if e = s.graphMediaFill(ctx, i, str(body, "id"), &q); e != nil {
				writeError(w, e)
				return
			}
		}
		if e = s.resolveMedia(ctx, &q, op); e != nil {
			writeError(w, e)
			return
		}
	}
	var m Message
	if meta, ok := engine.(*MetaEngine); ok && (typ == "contacts" || typ == "interactive") {
		kind := "contactMessage"
		stored := Object{}
		if typ == "interactive" {
			kind = "interactiveMessage"
		}
		stored[kind] = v[typ]
		payload := Object{"messaging_product": "whatsapp", "to": number, "type": typ, typ: v[typ]}
		m, _, e = meta.sendPayloadResult(ctx, payload, number, kind, stored)
	} else {
		m, e = engine.Send(ctx, op, q)
	}
	if e != nil {
		writeError(w, e)
		return
	}
	m.InstanceID = i.ID
	if e = s.store.SaveMessage(i.ID, m); e != nil {
		write(w, 202, Object{"messaging_product": "whatsapp", "messages": []Object{{"id": str(m.Key, "id")}}, "warning": "Provider accepted; local persistence failed; do not resend"})
		return
	}
	s.mediaQueue(i, m) // only after successful message persistence
	s.enqueue(i, Event{Name: "send.message", Data: m})
	write(w, 200, Object{"messaging_product": "whatsapp", "contacts": []Object{{"input": number, "wa_id": number}}, "messages": []Object{{"id": str(m.Key, "id")}}})
}
func (s *Server) graphEvent(i Instance, e Event) {
	if !s.graphEnabled() {
		return
	}
	if e.Name != "messages.upsert" && e.Name != "messages.update" && e.Name != "messages.delete" {
		return
	}
	u := s.graphWebhookURL(i)
	if u == "" {
		return
	}
	id, err := s.graphIdentity(i)
	if err != nil {
		return
	}
	var data Object
	if e.Name == "messages.upsert" && e.Message != nil {
		data = graphIncoming(i, id, *e.Message)
	} else if e.Name == "messages.update" || e.Name == "messages.delete" {
		statuses := graphStatus(e.Data)
		if len(statuses) > 0 {
			data = Object{"statuses": statuses}
		}
	}
	if data == nil {
		return
	}
	raw, err := json.Marshal(graphEnvelope(id, data))
	if err == nil {
		_ = s.store.Queue(Target{URL: u, Enabled: true}, raw)
	}
}
func fmtTimestamp(t int64) string { return strconv.FormatInt(t, 10) }
