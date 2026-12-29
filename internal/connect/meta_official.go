package connect

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const metaProvider = "WHATSAPP-BUSINESS"

var metaObjectID = regexp.MustCompile(`^[0-9]{8,25}$`)
var graphVersion = regexp.MustCompile(`^v[0-9]{1,3}\.[0-9]{1,2}$`)

type metaBinding struct {
	PhoneID    string `json:"phoneNumberId"`
	BusinessID string `json:"businessId"`
	Token      string `json:"accessToken"`
	CatalogID  string `json:"catalogId,omitempty"`
	Display    string `json:"displayPhoneNumber,omitempty"`
	Name       string `json:"verifiedName,omitempty"`
	Active     bool   `json:"active"`
}
type metaRequester func(context.Context, string, string, string, string, io.Reader) (Object, error)

func (s *Server) metaHTTPRequest(ctx context.Context, method, path, token, content string, body io.Reader) (Object, error) {
	version := os.Getenv("WA_BUSINESS_VERSION")
	if !graphVersion.MatchString(version) {
		return nil, &ResponseError{503, "Configure supported Meta Graph API version"}
	}
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "..") || strings.ContainsAny(path, "\r\n") {
		return nil, bad("Invalid Graph path")
	}
	req, e := http.NewRequestWithContext(ctx, method, "https://graph.facebook.com/"+version+path, body)
	if e != nil {
		return nil, e
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	client := *s.network.Client
	client.Timeout = 60 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("Meta redirect blocked") }
	resp, e := client.Do(req)
	if e != nil {
		return nil, &ResponseError{502, "Meta Graph request failed"}
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if e != nil || len(raw) > 2<<20 {
		return nil, &ResponseError{502, "Invalid Meta Graph response"}
	}
	var v Object
	if json.Unmarshal(raw, &v) != nil {
		return nil, &ResponseError{502, "Invalid Meta Graph response"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || v["error"] != nil {
		status := resp.StatusCode
		if status < 400 || status > 599 {
			status = 502
		}
		msg := "Meta Graph rejected operation"
		if code := intv(asObject(v["error"]), "code"); code > 0 {
			msg += fmt.Sprintf(" (code %d)", code)
		}
		return nil, &ResponseError{status, msg}
	}
	return v, nil
}
func (s *Server) metaJSON(ctx context.Context, method, path, token string, v Object) (Object, error) {
	var reader io.Reader
	ct := ""
	if v != nil {
		raw, e := json.Marshal(v)
		if e != nil {
			return nil, e
		}
		reader = bytes.NewReader(raw)
		ct = "application/json"
	}
	return s.metaRequest(ctx, method, path, token, ct, reader)
}
func (s *Store) metaGet(id string) (metaBinding, error) {
	var cipher string
	var active bool
	var b metaBinding
	e := s.db.QueryRow("SELECT cipher,active FROM meta_bindings WHERE instance_id=?", id).Scan(&cipher, &active)
	if e != nil {
		return b, e
	}
	raw, e := s.openValue("meta:"+id, cipher)
	if e != nil {
		return b, e
	}
	e = json.Unmarshal([]byte(raw), &b)
	b.Active = active
	return b, e
}
func (s *Store) metaInsert(i Instance, local string, b metaBinding) error {
	a, e := s.seal(i.ID, local)
	if e != nil {
		return e
	}
	raw, _ := json.Marshal(b)
	cipher, e := s.seal("meta:"+i.ID, string(raw))
	if e != nil {
		return e
	}
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec("INSERT INTO instances(id,name,integration,number,token_hash,token_cipher,created_at,owner_jid,profile_name,settings,webhook) VALUES(?,?,?,?,?,?,?,?,?,?,?)", i.ID, i.Name, i.Integration, b.PhoneID, i.TokenHash, a, i.Created, i.OwnerJID, i.ProfileName, "{}", "{}")
	if e != nil {
		return e
	}
	_, e = tx.Exec("INSERT INTO meta_bindings(instance_id,phone_id,business_id,cipher,active) VALUES(?,?,?,?,1)", i.ID, b.PhoneID, b.BusinessID, cipher)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Server) verifyMeta(ctx context.Context, b metaBinding) (metaBinding, error) {
	if !metaObjectID.MatchString(b.PhoneID) || !metaObjectID.MatchString(b.BusinessID) || b.Token == "" || len(b.Token) > 4096 {
		return b, bad("Meta phone object ID, WABA ID and access token required")
	}
	v, e := s.metaJSON(ctx, "GET", "/"+b.PhoneID+"?fields=id,display_phone_number,verified_name", b.Token, nil)
	if e != nil || str(v, "id") != b.PhoneID {
		return b, &ResponseError{409, "Meta phone/token verification failed"}
	}
	b.Display = str(v, "display_phone_number")
	b.Name = str(v, "verified_name")
	phoneList, e := s.metaJSON(ctx, "GET", "/"+b.BusinessID+"/phone_numbers?fields=id&limit=100", b.Token, nil)
	if e != nil {
		return b, e
	}
	found := false
	for _, x := range objectArray(phoneList["data"]) {
		if str(asObject(x), "id") == b.PhoneID {
			found = true
		}
	}
	if !found {
		return b, &ResponseError{409, "Meta phone not verified under configured WABA"}
	}
	b.Active = true
	return b, nil
}
func (s *Server) metaBind(w http.ResponseWriter, r *http.Request, v Object) {
	if !strings.EqualFold(os.Getenv("META_BUSINESS_ENABLED"), "true") {
		writeError(w, &ResponseError{409, "Meta Business disabled by operator"})
		return
	}
	name, local := str(v, "instanceName"), str(v, "token")
	if !namePattern.MatchString(name) {
		writeError(w, bad("Invalid instanceName"))
		return
	}
	cfg := map[string]metaBinding{}
	if raw := os.Getenv("META_INSTANCES_JSON"); raw != "" {
		if json.Unmarshal([]byte(raw), &cfg) != nil {
			writeError(w, &ResponseError{503, "Invalid Meta bindings"})
			return
		}
	}
	b := cfg[name]
	if str(v, "metaAccessToken") != "" {
		b.Token = str(v, "metaAccessToken")
	}
	if str(v, "number") != "" {
		b.PhoneID = str(v, "number")
	}
	if str(v, "businessId") != "" {
		b.BusinessID = str(v, "businessId")
	}
	if str(v, "catalogId") != "" {
		b.CatalogID = str(v, "catalogId")
	}
	if local == "" {
		raw := make([]byte, 32)
		if _, e := rand.Read(raw); e != nil {
			writeError(w, e)
			return
		}
		local = hex.EncodeToString(raw)
	}
	if local == b.Token || len(local) > 512 {
		writeError(w, bad("Local token must differ from Meta credential"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	b, e := s.verifyMeta(ctx, b)
	if e != nil {
		writeError(w, e)
		return
	}
	display := digitsPhone(b.Display)
	owner := ""
	if display != "" {
		owner = display + "@s.whatsapp.net"
	}
	i := Instance{ID: uuid.NewString(), Name: name, Integration: metaProvider, Number: b.PhoneID, OwnerJID: owner, ProfileName: b.Name, TokenHash: digest(local), Created: nowISO()}
	if e = s.store.metaInsert(i, local, b); e != nil {
		writeError(w, conflict("Instance, token or phone ID already exists"))
		return
	}
	engine := &MetaEngine{s: s, i: i, b: b, open: true}
	s.mu.Lock()
	s.engines[i.ID] = engine
	s.mu.Unlock()
	write(w, 201, Object{"instance": Object{"instanceName": i.Name, "instanceId": i.ID, "integration": metaProvider, "status": "open"}, "hash": local, "provider": metaProvider, "webhook": strings.TrimRight(s.serverURL, "/") + "/webhook/meta"})
}
func digitsPhone(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.Contains(raw, "@") {
		if !phoneJID.MatchString(raw) {
			return ""
		}
		return strings.TrimSuffix(raw, "@s.whatsapp.net")
	}
	return normalizePhone(raw)
}
func normalizePhone(raw string) string {
	nums, e := normalizeWebhookNumbers([]string{raw})
	if e != nil || len(nums) != 1 {
		return ""
	}
	return nums[0]
}

type MetaEngine struct {
	s    *Server
	i    Instance
	b    metaBinding
	mu   sync.Mutex
	open bool
}

func (m *MetaEngine) State() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.open {
		return "open"
	}
	return "close"
}
func (m *MetaEngine) Identity() (string, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.i.OwnerJID, m.b.Name
}
func (m *MetaEngine) Connect(ctx context.Context, _ string) (QR, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !strings.EqualFold(os.Getenv("META_BUSINESS_ENABLED"), "true") {
		return QR{}, ErrUnsupported
	}
	verified, e := m.s.verifyMeta(ctx, m.b)
	if e != nil {
		m.open = false
		return QR{}, e
	}
	raw, e := json.Marshal(verified)
	if e != nil {
		m.open = false
		return QR{}, e
	}
	cipher, e := m.s.store.seal("meta:"+m.i.ID, string(raw))
	if e != nil {
		m.open = false
		return QR{}, e
	}
	owner := m.i.OwnerJID
	if display := digitsPhone(verified.Display); display != "" {
		owner = display + "@s.whatsapp.net"
	}
	tx, e := m.s.store.db.Begin()
	if e != nil {
		m.open = false
		return QR{}, e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("UPDATE meta_bindings SET cipher=?,active=1 WHERE instance_id=?", cipher, m.i.ID); e == nil {
		_, e = tx.Exec("UPDATE instances SET owner_jid=?,profile_name=? WHERE id=?", owner, verified.Name, m.i.ID)
	}
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		m.open = false
		return QR{}, e
	}
	m.i.OwnerJID = owner
	m.b.Display = verified.Display
	m.b.Name = verified.Name
	m.open = true
	return QR{}, nil
}
func (m *MetaEngine) Restart(ctx context.Context) error { _, e := m.Connect(ctx, ""); return e }
func (m *MetaEngine) Logout(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.open = false
	_, e := m.s.store.db.Exec("UPDATE meta_bindings SET active=0 WHERE instance_id=?", m.i.ID)
	return e
}
func (m *MetaEngine) Close() error { m.mu.Lock(); m.open = false; m.mu.Unlock(); return nil }
func (m *MetaEngine) upload(ctx context.Context, data []byte, mime, filename string) (string, error) {
	if len(data) == 0 || len(data) > 20<<20 {
		return "", bad("Media exceeds limit")
	}
	if filename == "" {
		filename = "media"
	}
	var b bytes.Buffer
	mp := multipart.NewWriter(&b)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", mimeMultipartDisposition(filename))
	h.Set("Content-Type", mime)
	f, e := mp.CreatePart(h)
	if e != nil {
		return "", e
	}
	_, _ = f.Write(data)
	_ = mp.WriteField("messaging_product", "whatsapp")
	_ = mp.WriteField("type", mime)
	_ = mp.Close()
	v, e := m.s.metaRequest(ctx, "POST", "/"+m.b.PhoneID+"/media", m.b.Token, mp.FormDataContentType(), &b)
	if e != nil {
		return "", e
	}
	id := str(v, "id")
	if id == "" {
		return "", errors.New("Meta media upload unconfirmed")
	}
	return id, nil
}
func mimeMultipartDisposition(filename string) string {
	filename = strings.NewReplacer("\r", "", "\n", "", "\"", "", "\\", "").Replace(filename)
	return "form-data; name=\"file\"; filename=\"" + filename + "\""
}
func (m *MetaEngine) sendPayload(ctx context.Context, payload Object, recipient, kind string, stored Object) (Message, error) {
	msg, _, err := m.sendPayloadResult(ctx, payload, recipient, kind, stored)
	return msg, err
}

// Keep the actual Graph receipt for Cloud-compatible callers. REST keeps its
// established Message envelope; no fabricated delivery/approval state.
func (m *MetaEngine) sendPayloadResult(ctx context.Context, payload Object, recipient, kind string, stored Object) (Message, Object, error) {
	if m.State() != "open" {
		return Message{}, nil, ErrDisconnected
	}
	resp, e := m.s.metaJSON(ctx, "POST", "/"+m.b.PhoneID+"/messages", m.b.Token, payload)
	if e != nil {
		return Message{}, nil, e
	}
	msgs := objectArray(resp["messages"])
	if len(msgs) != 1 {
		return Message{}, nil, errors.New("Meta send response unconfirmed")
	}
	id := str(asObject(msgs[0]), "id")
	if id == "" {
		return Message{}, nil, errors.New("Meta send ID missing")
	}
	raw, _ := json.Marshal(stored)
	return Message{Key: Object{"id": id, "remoteJid": recipient + "@s.whatsapp.net", "fromMe": true}, Message: raw, MessageType: kind, Timestamp: time.Now().Unix(), Status: "PENDING"}, resp, nil
}
func (m *MetaEngine) Send(ctx context.Context, op string, r Request) (Message, error) {
	if m.State() != "open" {
		return Message{}, ErrDisconnected
	}
	recipient := digitsPhone(r.Number)
	if op == "sendReaction" {
		recipient = digitsPhone(str(r.Key, "remoteJid"))
	}
	if recipient == "" {
		return Message{}, bad("Individual phone required")
	}
	if e := waitDelay(ctx, r.Delay); e != nil {
		return Message{}, e
	}
	if len(r.Quoted) > 0 || r.MentionsEveryOne || len(r.Mentioned) > 0 {
		return Message{}, ErrUnsupported
	}
	payload := Object{"messaging_product": "whatsapp", "to": recipient}
	kind := ""
	stored := Object{}
	switch op {
	case "sendText":
		if r.Text == "" {
			return Message{}, bad("Text required")
		}
		payload["type"] = "text"
		payload["text"] = Object{"body": r.Text, "preview_url": r.LinkPreview != nil && *r.LinkPreview}
		kind = "conversation"
		stored["conversation"] = r.Text
	case "sendLocation":
		payload["type"] = "location"
		payload["location"] = Object{"latitude": r.Latitude, "longitude": r.Longitude, "name": r.Name, "address": r.Address}
		kind = "locationMessage"
		stored[kind] = Object{"degreesLatitude": r.Latitude, "degreesLongitude": r.Longitude, "name": r.Name, "address": r.Address}
	case "sendContact":
		if len(r.Contact) == 0 {
			return Message{}, bad("contact list required")
		}
		contacts := []Object{}
		for _, c := range r.Contact {
			p := digitsPhone(str(c, "phoneNumber"))
			if p == "" {
				p = digitsPhone(str(c, "wuid"))
			}
			name := str(c, "fullName")
			if p == "" || name == "" {
				return Message{}, bad("invalid contact")
			}
			card := Object{"name": Object{"formatted_name": name, "first_name": name}, "phones": []Object{{"phone": p, "wa_id": p}}}
			if org := str(c, "organization"); org != "" {
				card["org"] = Object{"company": org}
			}
			if email := str(c, "email"); email != "" {
				card["emails"] = []Object{{"email": email}}
			}
			if url := str(c, "url"); url != "" {
				card["urls"] = []Object{{"url": url}}
			}
			contacts = append(contacts, card)
		}
		payload["type"] = "contacts"
		payload["contacts"] = contacts
		kind = "contactMessage"
		stored[kind] = contacts
	case "sendButtons":
		if r.ThumbnailURL != "" || len(r.Bytes) > 0 {
			return Message{}, ErrUnsupported
		}
		buttons := []Object{}
		for _, b := range r.Buttons {
			if str(b, "type") != "reply" {
				return Message{}, ErrUnsupported
			}
			buttons = append(buttons, Object{"type": "reply", "reply": Object{"id": str(b, "id"), "title": str(b, "displayText")}})
		}
		if _, e := buildInteractive(ctx, nil, r, nil); e != nil {
			return Message{}, e
		}
		interactive := Object{"type": "button", "body": Object{"text": r.Title}, "action": Object{"buttons": buttons}}
		if r.Description != "" {
			interactive["header"] = Object{"type": "text", "text": r.Description}
		}
		if r.Footer != "" {
			interactive["footer"] = Object{"text": r.Footer}
		}
		payload["type"] = "interactive"
		payload["interactive"] = interactive
		kind = "interactiveMessage"
		stored[kind] = interactive
	case "sendList":
		if _, e := buildList(r, nil); e != nil {
			return Message{}, e
		}
		sections := []Object{}
		for _, s := range r.Sections {
			rows := []Object{}
			for _, raw := range objectArray(s["rows"]) {
				v := asObject(raw)
				rows = append(rows, Object{"id": str(v, "rowId"), "title": str(v, "title"), "description": str(v, "description")})
			}
			sections = append(sections, Object{"title": str(s, "title"), "rows": rows})
		}
		body := r.Description
		if body == "" {
			body = r.Title
		}
		interactive := Object{"type": "list", "header": Object{"type": "text", "text": r.Title}, "body": Object{"text": body}, "action": Object{"button": r.ButtonText, "sections": sections}}
		if r.FooterText != "" {
			interactive["footer"] = Object{"text": r.FooterText}
		}
		payload["type"] = "interactive"
		payload["interactive"] = interactive
		kind = "interactiveMessage"
		stored[kind] = interactive
	case "sendReaction":
		payload["type"] = "reaction"
		payload["reaction"] = Object{"message_id": str(r.Key, "id"), "emoji": r.Reaction}
		kind = "reactionMessage"
		stored[kind] = Object{"key": r.Key, "text": r.Reaction}
	case "sendMedia", "sendWhatsAppAudio", "sendSticker":
		typ := r.MediaType
		if op == "sendWhatsAppAudio" {
			typ = "audio"
		}
		if op == "sendSticker" {
			typ = "sticker"
		}
		switch typ {
		case "image", "video", "document", "audio", "sticker":
		default:
			return Message{}, ErrUnsupported
		}
		mid, e := m.upload(ctx, r.Bytes, r.MIME, r.Filename)
		if e != nil {
			return Message{}, e
		}
		payload["type"] = typ
		d := Object{"id": mid}
		if r.Caption != "" && (typ == "image" || typ == "video" || typ == "document") {
			d["caption"] = r.Caption
		}
		if r.Filename != "" && typ == "document" {
			d["filename"] = r.Filename
		}
		payload[typ] = d
		kind = typ + "Message"
		stored[kind] = Object{"metaMediaId": mid, "mimetype": r.MIME, "caption": r.Caption}
	default:
		return Message{}, ErrUnsupported
	}
	return m.sendPayload(ctx, payload, recipient, kind, stored)
}
func (m *MetaEngine) Call(ctx context.Context, op string, v Object) (any, error) {
	if op == "capabilities" {
		return Object{"voice": false, "video": false, "calls": false}, nil
	}
	if op == "list" {
		return []Object{}, nil
	}
	if op == "markMessageAsRead" {
		if m.State() != "open" {
			return nil, ErrDisconnected
		}
		rows := objectArray(v["readMessages"])
		if len(rows) == 0 || len(rows) > 100 {
			return nil, bad("Message keys required")
		}
		for _, x := range rows {
			id := str(asObject(x), "id")
			if id == "" {
				return nil, bad("Message id required")
			}
			if _, e := m.s.metaJSON(ctx, "POST", "/"+m.b.PhoneID+"/messages", m.b.Token, Object{"messaging_product": "whatsapp", "status": "read", "message_id": id}); e != nil {
				return nil, e
			}
		}
		return Object{"success": true}, nil
	}
	return nil, ErrUnsupported
}
func (m *MetaEngine) Download(ctx context.Context, msg Message) ([]byte, string, error) {
	var v Object
	if json.Unmarshal(msg.Message, &v) != nil {
		return nil, "", ErrUnsupported
	}
	mid := str(asObject(v[msg.MessageType]), "metaMediaId")
	if mid == "" {
		return nil, "", ErrUnsupported
	}
	info, e := m.s.metaJSON(ctx, "GET", "/"+url.PathEscape(mid), m.b.Token, nil)
	if e != nil {
		return nil, "", e
	}
	endpoint := str(info, "url")
	u, e := url.Parse(endpoint)
	if e != nil || u.Scheme != "https" || u.User != nil {
		return nil, "", ErrUnsupported
	}
	host := strings.ToLower(u.Hostname())
	if host != "lookaside.fbsbx.com" && host != "graph.facebook.com" && !strings.HasSuffix(host, ".fbcdn.net") {
		return nil, "", ErrUnsupported
	}
	req, e := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if e != nil {
		return nil, "", e
	}
	req.Header.Set("Authorization", "Bearer "+m.b.Token)
	client := *m.s.network.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("Media redirect blocked") }
	resp, e := client.Do(req)
	if e != nil {
		return nil, "", e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, "", errors.New("Meta media unavailable")
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (20<<20)+1))
	if e != nil || len(raw) > 20<<20 {
		return nil, "", bad("Media exceeds limit")
	}
	return raw, resp.Header.Get("Content-Type"), nil
}
func (s *Server) metaTemplateSend(w http.ResponseWriter, r *http.Request, i Instance) {
	var v Object
	if e := decode(w, r, &v); e != nil {
		writeError(w, e)
		return
	}
	recipient := digitsPhone(str(v, "number"))
	template := Object{}
	for _, key := range []string{"name", "language", "components"} {
		if value, ok := v[key]; ok {
			template[key] = value
		}
	}
	if lang, ok := template["language"].(string); ok {
		template["language"] = Object{"code": lang}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	msg, _, e := s.sendOfficialTemplate(ctx, i, recipient, template, v)
	if e != nil {
		writeError(w, e)
		return
	}
	if e = s.persistTemplateSend(i, msg); e != nil {
		write(w, 202, Object{"key": msg.Key, "warning": "Provider accepted; local persistence failed; do not resend"})
		return
	}
	write(w, 201, msg)
}
func (s *Server) metaTemplateAction(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if i.Integration != metaProvider {
		writeError(w, ErrUnsupported)
		return
	}
	b, e := s.store.metaGet(i.ID)
	if e != nil || !b.Active {
		writeError(w, ErrDisconnected)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	op := strings.Split(r.URL.Path, "/")[2]
	path := "/" + b.BusinessID + "/message_templates"
	var in Object
	if r.Method != "GET" {
		if e = decode(w, r, &in); e != nil {
			writeError(w, e)
			return
		}
	}
	switch op {
	case "find":
		query, e := templateListQuery(r.URL.Query())
		if e != nil {
			writeError(w, e)
			return
		}
		v, e := s.metaJSON(ctx, "GET", path+query, b.Token, nil)
		if e != nil {
			writeError(w, e)
			return
		}
		if r.URL.Query().Get("paginated") == "true" {
			write(w, 200, safeTemplatePage(v, r))
		} else {
			write(w, 200, v["data"])
		}
	case "create":
		payload, e := officialTemplateMutation(in, true)
		if e != nil {
			writeError(w, e)
			return
		}
		hook := ""
		if in["webhookUrl"] != nil {
			var ok bool
			hook, ok = in["webhookUrl"].(string)
			if !ok || len(hook) > 500 || (hook != "" && validURL(hook) != nil) {
				writeError(w, bad("Invalid template webhook URL"))
				return
			}
		}
		v, e := s.metaJSON(ctx, "POST", path, b.Token, payload)
		if e != nil {
			writeError(w, e)
			return
		}
		receipt, e := s.store.saveMetaTemplateReceipt(i.ID, str(payload, "name"), hook, v)
		if e != nil {
			write(w, 202, Object{"templateId": str(v, "id"), "name": payload["name"], "template": v, "instanceId": i.ID, "warning": "Provider response received; local receipt not confirmed; verify official template before retrying"})
			return
		}
		write(w, 201, receipt)
	case "edit", "delete":
		// Check target belongs to the configured WABA before any official mutation.
		id, name := str(in, "templateId"), str(in, "name")
		if op == "delete" {
			id = str(in, "hsmId")
		}
		if op == "edit" && id == "" || op == "delete" && name == "" {
			writeError(w, bad("Template identity required"))
			return
		}
		found := false
		after := ""
		for page := 0; page < 10; page++ {
			q := url.Values{"fields": {"id,name"}, "limit": {"100"}}
			if after != "" {
				q.Set("after", after)
			}
			v, e := s.metaJSON(ctx, "GET", path+"?"+q.Encode(), b.Token, nil)
			if e != nil {
				writeError(w, e)
				return
			}
			for _, row := range objectArray(v["data"]) {
				item := asObject(row)
				if (id == "" || str(item, "id") == id) && (name == "" || str(item, "name") == name) {
					found = true
				}
			}
			if found {
				break
			}
			paging := asObject(v["paging"])
			if str(paging, "next") == "" {
				break
			}
			next := str(asObject(paging["cursors"]), "after")
			if next == "" || next == after {
				break
			}
			after = next
		}
		if !found {
			writeError(w, &ResponseError{404, "Template not verified in configured WABA"})
			return
		}
		if op == "delete" {
			q := url.Values{"name": {name}}
			if id != "" {
				q.Set("hsm_id", id)
			}
			v, e := s.metaJSON(ctx, "DELETE", path+"?"+q.Encode(), b.Token, nil)
			if e != nil {
				writeError(w, e)
				return
			}
			// Only an affirmative provider deletion permits local receipt removal.
			if boolv(v, "success") {
				if e = s.store.removeMetaTemplateReceipt(i.ID, name, id); e != nil {
					write(w, 202, Object{"provider": v, "warning": "Provider removed template; local cleanup not confirmed"})
					return
				}
			}
			write(w, 200, v)
			return
		}
		payload, e := officialTemplateMutation(in, false)
		if e != nil {
			writeError(w, e)
			return
		}
		v, e := s.metaJSON(ctx, "POST", "/"+url.PathEscape(id), b.Token, payload)
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, v)
	}
}
func (s *Server) metaCatalogAction(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if i.Integration != metaProvider {
		writeError(w, ErrUnsupported)
		return
	}
	b, e := s.store.metaGet(i.ID)
	if e != nil || !b.Active || !metaObjectID.MatchString(b.CatalogID) {
		writeError(w, &ResponseError{409, "Own Meta catalog ID is not configured"})
		return
	}
	v := Object{}
	if r.ContentLength != 0 {
		if e = decode(w, r, &v); e != nil {
			writeError(w, e)
			return
		}
	}
	if n := str(v, "number"); n != "" && digitsPhone(n) != digitsPhone(b.Display) {
		writeError(w, ErrUnsupported)
		return
	}
	limit := intv(v, "limit")
	if limit < 1 || limit > 100 {
		limit = 50
	}
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if cur := str(v, "cursor"); cur != "" {
		q.Set("after", cur)
	}
	edge := "products"
	if strings.Contains(r.URL.Path, "getCollections") {
		edge = "product_sets"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	out, e := s.metaJSON(ctx, "GET", "/"+b.CatalogID+"/"+edge+"?"+q.Encode(), b.Token, nil)
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, Object{"data": out["data"], "paging": Object{"cursors": asObject(asObject(out["paging"])["cursors"]), "hasNext": str(asObject(out["paging"]), "next") != ""}, "provider": metaProvider, "kind": edge})
}
func (s *Server) metaWebhook(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(os.Getenv("META_BUSINESS_ENABLED"), "true") {
		writeError(w, &ResponseError{409, "Meta Business disabled"})
		return
	}
	if r.Method == "GET" {
		q := r.URL.Query()
		expected := os.Getenv("WA_BUSINESS_TOKEN_WEBHOOK")
		challenge := q.Get("hub.challenge")
		if expected == "" || q.Get("hub.mode") != "subscribe" || !hmac.Equal([]byte(expected), []byte(q.Get("hub.verify_token"))) || !regexp.MustCompile(`^[A-Za-z0-9._-]{1,256}$`).MatchString(challenge) {
			writeError(w, &ResponseError{403, "Invalid Meta verification"})
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(challenge))
		return
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if e != nil {
		writeError(w, bad("Invalid Meta webhook"))
		return
	}
	secret := os.Getenv("META_WEBHOOK_APP_SECRET")
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(raw)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if secret == "" || !hmac.Equal([]byte(expected), []byte(r.Header.Get("X-Hub-Signature-256"))) {
		writeError(w, &ResponseError{403, "Invalid Meta signature"})
		return
	}
	var root Object
	if json.Unmarshal(raw, &root) != nil || str(root, "object") != "whatsapp_business_account" {
		writeError(w, bad("Invalid Meta webhook object"))
		return
	}
	for _, entry := range objectArray(root["entry"]) {
		entry := asObject(entry)
		waba := str(entry, "id")
		for _, change := range objectArray(entry["changes"]) {
			v := asObject(asObject(change)["value"])
			metadata := asObject(v["metadata"])
			pid := str(metadata, "phone_number_id")
			var instance string
			if s.store.db.QueryRow("SELECT instance_id FROM meta_bindings WHERE phone_id=? AND business_id=? AND active=1", pid, waba).Scan(&instance) != nil {
				continue
			}
			i, e := scanInstance(s.store.db.QueryRow("SELECT "+cols+" FROM instances WHERE id=?", instance))
			if e != nil {
				continue
			}
			for _, item := range objectArray(v["messages"]) {
				m := asObject(item)
				id, from, typ := str(m, "id"), digitsPhone(str(m, "from")), str(m, "type")
				if id == "" || from == "" {
					continue
				}
				body := Object{}
				kind := ""
				switch typ {
				case "text":
					kind = "conversation"
					body[kind] = str(asObject(m["text"]), "body")
				case "image", "audio", "video", "document", "sticker":
					kind = typ + "Message"
					d := asObject(m[typ])
					body[kind] = Object{"metaMediaId": str(d, "id"), "mimetype": str(d, "mime_type"), "caption": str(d, "caption"), "fileName": str(d, "filename"), "ptt": boolv(d, "voice")}
				case "contacts":
					kind = "contactMessage"
					if len(objectArray(m["contacts"])) == 0 {
						continue
					}
					body[kind] = m["contacts"]
				case "location":
					kind = "locationMessage"
					body[kind] = m["location"]
				case "reaction":
					kind = "reactionMessage"
					body[kind] = m["reaction"]
				case "interactive":
					d := asObject(m["interactive"])
					if str(d, "type") == "nfm_reply" {
						reply := asObject(d["nfm_reply"])
						raw := str(reply, "response_json")
						// Preserve signed inbound Flow replies; do not mark a
						// static/unregistered external Flow as a bound session.
						if raw == "" || len(raw) > maxFlowBody {
							continue
						}
						var parsed Object
						if json.Unmarshal([]byte(raw), &parsed) != nil || parsed == nil {
							continue
						}
						if token := str(parsed, "flow_token"); token != "" {
							if session, _, err := s.store.verifyFlowSession(i.ID, token); err == nil {
								if session.Recipient != from {
									continue
								}
								body["flow_session_verified"] = true
							}
						}
						kind = "interactiveMessage"
						body[kind] = d
					} else if str(d, "type") == "button_reply" || str(d, "type") == "list_reply" {
						kind = "interactiveMessage"
						body[kind] = d
					} else {
						continue
					}

				default:
					continue
				}
				ts, _ := strconv.ParseInt(str(m, "timestamp"), 10, 64)
				if ts <= 0 {
					ts = time.Now().Unix()
				}
				data, _ := json.Marshal(body)
				msg := Message{Key: Object{"id": id, "remoteJid": from + "@s.whatsapp.net", "fromMe": false}, Timestamp: ts, Message: data, MessageType: kind}
				for _, contact := range objectArray(v["contacts"]) {
					c := asObject(contact)
					if digitsPhone(str(c, "wa_id")) == from {
						msg.PushName = str(asObject(c["profile"]), "name")
						break
					}
				}
				if e := s.store.SaveMessage(i.ID, msg); e != nil {
					writeError(w, e)
					return
				}
				res, e := s.store.db.Exec("INSERT OR IGNORE INTO meta_events(instance_id,event_id) VALUES(?,?)", instance, "message:"+id)
				if e != nil {
					writeError(w, e)
					return
				}
				n, _ := res.RowsAffected()
				if n == 1 {
					s.event(i, Event{Name: "messages.upsert", Data: msg, Message: &msg})
				}
			}
			for _, item := range objectArray(v["statuses"]) {
				m := asObject(item)
				id, recipient, status := str(m, "id"), digitsPhone(str(m, "recipient_id")), str(m, "status")
				if id == "" || recipient == "" {
					continue
				}
				mapped := map[string]string{"sent": "SERVER_ACK", "delivered": "DELIVERY_ACK", "read": "READ", "failed": "ERROR"}[status]
				if mapped == "" {
					continue
				}
				res, e := s.store.db.Exec("INSERT OR IGNORE INTO meta_events(instance_id,event_id) VALUES(?,?)", instance, "status:"+id+":"+status)
				if e != nil {
					writeError(w, e)
					return
				}
				n, _ := res.RowsAffected()
				if n == 1 {
					s.event(i, Event{Name: "messages.update", Data: []Object{{"key": Object{"id": id, "remoteJid": recipient + "@s.whatsapp.net"}, "update": Object{"status": mapped, "timestamp": str(m, "timestamp")}}}})
				}
			}
		}
	}
	write(w, 200, Object{"received": true})
}
