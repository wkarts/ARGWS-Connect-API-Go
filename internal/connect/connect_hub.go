package connect

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Canonical flag takes precedence, including an explicit false. The old
// flag and physical tables remain readable for installed versions.
func connectHubEnabled() bool {
	if raw, ok := os.LookupEnv("CONNECT_HUB_ENABLED"); ok {
		return strings.EqualFold(strings.TrimSpace(raw), "true")
	}
	return strings.EqualFold(strings.TrimSpace(os.Getenv("CHATWOOT_ENABLED")), "true")
}
func (s *Server) cwConfig(id string) (Object, error) {
	var raw string
	e := s.store.db.QueryRow("SELECT cipher FROM chatwoot_config WHERE instance_id=?", id).Scan(&raw)
	if errors.Is(e, sql.ErrNoRows) {
		return Object{"enabled": false}, nil
	}
	if e != nil {
		return nil, e
	}
	return s.bots.decrypt("cw:"+id, raw)
}
func cwPublic(v Object) Object {
	out := Object{}
	for k, x := range v {
		if k == "token" || k == "webhookSecret" {
			value, _ := x.(string)
			out[k+"Configured"] = value != ""
		} else {
			out[k] = x
		}
	}
	return out
}
func cwNumeric(v any) string {
	switch x := v.(type) {
	case string:
		for _, c := range x {
			if c < '0' || c > '9' {
				return ""
			}
		}
		return x
	case float64:
		if x >= 1 && x <= 9e15 && x == float64(int64(x)) {
			return fmt.Sprint(int64(x))
		}
	case int:
		if x > 0 {
			return fmt.Sprint(x)
		}
	}
	return ""
}
func (s *Server) cwRequest(ctx context.Context, cfg Object, method, path string, body Object) (Object, error) {
	endpoint := strings.TrimRight(str(cfg, "url"), "/") + "/api/v1/accounts/" + cwNumeric(cfg["accountId"]) + path
	raw, e := s.botHTTPRequest(ctx, method, endpoint, map[string]string{"api_access_token": str(cfg, "token")}, body)
	if e != nil {
		return nil, e
	}
	return botText(raw)
}
func (s *Server) cwInbox(ctx context.Context, cfg Object) (string, error) {
	v, e := s.cwRequest(ctx, cfg, "GET", "/inboxes", nil)
	if e != nil {
		return "", e
	}
	id := cwNumeric(cfg["inboxId"])
	name := str(cfg, "nameInbox")
	found := ""
	for _, item := range objectArray(v["payload"]) {
		r := asObject(item)
		rid := cwNumeric(r["id"])
		if rid != "" && (id != "" && rid == id || id == "" && name == str(r, "name")) {
			if kind := str(r, "channel_type"); kind != "" && kind != "Channel::Api" {
				return "", errors.New("Connect HUB: use an API inbox for the bridge; WhatsApp channels use native integration")
			}
			if found != "" {
				return "", errors.New("ambiguous inbox")
			}
			found = rid
		}
	}
	if found == "" {
		return "", errors.New("Connect HUB inbox not found")
	}
	return found, nil
}
func (s *Server) cwAction(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/connecthub/webhook/") || strings.HasPrefix(r.URL.Path, "/chatwoot/webhook/") {
		s.cwWebhook(w, r)
		return
	}
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if i.Integration != "WHATSAPP-WHATSMEOW" {
		writeError(w, &ResponseError{409, "WhatsApp instance required"})
		return
	}
	v, e := s.cwConfig(i.ID)
	if e != nil {
		writeError(w, e)
		return
	}
	if r.Method == "POST" {
		var b Object
		if e = decode(w, r, &b); e != nil {
			writeError(w, e)
			return
		}
		if b["enabled"] == nil {
			writeError(w, bad("enabled required"))
			return
		}
		if str(b, "token") == "" {
			delete(b, "token")
		}
		if str(b, "webhookSecret") == "" {
			delete(b, "webhookSecret")
		}
		for _, key := range []string{"tokenConfigured", "webhookSecretConfigured", "webhook_url", "nativeWebhookConfigured"} {
			delete(b, key)
		}
		v = botMerge(v, b)
		if boolv(v, "enabled") {
			if !connectHubEnabled() {
				writeError(w, &ResponseError{409, "Connect HUB disabled by operator"})
				return
			}
			if !approvedBotEndpoint(str(v, "url")) || cwNumeric(v["accountId"]) == "" || str(v, "token") == "" || len(str(v, "webhookSecret")) < 16 {
				writeError(w, bad("Approved URL, account, API token and dedicated webhook secret required"))
				return
			}
			if boolv(v, "autoCreate") || boolv(v, "importContacts") || boolv(v, "importMessages") || boolv(v, "mergeBrazilContacts") {
				writeError(w, &ResponseError{501, "Configure a pre-existing inbox; bulk import and contact merging unsupported"})
				return
			}
			if str(v, "nameInbox") == "" && cwNumeric(v["inboxId"]) == "" {
				v["nameInbox"] = i.Name
			}
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			inbox, e := s.cwInbox(ctx, v)
			cancel()
			if e != nil {
				writeError(w, &ResponseError{502, "Connect HUB inbox verification failed"})
				return
			}
			v["inboxId"] = inbox
			delete(v, "migrationRequiresWebhookSecret")
		}
		cipher, e := s.bots.encrypt("cw:"+i.ID, v)
		if e != nil {
			writeError(w, e)
			return
		}
		_, e = s.store.db.Exec("INSERT INTO chatwoot_config(instance_id,cipher) VALUES(?,?) ON CONFLICT(instance_id) DO UPDATE SET cipher=excluded.cipher", i.ID, cipher)
		if e != nil {
			writeError(w, e)
			return
		}
		out := cwPublic(v)
		out["nativeWebhookConfigured"] = s.graphWebhookURL(i) != ""
		out["webhook_url"] = s.hubCallbackURL(r, i)
		write(w, 201, out)
		return
	}
	out := cwPublic(v)
	out["nativeWebhookConfigured"] = s.graphWebhookURL(i) != ""
	if boolv(v, "enabled") {
		out["webhook_url"] = s.hubCallbackURL(r, i)
	}
	write(w, 200, out)
}
func (s *Server) hubCallbackURL(r *http.Request, i Instance) string {
	prefix := "/connecthub/webhook/"
	if strings.HasPrefix(r.URL.Path, "/chatwoot/") {
		prefix = "/chatwoot/webhook/"
	}
	return strings.TrimRight(s.serverURL, "/") + prefix + url.PathEscape(i.Name)
}
func (s *Server) cwWebhook(w http.ResponseWriter, r *http.Request) {
	if !connectHubEnabled() {
		writeError(w, &ResponseError{409, "Connect HUB disabled"})
		return
	}
	i, e := s.store.Get(r.PathValue("instanceName"))
	if e != nil {
		writeError(w, unauthorized())
		return
	}
	cfg, e := s.cwConfig(i.ID)
	if e != nil || !boolv(cfg, "enabled") || i.Integration != "WHATSAPP-WHATSMEOW" {
		writeError(w, unauthorized())
		return
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if e != nil {
		writeError(w, bad("Invalid Connect HUB webhook"))
		return
	}
	secret := str(cfg, "webhookSecret")
	if len(secret) < 16 {
		writeError(w, unauthorized())
		return
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(raw)
	expected := hex.EncodeToString(mac.Sum(nil))
	signature := r.Header.Get("X-Connect-Hub-Signature")
	if signature == "" {
		signature = r.Header.Get("X-Chatwoot-Signature")
	}
	sig := strings.TrimPrefix(signature, "sha256=")
	// Secret header can be injected by the operator's authenticated gateway. Native signatures require exact raw-body HMAC.
	if !hmac.Equal([]byte(expected), []byte(sig)) && !hmac.Equal([]byte(secret), []byte(r.Header.Get("X-Connect-Webhook-Secret"))) {
		writeError(w, unauthorized())
		return
	}
	var v Object
	if json.Unmarshal(raw, &v) != nil {
		writeError(w, bad("Invalid Connect HUB JSON"))
		return
	}
	if str(v, "event") != "message_created" || str(v, "message_type") != "outgoing" || boolv(v, "private") || strings.HasPrefix(str(v, "source_id"), "WAID:") {
		write(w, 200, Object{"ignored": true})
		return
	}
	conversation := asObject(v["conversation"])
	account := asObject(v["account"])
	inbox := asObject(v["inbox"])
	cid, id := cwNumeric(conversation["id"]), cwNumeric(v["id"])
	if cid == "" || id == "" || cwNumeric(account["id"]) != cwNumeric(cfg["accountId"]) || cwNumeric(inbox["id"]) != cwNumeric(cfg["inboxId"]) {
		writeError(w, &ResponseError{403, "Connect HUB account/inbox mismatch"})
		return
	}
	var jid string
	if e = s.store.db.QueryRow("SELECT jid FROM chatwoot_conversations WHERE instance_id=? AND conversation_id=?", i.ID, cid).Scan(&jid); e != nil || !phoneJID.MatchString(jid) {
		writeError(w, &ResponseError{403, "Conversation not mapped to this instance"})
		return
	}
	if len(objectArray(v["attachments"])) > 0 {
		writeError(w, &ResponseError{501, "Connect HUB attachment delivery is not implemented"})
		return
	}
	text := str(v, "content")
	if text == "" {
		write(w, 200, Object{"ignored": true})
		return
	}
	if len(text) > 32768 {
		writeError(w, bad("Connect HUB message exceeds limit"))
		return
	}
	if boolv(cfg, "signMsg") {
		if name := str(asObject(v["sender"]), "name"); name != "" {
			sep := str(cfg, "signDelimiter")
			if sep == "" {
				sep = "\n"
			}
			text = "*" + name + ":*" + strings.ReplaceAll(sep, "\\n", "\n") + text
		}
	}
	// Claim before send; interrupted/uncertain sends are never automatically repeated.
	res, e := s.store.db.Exec("INSERT OR IGNORE INTO chatwoot_incoming(instance_id,message_id,status) VALUES(?,?,'processing')", i.ID, id)
	if e != nil {
		writeError(w, e)
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		var status string
		_ = s.store.db.QueryRow("SELECT status FROM chatwoot_incoming WHERE instance_id=? AND message_id=?", i.ID, id).Scan(&status)
		if status == "sent" {
			write(w, 200, Object{"duplicate": true})
			return
		}
		writeError(w, &ResponseError{409, "Connect HUB delivery requires verification before retry"})
		return
	}
	engine, e := s.engine(i)
	if e != nil || engine.State() != "open" {
		_, _ = s.store.db.Exec("DELETE FROM chatwoot_incoming WHERE instance_id=? AND message_id=?", i.ID, id)
		writeError(w, ErrDisconnected)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	m, e := engine.Send(ctx, "sendText", Request{Number: jid, Text: text})
	cancel()
	if e != nil {
		_, _ = s.store.db.Exec("UPDATE chatwoot_incoming SET status='failed' WHERE instance_id=? AND message_id=?", i.ID, id)
		writeError(w, e)
		return
	}
	_, _ = s.store.db.Exec("UPDATE chatwoot_incoming SET status='sent' WHERE instance_id=? AND message_id=?", i.ID, id)
	_ = s.store.SaveMessage(i.ID, m)
	s.enqueue(i, Event{Name: "send.message", Data: m, Message: &m})
	write(w, 200, Object{"sent": true, "messageId": str(m.Key, "id")})
}
func (s *Server) cwQueue(i Instance, m Message) {
	if !connectHubEnabled() || !phoneJID.MatchString(str(m.Key, "remoteJid")) || messageText(m) == "" || time.Since(time.Unix(m.Timestamp, 0)) > 5*time.Minute {
		return
	}
	cfg, e := s.cwConfig(i.ID)
	if e != nil || !boolv(cfg, "enabled") || botIgnored(cfg, str(m.Key, "remoteJid")) {
		return
	}
	_, _ = s.store.db.Exec("INSERT OR IGNORE INTO chatwoot_jobs(instance_id,jid,message_id,status,created) SELECT ?,?,?,'queued',? WHERE (SELECT count(*) FROM chatwoot_jobs WHERE status IN ('queued','processing'))<500", i.ID, str(m.Key, "remoteJid"), str(m.Key, "id"), time.Now().Unix())
}
func (s *Server) cwDeliver(ctx context.Context, i Instance, m Message) error {
	cfg, e := s.cwConfig(i.ID)
	if e != nil || !boolv(cfg, "enabled") {
		return ErrUnsupported
	}
	jid := str(m.Key, "remoteJid")
	if botIgnored(cfg, jid) {
		return ErrUnsupported
	}
	phone := strings.TrimSuffix(jid, "@s.whatsapp.net")
	inbox := cwNumeric(cfg["inboxId"])
	if inbox == "" {
		return ErrUnsupported
	}
	// Search exact contact. Never merge contacts or select an ambiguous phone.
	contacts, e := s.cwRequest(ctx, cfg, "GET", "/contacts/search?q="+url.QueryEscape("+"+phone), nil)
	if e != nil {
		return e
	}
	contactID := ""
	for _, item := range objectArray(contacts["payload"]) {
		v := asObject(item)
		if str(v, "phone_number") == "+"+phone || str(v, "identifier") == jid {
			id := cwNumeric(v["id"])
			if contactID != "" && contactID != id {
				return errors.New("Ambiguous Connect HUB contact")
			}
			contactID = id
		}
	}
	if contactID == "" {
		name := m.PushName
		if name == "" {
			name = phone
		}
		v, e := s.cwRequest(ctx, cfg, "POST", "/contacts", Object{"inbox_id": inbox, "name": name, "identifier": jid, "phone_number": "+" + phone})
		if e != nil {
			return e
		}
		p := asObject(v["payload"])
		contactID = cwNumeric(p["id"])
		if contactID == "" {
			contactID = cwNumeric(asObject(p["contact"])["id"])
		}
		if contactID == "" {
			contactID = cwNumeric(v["id"])
		}
	}
	if contactID == "" {
		return errors.New("Connect HUB contact unconfirmed")
	}
	convs, e := s.cwRequest(ctx, cfg, "GET", "/contacts/"+contactID+"/conversations", nil)
	if e != nil {
		return e
	}
	cid := ""
	for _, item := range objectArray(convs["payload"]) {
		v := asObject(item)
		if cwNumeric(v["inbox_id"]) == inbox && (str(v, "status") != "resolved" || boolv(cfg, "reopenConversation")) {
			cid = cwNumeric(v["id"])
			if cid != "" {
				break
			}
		}
	}
	if cid == "" {
		data := Object{"contact_id": contactID, "inbox_id": inbox}
		if boolv(cfg, "conversationPending") {
			data["status"] = "pending"
		}
		v, e := s.cwRequest(ctx, cfg, "POST", "/conversations", data)
		if e != nil {
			return e
		}
		cid = cwNumeric(v["id"])
		if cid == "" {
			cid = cwNumeric(asObject(v["payload"])["id"])
		}
	}
	if cid == "" {
		return errors.New("Connect HUB conversation unconfirmed")
	}
	_, e = s.store.db.Exec("INSERT INTO chatwoot_conversations(instance_id,jid,conversation_id) VALUES(?,?,?) ON CONFLICT(instance_id,jid) DO UPDATE SET conversation_id=excluded.conversation_id", i.ID, jid, cid)
	if e != nil {
		return e
	}
	direction := "incoming"
	if boolv(m.Key, "fromMe") {
		direction = "outgoing"
	}
	_, e = s.cwRequest(ctx, cfg, "POST", "/conversations/"+cid+"/messages", Object{"content": messageText(m), "message_type": direction, "private": false, "source_id": "WAID:" + str(m.Key, "id")})
	return e
}
func (s *Server) cwWorker() {
	defer s.wg.Done()
	_, _ = s.store.db.Exec("UPDATE chatwoot_jobs SET status='interrupted' WHERE status='processing'")
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			if !connectHubEnabled() {
				continue
			}
			var instance, jid, id string
			var ts int64
			if s.store.db.QueryRow("SELECT instance_id,jid,message_id,created FROM chatwoot_jobs WHERE status='queued' ORDER BY created LIMIT 1").Scan(&instance, &jid, &id, &ts) != nil {
				continue
			}
			res, e := s.store.db.Exec("UPDATE chatwoot_jobs SET status='processing' WHERE instance_id=? AND jid=? AND message_id=? AND status='queued'", instance, jid, id)
			if e != nil {
				continue
			}
			n, _ := res.RowsAffected()
			if n != 1 {
				continue
			}
			status := "expired"
			if time.Since(time.Unix(ts, 0)) < 5*time.Minute {
				i, e := scanInstance(s.store.db.QueryRow("SELECT "+cols+" FROM instances WHERE id=?", instance))
				if e == nil {
					m, e := s.store.Message(instance, id, jid)
					if e == nil {
						ctx, cancel := context.WithTimeout(s.ctx, 90*time.Second)
						e = s.cwDeliver(ctx, i, m)
						cancel()
						status = "completed"
						if e != nil {
							status = "failed"
						}
					}
				}
			}
			_, _ = s.store.db.Exec("UPDATE chatwoot_jobs SET status=? WHERE instance_id=? AND jid=? AND message_id=?", status, instance, jid, id)
		}
	}
}
