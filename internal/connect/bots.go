package connect

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

var botProviders = []string{"n8n", "flowise", "dify", "connectAI", "connectBot", "typebot", "openai"}

func isBotProvider(p string) bool {
	for _, v := range botProviders {
		if p == v {
			return true
		}
	}
	return false
}
func botsEnabled() bool { return strings.EqualFold(os.Getenv("CHATBOT_ENABLED"), "true") }

type BotRuntime struct {
	s       *Server
	mu      sync.Mutex
	request botRequester
}

func newBots(s *Server) *BotRuntime { return &BotRuntime{s: s, request: s.botHTTPRequest} }

type botConfig struct {
	id, instance, provider string
	data                   Object
	enabled                bool
}
type botSession struct {
	id, bot, provider, jid, remote, status string
	updated                                int64
	history                                []Object
}

func (b *BotRuntime) decrypt(aad, cipher string) (Object, error) {
	raw, e := b.s.store.openValue(aad, cipher)
	if e != nil {
		return nil, e
	}
	v := Object{}
	e = json.Unmarshal([]byte(raw), &v)
	return v, e
}
func (b *BotRuntime) encrypt(aad string, v any) (string, error) {
	raw, e := json.Marshal(v)
	if e != nil {
		return "", e
	}
	return b.s.store.seal(aad, string(raw))
}
func scanBot(r interface{ Scan(...any) error }, b *BotRuntime) (botConfig, error) {
	var c botConfig
	var cipher string
	e := r.Scan(&c.id, &c.instance, &c.provider, &c.enabled, &cipher)
	if e == nil {
		c.data, e = b.decrypt("bot:"+c.id, cipher)
	}
	return c, e
}
func (b *BotRuntime) bot(instance, provider, id string) (botConfig, error) {
	return scanBot(b.s.store.db.QueryRow("SELECT id,instance_id,provider,enabled,cipher FROM bot_configs WHERE instance_id=? AND provider=? AND id=?", instance, provider, id), b)
}
func (b *BotRuntime) bots(instance, provider string, enabledOnly bool) ([]botConfig, error) {
	q := "SELECT id,instance_id,provider,enabled,cipher FROM bot_configs WHERE instance_id=? AND (?='' OR provider=?)"
	if enabledOnly {
		q += " AND enabled=1"
	}
	q += " ORDER BY created,id LIMIT 100"
	rows, e := b.s.store.db.Query(q, instance, provider, provider)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []botConfig{}
	for rows.Next() {
		c, e := scanBot(rows, b)
		if e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func publicBot(c botConfig) Object {
	out := Object{"id": c.id, "instanceId": c.instance, "provider": c.provider, "enabled": c.enabled, "runtimeEnabled": botsEnabled()}
	for k, v := range c.data {
		switch k {
		case "apiKey", "basicAuthPass", "basicAuthPassword", "callbackToken":
			value, _ := v.(string)
			out[k+"Configured"] = value != ""
		default:
			out[k] = v
		}
	}
	return out
}
func botDefaults() Object {
	return Object{"expire": 300, "keywordFinish": "bye", "delayMessage": 0, "unknownMessage": "", "listeningFromMe": false, "stopBotFromMe": false, "keepOpen": true, "debounceTime": 0, "ignoreJids": []string{}, "splitMessages": false, "timePerChar": 0, "fallbackId": ""}
}
func (b *BotRuntime) settings(instance, provider string) (Object, error) {
	var cipher string
	e := b.s.store.db.QueryRow("SELECT cipher FROM bot_settings WHERE instance_id=? AND provider=?", instance, provider).Scan(&cipher)
	if errors.Is(e, sql.ErrNoRows) {
		return botDefaults(), nil
	}
	if e != nil {
		return nil, e
	}
	return b.decrypt("botsettings:"+instance+":"+provider, cipher)
}
func (b *BotRuntime) saveSettings(instance, provider string, v Object) error {
	cipher, e := b.encrypt("botsettings:"+instance+":"+provider, v)
	if e != nil {
		return e
	}
	_, e = b.s.store.db.Exec("INSERT INTO bot_settings(instance_id,provider,cipher) VALUES(?,?,?) ON CONFLICT(instance_id,provider) DO UPDATE SET cipher=excluded.cipher", instance, provider, cipher)
	return e
}
func botMerge(old, v Object) Object {
	out := Object{}
	for k, x := range old {
		out[k] = x
	}
	for k, x := range v {
		if x != nil {
			out[k] = x
		}
	}
	return out
}
func validCommon(v Object) error {
	if boolv(v, "speechToText") {
		return &ResponseError{501, "Automatic chatbot speech transcription is not implemented; use the dedicated speech API"}
	}
	for _, key := range []string{"listeningFromMe", "stopBotFromMe"} {
		if boolv(v, key) {
			return &ResponseError{501, "Outbound-trigger options unavailable; automated replies never process own messages"}
		}
	}
	if intv(v, "debounceTime") != 0 {
		return &ResponseError{501, "Debounce batching is not implemented; use zero"}
	}
	if intv(v, "delayMessage") < 0 || intv(v, "delayMessage") > 30000 || intv(v, "timePerChar") < 0 || intv(v, "timePerChar") > 1000 || intv(v, "expire") < 0 || intv(v, "expire") > 525600 {
		return bad("Invalid chatbot timing")
	}
	if len(list(v, "ignoreJids")) > 1000 || len(str(v, "keywordFinish")) > 256 || len(str(v, "unknownMessage")) > 4000 {
		return bad("Chatbot settings exceed limit")
	}
	return nil
}
func (b *BotRuntime) validate(c botConfig) error {
	v := c.data
	if e := validCommon(v); e != nil {
		return e
	}
	if c.enabled && !botsEnabled() {
		return &ResponseError{409, "Chatbot automation disabled by operator"}
	}
	trigger := str(v, "triggerType")
	switch trigger {
	case "all", "none":
	case "keyword":
		value, operator := str(v, "triggerValue"), str(v, "triggerOperator")
		if value == "" || len(value) > 500 {
			return bad("Keyword trigger required")
		}
		switch operator {
		case "equals", "contains", "startsWith", "endsWith":
		case "regex":
			if _, e := regexp.Compile(value); e != nil {
				return bad("Invalid trigger expression")
			}
		default:
			return bad("Invalid trigger operator")
		}
	case "advanced":
		return &ResponseError{501, "Advanced trigger expression unsupported"}
	default:
		return bad("Trigger type required")
	}
	endpoint := ""
	switch c.provider {
	case "n8n":
		endpoint = str(v, "webhookUrl")
	case "flowise", "connectBot":
		endpoint = str(v, "apiUrl")
	case "connectAI":
		endpoint = str(v, "agentUrl")
		if str(v, "apiKey") == "" {
			return bad("ConnectAI API key required")
		}
	case "dify":
		endpoint = str(v, "apiUrl")
		if str(v, "apiKey") == "" {
			return bad("Dify API key required")
		}
		switch str(v, "botType") {
		case "chatBot", "agent", "textGenerator", "workflow":
		default:
			return bad("Invalid Dify botType")
		}
	case "typebot":
		endpoint = str(v, "url")
		if !namePattern.MatchString(str(v, "typebot")) {
			return bad("Typebot identifier required")
		}
	case "openai":
		if str(v, "botType") != "chatCompletion" || str(v, "functionUrl") != "" {
			return &ResponseError{501, "Only OpenAI chatCompletion without arbitrary tools is supported"}
		}
		if str(v, "model") == "" || len(str(v, "model")) > 200 || intv(v, "maxTokens") > 8192 {
			return bad("Invalid OpenAI model or token limit")
		}
		cred, e := b.credential(c.instance, str(v, "openaiCredsId"))
		if e != nil || str(cred, "apiKey") == "" {
			return bad("Configured OpenAI credential required in this instance")
		}
	}
	if c.provider != "openai" && !approvedBotEndpoint(endpoint) {
		return bad("Chatbot URL not in operator allowlist")
	}
	if str(v, "callbackToken") != "" && (!approvedBotEndpoint(str(v, "callbackServerURL"))) {
		return bad("Callback server must be explicitly approved")
	}
	return nil
}
func (b *BotRuntime) credential(instance, id string) (Object, error) {
	var cipher string
	e := b.s.store.db.QueryRow("SELECT cipher FROM bot_credentials WHERE instance_id=? AND id=?", instance, id).Scan(&cipher)
	if e != nil {
		return nil, e
	}
	return b.decrypt("botcred:"+id, cipher)
}
func (b *BotRuntime) openaiCreds(w http.ResponseWriter, r *http.Request, i Instance, op string) {
	id := r.PathValue("openaiCredsId")
	if op == "getModels" {
		id = r.URL.Query().Get("openaiCredsId")
		if id == "" {
			cfg, _ := b.settings(i.ID, "openai")
			id = str(cfg, "openaiCredsId")
		}
		creds, e := b.credential(i.ID, id)
		if e != nil {
			writeError(w, e)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		raw, e := b.request(ctx, "GET", "https://api.openai.com/v1/models", map[string]string{"Authorization": "Bearer " + str(creds, "apiKey")}, nil)
		if e != nil {
			writeError(w, e)
			return
		}
		v, e := botText(raw)
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, v["data"])
		return
	}
	if r.Method == "POST" {
		var v Object
		if e := decode(w, r, &v); e != nil {
			writeError(w, e)
			return
		}
		name, key := str(v, "name"), str(v, "apiKey")
		if name == "" || len(name) > 128 || key == "" || len(key) > 4096 {
			writeError(w, bad("Name and API key required"))
			return
		}
		id = uuid.NewString()
		cipher, e := b.encrypt("botcred:"+id, Object{"name": name, "apiKey": key})
		if e != nil {
			writeError(w, e)
			return
		}
		_, e = b.s.store.db.Exec("INSERT INTO bot_credentials(id,instance_id,cipher) VALUES(?,?,?)", id, i.ID, cipher)
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 201, Object{"id": id, "name": name, "apiKeyConfigured": true, "instanceId": i.ID})
		return
	}
	if r.Method == "DELETE" {
		configs, e := b.bots(i.ID, "openai", false)
		if e != nil {
			writeError(w, e)
			return
		}
		for _, c := range configs {
			if str(c.data, "openaiCredsId") == id {
				writeError(w, &ResponseError{409, "Credential is referenced by a chatbot"})
				return
			}
		}
		v, e := b.s.store.db.Exec("DELETE FROM bot_credentials WHERE instance_id=? AND id=?", i.ID, id)
		if e != nil {
			writeError(w, e)
			return
		}
		n, _ := v.RowsAffected()
		if n != 1 {
			writeError(w, sql.ErrNoRows)
			return
		}
		write(w, 200, Object{"id": id, "deleted": true})
		return
	}
	rows, e := b.s.store.db.Query("SELECT id,cipher FROM bot_credentials WHERE instance_id=?", i.ID)
	if e != nil {
		writeError(w, e)
		return
	}
	defer rows.Close()
	v := []Object{}
	for rows.Next() {
		var id, cipher string
		if rows.Scan(&id, &cipher) == nil {
			d, e := b.decrypt("botcred:"+id, cipher)
			if e != nil {
				writeError(w, e)
				return
			}
			v = append(v, Object{"id": id, "name": str(d, "name"), "apiKeyConfigured": str(d, "apiKey") != "", "instanceId": i.ID})
		}
	}
	write(w, 200, v)
}
func (b *BotRuntime) getSession(instance, jid string) (botSession, error) {
	var s botSession
	var cipher string
	e := b.s.store.db.QueryRow("SELECT id,bot_id,provider,jid,remote_session,status,updated,history_cipher FROM bot_sessions WHERE instance_id=? AND jid=?", instance, jid).Scan(&s.id, &s.bot, &s.provider, &s.jid, &s.remote, &s.status, &s.updated, &cipher)
	if e == nil && cipher != "" {
		raw, x := b.s.store.openValue("botsession:"+s.id, cipher)
		if x != nil {
			return s, x
		}
		e = json.Unmarshal([]byte(raw), &s.history)
	}
	return s, e
}
func (b *BotRuntime) saveSession(instance string, s botSession) error {
	cipher, e := b.encrypt("botsession:"+s.id, s.history)
	if e != nil {
		return e
	}
	_, e = b.s.store.db.Exec("INSERT INTO bot_sessions(id,instance_id,bot_id,provider,jid,remote_session,status,updated,history_cipher) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(instance_id,jid) DO UPDATE SET id=excluded.id,bot_id=excluded.bot_id,provider=excluded.provider,remote_session=excluded.remote_session,status=excluded.status,updated=excluded.updated,history_cipher=excluded.history_cipher", s.id, instance, s.bot, s.provider, s.jid, s.remote, s.status, time.Now().Unix(), cipher)
	return e
}
func botID(r *http.Request, p string) string {
	if p == "openai" {
		return r.PathValue("openaiBotId")
	}
	return r.PathValue(p + "Id")
}
func (b *BotRuntime) action(w http.ResponseWriter, r *http.Request) {
	i, e := b.s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if i.Integration != "WHATSAPP-WHATSMEOW" {
		writeError(w, &ResponseError{409, "WhatsApp instance required"})
		return
	}
	parts := strings.Split(r.URL.Path, "/")
	provider, op := parts[1], parts[2]
	id := botID(r, provider)
	if provider == "openai" && (op == "creds" || op == "getModels") {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.openaiCreds(w, r, i, op)
		return
	}
	if op == "start" {
		b.startTypebot(w, r, i)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch op {
	case "create", "update":
		c := botConfig{id: uuid.NewString(), instance: i.ID, provider: provider, data: botDefaults()}
		if op == "update" {
			c, e = b.bot(i.ID, provider, id)
			if e != nil {
				writeError(w, e)
				return
			}
		} else {
			cfg, e := b.settings(i.ID, provider)
			if e != nil {
				writeError(w, e)
				return
			}
			c.data = cfg
		}
		var v Object
		if e = decode(w, r, &v); e != nil {
			writeError(w, e)
			return
		}
		if op == "create" {
			if enabled, ok := v["enabled"].(bool); ok {
				c.enabled = enabled
			} else {
				writeError(w, bad("enabled required"))
				return
			}
		} else if v["enabled"] != nil {
			c.enabled = boolv(v, "enabled")
		}
		// Preserve masked fields omitted or empty on edit. Explicit rotation uses a new value.
		for _, k := range []string{"apiKey", "basicAuthPass", "callbackToken"} {
			if op == "update" && str(v, k) == "" {
				delete(v, k)
			}
		}
		if x := str(v, "basicAuthPassword"); x != "" {
			v["basicAuthPass"] = x
		}
		delete(v, "basicAuthPassword")
		if !b.s.admin(r) && str(v, "callbackToken") != "" {
			writeError(w, &ResponseError{403, "Callback credential requires global operator"})
			return
		}
		allowed := map[string]bool{"enabled": true, "description": true, "expire": true, "keywordFinish": true, "delayMessage": true, "unknownMessage": true, "listeningFromMe": true, "stopBotFromMe": true, "keepOpen": true, "debounceTime": true, "ignoreJids": true, "splitMessages": true, "timePerChar": true, "triggerType": true, "triggerOperator": true, "triggerValue": true, "webhookUrl": true, "basicAuthUser": true, "basicAuthPass": true, "apiUrl": true, "apiKey": true, "botType": true, "agentUrl": true, "url": true, "typebot": true, "openaiCredsId": true, "assistantId": true, "functionUrl": true, "model": true, "systemMessages": true, "assistantMessages": true, "userMessages": true, "maxTokens": true, "callbackToken": true, "callbackServerURL": true}
		for k := range v {
			if !allowed[k] {
				delete(v, k)
			}
		}
		c.data = botMerge(c.data, v)
		c.data["enabled"] = c.enabled
		if e = b.validate(c); e != nil {
			writeError(w, e)
			return
		}
		if c.enabled && boolv(c.data, "migrationRequiresActivation") {
			settings, x := b.settings(i.ID, provider)
			if x != nil {
				writeError(w, x)
				return
			}
			if x = validCommon(botMerge(settings, c.data)); x != nil {
				writeError(w, x)
				return
			}
		}
		if c.enabled && str(c.data, "triggerType") == "all" {
			cs, e := b.bots(i.ID, "", true)
			if e != nil {
				writeError(w, e)
				return
			}
			for _, existing := range cs {
				if existing.id != c.id && str(existing.data, "triggerType") == "all" {
					writeError(w, &ResponseError{409, "One all-message automation per instance avoids duplicate responses"})
					return
				}
			}
		}
		if c.enabled {
			delete(c.data, "migrationRequiresActivation")
		}
		cipher, e := b.encrypt("bot:"+c.id, c.data)
		if e != nil {
			writeError(w, e)
			return
		}
		status := 201
		if op == "create" {
			_, e = b.s.store.db.Exec("INSERT INTO bot_configs(id,instance_id,provider,enabled,cipher,created) VALUES(?,?,?,?,?,?)", c.id, i.ID, provider, c.enabled, cipher, time.Now().Unix())
		} else {
			status = 200
			_, e = b.s.store.db.Exec("UPDATE bot_configs SET enabled=?,cipher=? WHERE id=? AND instance_id=? AND provider=?", c.enabled, cipher, id, i.ID, provider)
		}
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, status, publicBot(c))
	case "find":
		cs, e := b.bots(i.ID, provider, false)
		if e != nil {
			writeError(w, e)
			return
		}
		out := []Object{}
		for _, c := range cs {
			out = append(out, publicBot(c))
		}
		write(w, 200, out)
	case "fetch":
		c, e := b.bot(i.ID, provider, id)
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, publicBot(c))
	case "delete":
		tx, e := b.s.store.db.Begin()
		if e != nil {
			writeError(w, e)
			return
		}
		defer tx.Rollback()
		res, e := tx.Exec("DELETE FROM bot_configs WHERE instance_id=? AND provider=? AND id=?", i.ID, provider, id)
		if e != nil {
			writeError(w, e)
			return
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			writeError(w, sql.ErrNoRows)
			return
		}
		if e = tx.Commit(); e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, Object{"id": id, "deleted": true})
	case "fetchSettings", "settings", "ignoreJid":
		v, e := b.settings(i.ID, provider)
		if e != nil {
			writeError(w, e)
			return
		}
		if op == "settings" {
			var x Object
			if e = decode(w, r, &x); e != nil {
				writeError(w, e)
				return
			}
			for _, k := range []string{"botIdFallback", provider + "IdFallback"} {
				if x[k] != nil {
					x["fallbackId"] = x[k]
				}
			}
			allowed := map[string]bool{"expire": true, "keywordFinish": true, "delayMessage": true, "unknownMessage": true, "listeningFromMe": true, "stopBotFromMe": true, "keepOpen": true, "debounceTime": true, "ignoreJids": true, "splitMessages": true, "timePerChar": true, "fallbackId": true, "openaiCredsId": true, "speechToText": true}
			for k := range x {
				if !allowed[k] {
					delete(x, k)
				}
			}
			v = botMerge(v, x)
			if e = validCommon(v); e != nil {
				writeError(w, e)
				return
			}
			if id := str(v, "fallbackId"); id != "" {
				if _, e = b.bot(i.ID, provider, id); e != nil {
					writeError(w, bad("Fallback must belong to the instance/provider"))
					return
				}
			}
			if e = b.saveSettings(i.ID, provider, v); e != nil {
				writeError(w, e)
				return
			}
		} else if op == "ignoreJid" {
			var x Object
			if e = decode(w, r, &x); e != nil {
				writeError(w, e)
				return
			}
			j, act := str(x, "remoteJid"), str(x, "action")
			if !phoneJID.MatchString(j) || act != "add" && act != "remove" {
				writeError(w, bad("Valid individual phone JID and action required"))
				return
			}
			out := []string{}
			seen := false
			for _, old := range list(v, "ignoreJids") {
				if old == j {
					seen = true
					if act == "remove" {
						continue
					}
				}
				out = append(out, old)
			}
			if act == "add" && !seen {
				out = append(out, j)
			}
			v["ignoreJids"] = out
			if e = b.saveSettings(i.ID, provider, v); e != nil {
				writeError(w, e)
				return
			}
			write(w, 200, Object{"ignoreJids": out})
			return
		}
		if id := str(v, "fallbackId"); id != "" {
			if c, e := b.bot(i.ID, provider, id); e == nil {
				v["fallback"] = publicBot(c)
			}
		}
		write(w, 200, v)
	case "fetchSessions":
		if _, e = b.bot(i.ID, provider, id); e != nil {
			writeError(w, e)
			return
		}
		rows, e := b.s.store.db.Query("SELECT id,jid,remote_session,status,updated FROM bot_sessions WHERE instance_id=? AND provider=? AND bot_id=? ORDER BY updated DESC LIMIT 100", i.ID, provider, id)
		if e != nil {
			writeError(w, e)
			return
		}
		defer rows.Close()
		out := []Object{}
		for rows.Next() {
			var sid, j, remote, status string
			var ts int64
			if rows.Scan(&sid, &j, &remote, &status, &ts) == nil {
				out = append(out, Object{"id": sid, "remoteJid": j, "sessionId": remote, "status": status, "botId": id, "instanceId": i.ID, "type": provider, "awaitUser": status == "opened", "updatedAt": time.Unix(ts, 0).UTC().Format(time.RFC3339Nano)})
			}
		}
		write(w, 200, out)
	case "changeStatus":
		var v Object
		if e = decode(w, r, &v); e != nil {
			writeError(w, e)
			return
		}
		j, status := str(v, "remoteJid"), str(v, "status")
		if !phoneJID.MatchString(j) {
			writeError(w, bad("Valid individual phone JID required"))
			return
		}
		if status == "delete" {
			_, e = b.s.store.db.Exec("DELETE FROM bot_sessions WHERE instance_id=? AND provider=? AND jid=?", i.ID, provider, j)
		} else if status == "opened" || status == "closed" || status == "paused" {
			_, e = b.s.store.db.Exec("UPDATE bot_sessions SET status=?,updated=? WHERE instance_id=? AND provider=? AND jid=?", status, time.Now().Unix(), i.ID, provider, j)
		} else {
			writeError(w, bad("Invalid session status"))
			return
		}
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, Object{"bot": Object{"remoteJid": j, "status": status}})
	default:
		writeError(w, ErrUnsupported)
	}
}
func botTrigger(c botConfig, text string) bool {
	switch str(c.data, "triggerType") {
	case "all":
		return true
	case "none":
		return false
	case "keyword":
		value := str(c.data, "triggerValue")
		switch str(c.data, "triggerOperator") {
		case "equals":
			return strings.EqualFold(text, value)
		case "contains":
			return strings.Contains(strings.ToLower(text), strings.ToLower(value))
		case "startsWith":
			return strings.HasPrefix(strings.ToLower(text), strings.ToLower(value))
		case "endsWith":
			return strings.HasSuffix(strings.ToLower(text), strings.ToLower(value))
		case "regex":
			ok, _ := regexp.MatchString(value, text)
			return ok
		}
	}
	return false
}
func botIgnored(v Object, jid string) bool {
	for _, j := range list(v, "ignoreJids") {
		if j == jid {
			return true
		}
	}
	return false
}
func messageText(m Message) string {
	var v Object
	if json.Unmarshal(m.Message, &v) != nil {
		return ""
	}
	if x := str(v, "conversation"); x != "" {
		return x
	}
	return str(asObject(v["extendedTextMessage"]), "text")
}
func (b *BotRuntime) enqueue(i Instance, m Message) {
	if !botsEnabled() || i.Integration != "WHATSAPP-WHATSMEOW" || boolv(m.Key, "fromMe") || !phoneJID.MatchString(str(m.Key, "remoteJid")) || time.Since(time.Unix(m.Timestamp, 0)) > 5*time.Minute || m.Timestamp > time.Now().Add(time.Minute).Unix() || messageText(m) == "" {
		return
	}
	var n int
	if b.s.store.db.QueryRow("SELECT count(*) FROM bot_configs WHERE instance_id=? AND enabled=1", i.ID).Scan(&n) != nil || n == 0 {
		return
	}
	// An INSERT from the unique inbound message key ensures duplicates do not trigger twice.
	_, _ = b.s.store.db.Exec("INSERT OR IGNORE INTO bot_jobs(instance_id,jid,message_id,status,created) SELECT ?,?,?, 'queued',? WHERE (SELECT count(*) FROM bot_jobs WHERE status IN ('queued','processing'))<500", i.ID, str(m.Key, "remoteJid"), str(m.Key, "id"), time.Now().Unix())
}
func (b *BotRuntime) choose(i Instance, jid, text string) (botConfig, botSession, error) {
	session, e := b.getSession(i.ID, jid)
	if e == nil {
		if session.status != "opened" {
			return botConfig{}, session, ErrUnsupported
		}
		c, e := b.bot(i.ID, session.provider, session.bot)
		if e != nil || !c.enabled {
			return c, session, ErrUnsupported
		}
		cfg, _ := b.settings(i.ID, c.provider)
		c.data = botMerge(cfg, c.data)
		if botIgnored(c.data, jid) || botIgnored(cfg, jid) {
			return c, session, ErrUnsupported
		}
		if finish := str(c.data, "keywordFinish"); finish != "" && strings.EqualFold(strings.TrimSpace(text), finish) {
			session.status = "closed"
			_ = b.saveSession(i.ID, session)
			return c, session, ErrUnsupported
		}
		if expire := intv(c.data, "expire"); expire > 0 && time.Since(time.Unix(session.updated, 0)) > time.Duration(expire)*time.Minute {
			session.remote = jid
			session.history = nil
			session.id = uuid.NewString()
		}
		return c, session, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return botConfig{}, session, e
	}
	cs, e := b.bots(i.ID, "", true)
	if e != nil {
		return botConfig{}, session, e
	}
	var choice *botConfig
	// Match explicit keyword first, then all, then explicitly configured fallback. At most one provider receives the message.
	for _, pass := range []string{"keyword", "all", "fallback"} {
		for _, c := range cs {
			cfg, e := b.settings(i.ID, c.provider)
			if e != nil {
				continue
			}
			if botIgnored(cfg, jid) || botIgnored(c.data, jid) {
				continue
			}
			if pass == "fallback" {
				if str(cfg, "fallbackId") != c.id {
					continue
				}
			} else if str(c.data, "triggerType") != pass || !botTrigger(c, text) {
				continue
			}
			c.data = botMerge(cfg, c.data)
			choice = &c
			break
		}
		if choice != nil {
			break
		}
	}
	if choice == nil {
		return botConfig{}, session, ErrUnsupported
	}
	return *choice, botSession{id: uuid.NewString(), bot: choice.id, provider: choice.provider, jid: jid, remote: jid, status: "opened"}, nil
}
func (b *BotRuntime) sendReply(ctx context.Context, i Instance, jid, text string, cfg Object) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	engine, e := b.s.engine(i)
	if e != nil {
		return "", e
	}
	if engine.State() != "open" {
		return "", ErrDisconnected
	}
	parts := []string{text}
	if boolv(cfg, "splitMessages") {
		parts = strings.SplitN(text, "\n\n", 5)
	}
	sent := ""
	for _, part := range parts {
		if strings.TrimSpace(part) == "" {
			continue
		}
		delay := intv(cfg, "delayMessage") + len([]rune(part))*intv(cfg, "timePerChar")
		if delay > 30000 {
			delay = 30000
		}
		if delay > 0 {
			select {
			case <-ctx.Done():
				return sent, ctx.Err()
			case <-time.After(time.Duration(delay) * time.Millisecond):
			}
		}
		m, e := engine.Send(ctx, "sendText", Request{Number: jid, Text: part})
		if e != nil {
			return sent, e
		}
		sent = str(m.Key, "id")
		b.s.event(i, Event{Name: "send.message", Data: m, Message: &m})
	}
	return sent, nil
}
func (b *BotRuntime) perform(ctx context.Context, i Instance, c botConfig, sess botSession, m Message, text string, manual bool) (string, botSession, botReply, error) {
	if c.provider == "openai" {
		v, e := b.credential(i.ID, str(c.data, "openaiCredsId"))
		if e != nil {
			return "", sess, botReply{}, e
		}
		c.data = botMerge(c.data, Object{"apiKey": str(v, "apiKey")})
	}
	b.mu.Lock()
	current, err := b.bot(i.ID, c.provider, c.id)
	if err != nil || !current.enabled || !botsEnabled() {
		b.mu.Unlock()
		return "", sess, botReply{}, ErrUnsupported
	}
	if latest, err := b.getSession(i.ID, sess.jid); err == nil && !manual && latest.status != "opened" {
		b.mu.Unlock()
		return "", sess, botReply{}, ErrUnsupported
	}
	if e := b.saveSession(i.ID, sess); e != nil {
		b.mu.Unlock()
		return "", sess, botReply{}, e
	}
	b.mu.Unlock()
	reply, e := executeBot(ctx, b.request, c.provider, c.data, sess.remote, sess.history, i, m, text, manual)
	if e != nil {
		return "", sess, reply, e
	}
	sess.remote = reply.Session
	sess.history = reply.History
	sess.status = "opened"
	if strings.TrimSpace(reply.Text) == "" {
		reply.Text = str(c.data, "unknownMessage")
	}
	cipher, e := b.encrypt("botsession:"+sess.id, sess.history)
	if e != nil {
		return "", sess, reply, e
	}
	b.mu.Lock()
	res, e := b.s.store.db.Exec("UPDATE bot_sessions SET remote_session=?,history_cipher=?,updated=? WHERE instance_id=? AND jid=? AND id=? AND status='opened'", sess.remote, cipher, time.Now().Unix(), i.ID, sess.jid, sess.id)
	b.mu.Unlock()
	if e != nil {
		return "", sess, reply, e
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return "", sess, reply, ErrUnsupported
	}
	// Re-check current enablement and session status immediately before sending; a paused/deleted bot doesn't respond.
	current, e = b.bot(i.ID, c.provider, c.id)
	if e != nil || !current.enabled || !botsEnabled() {
		return "", sess, reply, ErrUnsupported
	}
	currentSession, e := b.getSession(i.ID, sess.jid)
	if e != nil || currentSession.status != "opened" {
		return "", sess, reply, ErrUnsupported
	}
	sent, e := b.sendReply(ctx, i, sess.jid, reply.Text, c.data)
	return sent, sess, reply, e
}
func (b *BotRuntime) worker() {
	defer b.s.wg.Done()
	_, _ = b.s.store.db.Exec("UPDATE bot_jobs SET status='interrupted' WHERE status='processing'")
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-b.s.ctx.Done():
			return
		case <-ticker.C:
			if !botsEnabled() {
				continue
			}
			var instance, jid, id string
			var created int64
			e := b.s.store.db.QueryRow("SELECT instance_id,jid,message_id,created FROM bot_jobs WHERE status='queued' ORDER BY created,jid,message_id LIMIT 1").Scan(&instance, &jid, &id, &created)
			if e != nil {
				continue
			}
			res, e := b.s.store.db.Exec("UPDATE bot_jobs SET status='processing' WHERE instance_id=? AND jid=? AND message_id=? AND status='queued'", instance, jid, id)
			if e != nil {
				continue
			}
			n, _ := res.RowsAffected()
			if n != 1 {
				continue
			}
			status, sent := "skipped", ""
			if time.Since(time.Unix(created, 0)) <= 5*time.Minute {
				i, e := scanInstance(b.s.store.db.QueryRow("SELECT "+cols+" FROM instances WHERE id=?", instance))
				if e == nil {
					msg, e := b.s.store.Message(instance, id, jid)
					if e == nil {
						c, sess, e := b.choose(i, jid, messageText(msg))
						if e == nil {
							ctx, cancel := context.WithTimeout(b.s.ctx, 120*time.Second)
							sent, _, _, e = b.perform(ctx, i, c, sess, msg, messageText(msg), false)
							cancel()
							status = "completed"
							if e != nil {
								status = "failed"
								if sent != "" {
									status = "partial"
								}
							}
						}
					}
				}
			}
			_, _ = b.s.store.db.Exec("UPDATE bot_jobs SET status=?,sent_message=? WHERE instance_id=? AND jid=? AND message_id=?", status, sent, instance, jid, id)
			_, _ = b.s.store.db.Exec("DELETE FROM bot_jobs WHERE status NOT IN ('queued','processing') AND created<?", time.Now().Add(-30*24*time.Hour).Unix())
		}
	}
}
func (b *BotRuntime) startTypebot(w http.ResponseWriter, r *http.Request, i Instance) {
	if !botsEnabled() {
		writeError(w, &ResponseError{409, "Chatbot automation disabled"})
		return
	}
	var v Object
	if e := decode(w, r, &v); e != nil {
		writeError(w, e)
		return
	}
	j := str(v, "remoteJid")
	if !phoneJID.MatchString(j) {
		writeError(w, bad("Explicit individual phone JID required"))
		return
	}
	cs, e := b.bots(i.ID, "typebot", true)
	if e != nil {
		writeError(w, e)
		return
	}
	var c *botConfig
	for _, item := range cs {
		if str(v, "botId") == item.id || (str(v, "url") == str(item.data, "url") && str(v, "typebot") == str(item.data, "typebot")) {
			c = &item
			break
		}
	}
	if c == nil {
		writeError(w, bad("Configure and enable Typebot before starting a conversation"))
		return
	}
	cfg, _ := b.settings(i.ID, "typebot")
	vars := Object{}
	for _, x := range objectArray(v["variables"]) {
		row := asObject(x)
		name, val := str(row, "name"), str(row, "value")
		if name == "" || len(name) > 100 || len(val) > 2000 || len(vars) >= 50 {
			writeError(w, bad("Invalid Typebot variables"))
			return
		}
		switch name {
		case "remoteJid", "pushName", "instanceName", "apiKey", "serverUrl", "ownerJid", "fromMe":
			writeError(w, bad("Reserved Typebot variable"))
			return
		}
		vars[name] = val
	}
	c.data = botMerge(c.data, Object{"prefilledVariables": vars})
	if botIgnored(cfg, j) || botIgnored(c.data, j) {
		writeError(w, &ResponseError{409, "Recipient ignored"})
		return
	}
	engine, e := b.s.engine(i)
	if e != nil || engine.State() != "open" {
		writeError(w, ErrDisconnected)
		return
	}
	var active int
	_ = b.s.store.db.QueryRow("SELECT count(*) FROM bot_jobs WHERE instance_id=? AND jid=? AND status='processing'", i.ID, j).Scan(&active)
	if active > 0 {
		writeError(w, &ResponseError{409, "Conversation has an active automation"})
		return
	}
	sess := botSession{id: uuid.NewString(), bot: c.id, provider: "typebot", jid: j, remote: j, status: "opened"}
	msg := Message{Key: Object{"id": uuid.NewString(), "remoteJid": j, "fromMe": false}}
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	sent, sess, reply, e := b.perform(ctx, i, *c, sess, msg, "", true)
	if e != nil {
		writeError(w, e)
		return
	}
	if !boolv(v, "startSession") {
		_, _ = b.s.store.db.Exec("DELETE FROM bot_sessions WHERE instance_id=? AND jid=? AND id=?", i.ID, j, sess.id)
	}
	write(w, 201, Object{"remoteJid": j, "sessionId": sess.remote, "sentMessageId": sent, "messages": reply.Raw["messages"], "session": Object{"id": sess.id, "status": sess.status}})
}
