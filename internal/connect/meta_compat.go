package connect

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type graphIdentity struct{ Phone, Business, Display string }

func (s *Server) graphIdentity(i Instance) (graphIdentity, error) {
	if i.Integration == metaProvider {
		b, e := s.store.metaGet(i.ID)
		return graphIdentity{b.PhoneID, b.BusinessID, b.Display}, e
	}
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
	return strings.EqualFold(os.Getenv("META_COMPAT_ENABLED"), "true")
}

// Existing installations without a per-instance record retain the global
// facade behavior. An imported or explicitly disabled instance fails closed.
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
	}
	var webhook any
	if u != "" {
		webhook = u
	}
	write(w, 200, Object{"enabled": s.graphEnabled() && boolv(cfg, "enabled"), "instanceName": i.Name, "provider": i.Integration, "phoneNumberId": id.Phone, "businessAccountId": id.Business, "displayPhoneNumber": id.Display, "graphUrl": strings.TrimRight(s.serverURL, "/") + "/graph", "webhookUrl": webhook, "migrationRequiresActivation": boolv(cfg, "migrationRequiresActivation")})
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
		if stateErr != nil || !boolv(cfg, "enabled") {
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
	number := digitsPhone(str(v, "to"))
	if number == "" || str(v, "messaging_product") != "whatsapp" {
		writeError(w, bad("Invalid recipient or messaging_product"))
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
		q.Latitude, _ = body["latitude"].(float64)
		q.Longitude, _ = body["longitude"].(float64)
		q.Name = str(body, "name")
		q.Address = str(body, "address")
	case "image", "video", "document":
		op = "sendMedia"
		q.MediaType = typ
		q.Media = str(body, "link")
		q.Caption = str(body, "caption")
		q.Filename = str(body, "filename")
	case "audio":
		op = "sendWhatsAppAudio"
		q.Audio = str(body, "link")
	case "sticker":
		op = "sendSticker"
		q.Sticker = str(body, "link")
	case "reaction":
		op = "sendReaction"
		q.Key = Object{"id": str(body, "message_id"), "remoteJid": number + "@s.whatsapp.net", "fromMe": false}
		q.Reaction = str(body, "emoji")
	default:
		writeError(w, ErrUnsupported)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if typ == "image" || typ == "video" || typ == "document" || typ == "audio" || typ == "sticker" {
		if e = s.resolveMedia(ctx, &q, op); e != nil {
			writeError(w, e)
			return
		}
	}
	m, e := engine.Send(ctx, op, q)
	if e != nil {
		writeError(w, e)
		return
	}
	m.InstanceID = i.ID
	if e = s.store.SaveMessage(i.ID, m); e != nil {
		write(w, 202, Object{"messaging_product": "whatsapp", "messages": []Object{{"id": str(m.Key, "id")}}, "warning": "Provider accepted; local persistence failed; do not resend"})
		return
	}
	s.enqueue(i, Event{Name: "send.message", Data: m})
	write(w, 200, Object{"messaging_product": "whatsapp", "contacts": []Object{{"input": number, "wa_id": number}}, "messages": []Object{{"id": str(m.Key, "id")}}})
}
func (s *Server) graphEvent(i Instance, e Event) {
	if !s.graphEnabled() || e.Name != "messages.upsert" || e.Message == nil || boolv(e.Message.Key, "fromMe") {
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
	jid := str(e.Message.Key, "remoteJid")
	if !strings.HasSuffix(jid, "@s.whatsapp.net") {
		return
	}
	phone := digitsPhone(jid)
	if phone == "" {
		return
	}
	var v Object
	if json.Unmarshal(e.Message.Message, &v) != nil {
		return
	}
	text := str(v, "conversation")
	if text == "" {
		text = str(asObject(v["extendedTextMessage"]), "text")
	}
	if text == "" {
		return
	}
	change := Object{"messaging_product": "whatsapp", "metadata": Object{"display_phone_number": id.Display, "phone_number_id": id.Phone}, "contacts": []Object{{"wa_id": phone}}, "messages": []Object{{"id": str(e.Message.Key, "id"), "from": phone, "timestamp": fmtTimestamp(e.Message.Timestamp), "type": "text", "text": Object{"body": text}}}}
	raw, _ := json.Marshal(Object{"object": "whatsapp_business_account", "entry": []Object{{"id": id.Business, "changes": []Object{{"field": "messages", "value": change}}}}})
	_ = s.store.Queue(Target{URL: u, Enabled: true}, raw)
}
func fmtTimestamp(t int64) string { return strconv.FormatInt(t, 10) }
