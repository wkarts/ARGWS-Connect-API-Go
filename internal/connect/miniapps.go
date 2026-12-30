package connect

// Local conversational mini-apps use native WhatsMeow messages. They do not
// implement Meta's official Flow screen renderer or an external provider.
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
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	miniSettingsKind       = "local-miniapp-settings"
	miniDefinitionKind     = "local-miniapp-definition"
	miniRevisionKind       = "local-miniapp-revision"
	miniSessionKind        = "local-miniapp-session"
	miniCommandReceiptKind = "local-miniapp-command-receipt"
	miniAppMaxSteps        = 32
	miniAppTTL             = 15 * time.Minute
	miniInputAge           = 2 * time.Minute
)

var miniCodeRE = regexp.MustCompile(`^[A-Za-z0-9]{1,16}$`)

// Revisions remain numeric; accepting letters in command IDs must not widen this path.
var miniRevisionRE = regexp.MustCompile(`^[0-9]{1,16}$`)
var miniNodeRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

type MiniAppOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Next  string `json:"next"`
}
type MiniAppNode struct {
	ID      string          `json:"id"`
	Text    string          `json:"text"`
	Options []MiniAppOption `json:"options"`
	Action  string          `json:"action,omitempty"`
}
type MiniAppDefinition struct {
	Code    string        `json:"code"`
	Name    string        `json:"name"`
	Version int           `json:"version"`
	Enabled bool          `json:"enabled"`
	Start   string        `json:"start"`
	Nodes   []MiniAppNode `json:"nodes"`
}

type miniAppSettings struct {
	Enabled    bool   `json:"enabled"`
	Generation string `json:"generation"`
	Salt       string `json:"salt"`
}
type miniAppSelection struct {
	Node   string `json:"step"`
	Option string `json:"option"`
}

type miniAppSession struct {
	ID             string             `json:"id"`
	Definition     MiniAppDefinition  `json:"definition"`
	Generation     string             `json:"generation"`
	Peer           string             `json:"peer"`
	Node           string             `json:"node"`
	State          string             `json:"status"`
	Steps          int                `json:"steps"`
	Expires        int64              `json:"expires"`
	QueuedAt       int64              `json:"queuedAt"`
	Epoch          string             `json:"epoch"`
	ChoiceToken    string             `json:"choiceToken"`
	Expected       string             `json:"expected"`
	InputID        string             `json:"inputId"`
	SelectedOption string             `json:"selectedOption,omitempty"`
	Choices        []miniAppSelection `json:"choices,omitempty"`
	Seen           []string           `json:"seen"`
}

// Validate before folding to avoid accepting Unicode confusables or punctuation.
// Canonical ASCII uppercase provides a single definition/revision ID across
// case-sensitive and case-insensitive database collations. Numeric IDs (even
// leading zeroes) remain byte-for-byte unchanged.
func miniCanonicalCode(code string) (string, bool) {
	if !miniCodeRE.MatchString(code) {
		return "", false
	}
	return strings.ToUpper(code), true
}

func miniText(v string, max int) bool {
	return strings.TrimSpace(v) != "" && len([]rune(v)) <= max && !strings.ContainsRune(v, 0)
}

func validateMiniDefinition(d MiniAppDefinition) error {
	if !miniCodeRE.MatchString(d.Code) || !miniText(d.Name, 100) || !miniNodeRE.MatchString(d.Start) || len(d.Nodes) < 1 || len(d.Nodes) > miniAppMaxSteps {
		return bad("invalid mini-app code, name or starting step")
	}
	nodes := map[string]MiniAppNode{}
	for _, n := range d.Nodes {
		if !miniNodeRE.MatchString(n.ID) || !miniText(n.Text, 1000) || len(n.Options) > 10 {
			return bad("invalid mini-app step")
		}
		if n.Action != "" && (len(n.Options) != 0 || !miniNodeRE.MatchString(n.Action)) {
			return bad("action code is allowed only on a terminal step")
		}
		if _, ok := nodes[n.ID]; ok {
			return bad("duplicate mini-app step")
		}
		nodes[n.ID] = n
		seen := map[string]bool{}
		for _, o := range n.Options {
			if !miniNodeRE.MatchString(o.ID) || !miniText(o.Label, 24) || !miniNodeRE.MatchString(o.Next) || seen[o.ID] {
				return bad("invalid or duplicate mini-app option")
			}
			seen[o.ID] = true
		}
	}
	for _, n := range d.Nodes {
		for _, o := range n.Options {
			if _, ok := nodes[o.Next]; !ok {
				return bad("mini-app option references a missing step")
			}
		}
	}
	// A reachable acyclic graph always arrives at a terminal step; no arbitrary
	// scripts, unbounded loops, network URLs, or actions hidden in definitions.
	state := map[string]uint8{}
	var visit func(string) bool
	visit = func(id string) bool {
		if state[id] == 1 {
			return false
		}
		if state[id] == 2 {
			return true
		}
		n, ok := nodes[id]
		if !ok {
			return false
		}
		state[id] = 1
		for _, o := range n.Options {
			if !visit(o.Next) {
				return false
			}
		}
		state[id] = 2
		return true
	}
	if !visit(d.Start) || len(state) != len(nodes) {
		return bad("mini-app must be acyclic and contain only reachable steps")
	}
	return nil
}
func miniNode(d MiniAppDefinition, id string) (MiniAppNode, bool) {
	for _, n := range d.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return MiniAppNode{}, false
}

func miniDecode(w http.ResponseWriter, r *http.Request, dest any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	d.DisallowUnknownFields()
	if d.Decode(dest) != nil || d.Decode(new(any)) != io.EOF {
		return bad("invalid mini-app JSON request")
	}
	return nil
}

func (s *Store) miniLoad(instance, kind, id string, dest any) (string, error) {
	var cipher string
	if e := s.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?", instance, kind, id).Scan(&cipher); e != nil {
		return "", e
	}
	raw, e := s.openValue(integrationRecordAAD(instance, kind, id), cipher)
	if e != nil {
		return "", e
	}
	if e = json.Unmarshal([]byte(raw), dest); e != nil {
		return "", e
	}
	return cipher, nil
}
func (s *Store) miniCipher(instance, kind, id string, body any) (string, error) {
	raw, e := json.Marshal(body)
	if e != nil || len(raw) > 128<<10 {
		return "", bad("mini-app record too large")
	}
	defer clear(raw)
	return s.seal(integrationRecordAAD(instance, kind, id), string(raw))
}
func (s *Store) miniSave(instance, kind, id, remote, status, old string, body any) (bool, error) {
	c, e := s.miniCipher(instance, kind, id, body)
	if e != nil {
		return false, e
	}
	var res sql.Result
	if old == "" {
		res, e = s.db.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) SELECT ?,?,?,?,?,?,?,? WHERE NOT EXISTS (SELECT 1 FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?)", instance, kind, id, remote, status, c, nowISO(), nowISO(), instance, kind, id)
	} else {
		res, e = s.db.Exec("UPDATE integration_records SET remote_id=?,record_name=?,cipher=?,updated=? WHERE instance_id=? AND record_kind=? AND id=? AND cipher=?", remote, status, c, nowISO(), instance, kind, id, old)
	}
	if e != nil {
		return false, e
	}
	n, e := res.RowsAffected()
	return n == 1, e
}
func (s *Store) miniSettings(instance string) (miniAppSettings, string, error) {
	var cfg miniAppSettings
	c, e := s.miniLoad(instance, miniSettingsKind, "settings", &cfg)
	if errors.Is(e, sql.ErrNoRows) {
		return cfg, "", nil
	}
	return cfg, c, e
}
func (s *Store) miniDefinition(instance, code string) (MiniAppDefinition, string, error) {
	var d MiniAppDefinition
	c, e := s.miniLoad(instance, miniDefinitionKind, code, &d)
	return d, c, e
}
func (s *Store) miniPutDefinition(instance string, d MiniAppDefinition) (MiniAppDefinition, error) {
	current, old, e := s.miniDefinition(instance, d.Code)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return d, e
	}
	if d.Version != current.Version || d.Version < 0 || d.Version >= 1_000_000_000 {
		return d, conflict("mini-app version changed")
	}
	d.Version++
	head, e := s.miniCipher(instance, miniDefinitionKind, d.Code, d)
	if e != nil {
		return d, e
	}
	revID := fmt.Sprintf("%s.%d", d.Code, d.Version)
	rev, e := s.miniCipher(instance, miniRevisionKind, revID, d)
	if e != nil {
		return d, e
	}
	tx, e := s.db.Begin()
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	var res sql.Result
	if old == "" {
		res, e = tx.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) VALUES(?,?,?,?,?,?,?,?)", instance, miniDefinitionKind, d.Code, "", "definition", head, nowISO(), nowISO())
	} else {
		res, e = tx.Exec("UPDATE integration_records SET cipher=?,updated=? WHERE instance_id=? AND record_kind=? AND id=? AND cipher=?", head, nowISO(), instance, miniDefinitionKind, d.Code, old)
	}
	if e != nil {
		return d, conflict("mini-app version changed")
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return d, conflict("mini-app version changed")
	}
	_, e = tx.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) VALUES(?,?,?,?,?,?,?,?)", instance, miniRevisionKind, revID, d.Code, "revision", rev, nowISO(), nowISO())
	if e != nil {
		return d, e
	}
	return d, tx.Commit()
}

func (s *Server) miniappRoutes() {
	s.mux.HandleFunc("GET /miniapps/{instanceName}/settings", s.miniSettingsAPI)
	s.mux.HandleFunc("PUT /miniapps/{instanceName}/settings", s.miniSettingsAPI)
	s.mux.HandleFunc("GET /miniapps/{instanceName}/definitions", s.miniDefinitionsAPI)
	s.mux.HandleFunc("PUT /miniapps/{instanceName}/definitions/{code}", s.miniDefinitionsAPI)
	s.mux.HandleFunc("GET /miniapps/{instanceName}/definitions/{code}/{version}", s.miniDefinitionsAPI)
	s.mux.HandleFunc("GET /miniapps/{instanceName}/sessions", s.miniSessionsAPI)
	s.mux.HandleFunc("POST /miniapps/{instanceName}/sessions/{sessionId}/cancel", s.miniSessionsAPI)
}
func (s *Server) miniAuthorize(w http.ResponseWriter, r *http.Request) (Instance, bool) {
	i, e := s.authorized(r)
	if e == nil && i.Integration != "WHATSAPP-WHATSMEOW" {
		e = ErrUnsupported
	}
	if e != nil {
		writeError(w, e)
		return Instance{}, false
	}
	return i, true
}
func (s *Server) miniSettingsAPI(w http.ResponseWriter, r *http.Request) {
	i, ok := s.miniAuthorize(w, r)
	if !ok {
		return
	}
	cfg, c, e := s.store.miniSettings(i.ID)
	if e != nil {
		writeError(w, e)
		return
	}
	if r.Method == "PUT" {
		var in struct {
			Enabled *bool `json:"enabled"`
			Confirm bool  `json:"confirm"`
		}
		if e = miniDecode(w, r, &in); e != nil || in.Enabled == nil || !in.Confirm {
			writeError(w, bad("explicit mini-app setting confirmation required"))
			return
		}
		if cfg.Enabled != *in.Enabled {
			salt := cfg.Salt
			if salt == "" {
				salt = uuid.NewString()
			}
			cfg = miniAppSettings{Enabled: *in.Enabled, Generation: uuid.NewString(), Salt: salt}
			ok, e = s.store.miniSave(i.ID, miniSettingsKind, "settings", "", "settings", c, cfg)
			if e != nil || !ok {
				writeError(w, conflict("mini-app settings changed"))
				return
			}
		}
	}
	write(w, 200, Object{"enabled": cfg.Enabled, "mode": "local_native", "officialFlow": false})
}
func (s *Server) miniDefinitionsAPI(w http.ResponseWriter, r *http.Request) {
	i, ok := s.miniAuthorize(w, r)
	if !ok {
		return
	}
	code := r.PathValue("code")
	if code != "" {
		var valid bool
		code, valid = miniCanonicalCode(code)
		if !valid {
			writeError(w, bad("invalid mini-app code: use 1 to 16 ASCII letters or digits"))
			return
		}
	}
	if r.Method == "PUT" {
		var d MiniAppDefinition
		if e := miniDecode(w, r, &d); e != nil {
			writeError(w, e)
			return
		}
		canonical, valid := miniCanonicalCode(d.Code)
		if !valid || canonical != code {
			writeError(w, bad("mini-app code mismatch"))
			return
		}
		d.Code = canonical
		if e := validateMiniDefinition(d); e != nil {
			writeError(w, e)
			return
		}
		d, e := s.store.miniPutDefinition(i.ID, d)
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, d)
		return
	}
	if ver := r.PathValue("version"); ver != "" {
		if code == "" || !miniRevisionRE.MatchString(ver) {
			writeError(w, bad("invalid mini-app revision"))
			return
		}
		var d MiniAppDefinition
		_, e := s.store.miniLoad(i.ID, miniRevisionKind, code+"."+ver, &d)
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, d)
		return
	}
	rows, e := s.store.db.Query("SELECT id FROM integration_records WHERE instance_id=? AND record_kind=? ORDER BY id", i.ID, miniDefinitionKind)
	if e != nil {
		writeError(w, e)
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			break
		}
		ids = append(ids, id)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		writeError(w, e)
		return
	}
	out := []MiniAppDefinition{}
	for _, id := range ids {
		d, _, e := s.store.miniDefinition(i.ID, id)
		if e != nil {
			writeError(w, e)
			return
		}
		out = append(out, d)
	}
	write(w, 200, Object{"data": out, "mode": "local_native"})
}

func miniSessionPublic(x miniAppSession, cfg miniAppSettings, epoch string) Object {
	state := x.State
	if state == "sending" && x.Epoch != epoch {
		state = "uncertain"
	}
	if state == "pending" && x.Epoch != epoch {
		state = "interrupted"
	}
	if state == "waiting" || state == "pending" {
		if !cfg.Enabled || cfg.Generation != x.Generation {
			state = "cancelled"
		} else if x.Expires <= time.Now().Unix() {
			state = "expired"
		}
	}
	out := Object{"id": x.ID, "code": x.Definition.Code, "version": x.Definition.Version, "node": x.Node, "status": state, "steps": x.Steps, "expires": x.Expires, "messageId": x.Expected, "inputId": x.InputID, "selectedOption": x.SelectedOption}
	if n, ok := miniNode(x.Definition, x.Node); ok && state == "completed" && n.Action != "" {
		out["action"] = n.Action
		out["choices"] = x.Choices
	}
	return out
}
func (s *Server) miniSessionsAPI(w http.ResponseWriter, r *http.Request) {
	i, ok := s.miniAuthorize(w, r)
	if !ok {
		return
	}
	cfg, _, e := s.store.miniSettings(i.ID)
	if e != nil {
		writeError(w, e)
		return
	}
	if r.Method == "POST" {
		var in struct {
			Confirm bool `json:"confirm"`
		}
		if miniDecode(w, r, &in) != nil || !in.Confirm {
			writeError(w, bad("explicit cancellation confirmation required"))
			return
		}
		sessionID := r.PathValue("sessionId")
		if _, e := uuid.Parse(sessionID); e != nil {
			writeError(w, bad("invalid session"))
			return
		}
		var slot string
		e = s.store.db.QueryRow("SELECT id FROM integration_records WHERE instance_id=? AND record_kind=? AND remote_id=?", i.ID, miniSessionKind, sessionID).Scan(&slot)
		if e != nil {
			writeError(w, e)
			return
		}
		var x miniAppSession
		c, e := s.store.miniLoad(i.ID, miniSessionKind, slot, &x)
		if e != nil || x.ID != sessionID {
			writeError(w, conflict("mini-app session changed"))
			return
		}
		if x.State == "sending" {
			writeError(w, conflict("mini-app send in progress or uncertain; no retry"))
			return
		}
		x.State = "cancelled"
		x.Expected = ""
		x.ChoiceToken = ""
		ok, e = s.store.miniSave(i.ID, miniSessionKind, slot, x.ID, x.State, c, x)
		if e != nil || !ok {
			writeError(w, conflict("mini-app session changed"))
			return
		}
		write(w, 200, miniSessionPublic(x, cfg, s.miniappEpoch))
		return
	}
	rows, e := s.store.db.Query("SELECT id FROM integration_records WHERE instance_id=? AND record_kind=? ORDER BY updated DESC LIMIT 100", i.ID, miniSessionKind)
	if e != nil {
		writeError(w, e)
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			break
		}
		ids = append(ids, id)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		writeError(w, e)
		return
	}
	out := []Object{}
	for _, slot := range ids {
		var x miniAppSession
		if _, e = s.store.miniLoad(i.ID, miniSessionKind, slot, &x); e == nil {
			out = append(out, miniSessionPublic(x, cfg, s.miniappEpoch))
		}
	}
	write(w, 200, Object{"data": out})
}

// Direct native messages carry verified phone aliases. Never interpret LID
// digits as a phone, and do not start mini-apps for group/status/history.
func miniPeer(m Message) string {
	if boolv(m.Key, "fromMe") {
		return ""
	}
	p := graphPeerOf(m.Key)
	if !p.valid || p.group || !phoneDigits.MatchString(p.phone) {
		return ""
	}
	return p.phone
}
func miniInput(m Message) (command, choice, stanza string) {
	if len(m.Message) > 32<<10 {
		return
	}
	var body Object
	if json.Unmarshal(m.Message, &body) != nil {
		return
	}
	content := 0
	for k := range body {
		if k != "messageContextInfo" {
			content++
		}
	}
	if content != 1 {
		return
	} // no composite media/interactive ambiguities
	txt := str(body, "conversation")
	if ext := asObject(body["extendedTextMessage"]); txt == "" && ext != nil {
		txt = str(ext, "text")
	}
	if strings.HasPrefix(txt, "#") {
		if code, valid := miniCanonicalCode(txt[1:]); valid {
			return code, "", ""
		}
	}
	// Only actual button/list responses with a provider message reference.
	if n := asObject(body["interactiveResponseMessage"]); n != nil {
		v := asObject(n["nativeFlowResponseMessage"])
		if str(v, "name") != "quick_reply" {
			return
		}
		raw := str(v, "paramsJSON")
		if len(raw) > 8192 {
			return
		}
		var b Object
		if json.Unmarshal([]byte(raw), &b) != nil {
			return
		}
		choice = str(b, "id")
		stanza = str(asObject(n["contextInfo"]), "stanzaID")
	} else if n := asObject(body["buttonsResponseMessage"]); n != nil {
		choice = str(n, "selectedButtonId")
		stanza = str(asObject(n["contextInfo"]), "stanzaID")
	} else if n := asObject(body["listResponseMessage"]); n != nil {
		choice = str(asObject(n["singleSelectReply"]), "selectedRowId")
		stanza = str(asObject(n["contextInfo"]), "stanzaID")
	}
	if len(choice) > 128 || len(stanza) > 128 || choice == "" || stanza == "" {
		return "", "", ""
	}
	return
}
func miniSlot(cfg miniAppSettings, peer string) string {
	mac := hmac.New(sha256.New, []byte(cfg.Salt))
	mac.Write([]byte(peer))
	return hex.EncodeToString(mac.Sum(nil))
}
func miniSeen(x miniAppSession, id string) bool {
	for _, v := range x.Seen {
		if v == id {
			return true
		}
	}
	return false
}
func miniRemember(x *miniAppSession, id string) {
	x.Seen = append(x.Seen, digest(id))
	if len(x.Seen) > 128 {
		x.Seen = x.Seen[len(x.Seen)-128:]
	}
}
func miniFresh(m Message, now time.Time) bool {
	return m.Timestamp > 0 && m.Timestamp >= now.Add(-miniInputAge).Unix() && m.Timestamp <= now.Add(30*time.Second).Unix()
}

// Returns true only for owned activation/response events, so ordinary
// messages retain the existing bot and webhook pipeline unchanged.
func (s *Server) miniappInput(i Instance, m Message) bool {
	if i.Integration != "WHATSAPP-WHATSMEOW" || !miniFresh(m, time.Now()) {
		return false
	}
	command, choice, stanza := miniInput(m)
	if command == "" && choice == "" {
		return false
	}
	peer := miniPeer(m)
	id := str(m.Key, "id")
	if peer == "" || id == "" || len(id) > 128 {
		return false
	}
	cfg, _, e := s.store.miniSettings(i.ID)
	if e != nil || !cfg.Enabled || cfg.Salt == "" {
		return false
	}
	slot := miniSlot(cfg, peer)
	var x miniAppSession
	c, e := s.store.miniLoad(i.ID, miniSessionKind, slot, &x)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return false
	}
	now := time.Now().Unix()
	if command != "" {
		d, _, e := s.store.miniDefinition(i.ID, command)
		if e != nil || !d.Enabled {
			return false
		}
		if miniSeen(x, digest(id)) {
			return true
		}
		// Persist that this exact provider command was observed, even if an
		// older session is currently active. A replay arriving after its
		// terminal stage must not activate a new journey. No phone or text
		// is stored in this independent receipt.
		receiptID := miniSlot(cfg, peer+"\x00"+id)
		inserted, e := s.store.miniSave(i.ID, miniCommandReceiptKind, receiptID, "", "receipt", "", Object{"observed": now})
		if e != nil || !inserted {
			return true
		}
		if x.ID != "" && x.Generation == cfg.Generation && x.Expires > now && ((x.State == "waiting") || ((x.State == "pending" || x.State == "sending") && x.Epoch == s.miniappEpoch)) {
			return true
		}
		seen := x.Seen
		x = miniAppSession{ID: uuid.NewString(), Definition: d, Generation: cfg.Generation, Peer: peer, Node: d.Start, State: "pending", Steps: 1, Expires: now + int64(miniAppTTL/time.Second), QueuedAt: now, Epoch: s.miniappEpoch, InputID: id, Seen: seen}
		miniRemember(&x, id)
		if ok, e := s.store.miniSave(i.ID, miniSessionKind, slot, x.ID, x.State, c, x); e == nil && ok {
			s.miniappSignal()
		}
		return true
	}
	if c == "" || x.Generation != cfg.Generation || x.Peer != peer {
		return false
	}
	// Stale/replayed buttons must not start new journeys or act as generic bot
	// inputs. Only events with our current opaque prefix and stanza can advance.
	if miniSeen(x, digest(id)) {
		return true
	}
	if x.State != "waiting" || x.Expires <= now || x.Expected != stanza || x.ChoiceToken == "" || !strings.HasPrefix(choice, x.ChoiceToken+":") {
		return false
	}
	d, _, e := s.store.miniDefinition(i.ID, x.Definition.Code)
	if e != nil || !d.Enabled {
		return false
	}
	if x.Steps >= miniAppMaxSteps {
		return true
	}
	n, ok := miniNode(x.Definition, x.Node)
	if !ok {
		return true
	}
	selection := strings.TrimPrefix(choice, x.ChoiceToken+":")
	for _, o := range n.Options {
		if o.ID != selection {
			continue
		}
		x.Choices = append(x.Choices, miniAppSelection{Node: x.Node, Option: o.ID})
		x.Node = o.Next
		x.State = "pending"
		x.Steps++
		x.QueuedAt = now
		x.Epoch = s.miniappEpoch
		x.InputID = id
		x.SelectedOption = selection
		x.Expected = ""
		x.ChoiceToken = ""
		miniRemember(&x, id)
		if ok, e := s.store.miniSave(i.ID, miniSessionKind, slot, x.ID, x.State, c, x); e == nil && ok {
			s.miniappSignal()
		}
		return true
	}
	return false
}

func miniRequest(x miniAppSession, n MiniAppNode) (string, Request) {
	disable := false
	r := Request{Number: x.Peer, LinkPreview: &disable}
	if len(n.Options) == 0 {
		r.Text = n.Text
		return "sendText", r
	}
	if len(n.Options) <= 3 {
		r.TemplateLayout = &nativeTemplateLayout{Body: n.Text}
		for _, o := range n.Options {
			r.Buttons = append(r.Buttons, Object{"type": "reply", "displayText": o.Label, "id": x.ChoiceToken + ":" + o.ID})
		}
		return "sendButtons", r
	}
	r.Title = x.Definition.Name
	r.Description = n.Text
	r.ButtonText = "Escolher"
	rows := []any{}
	for _, o := range n.Options {
		rows = append(rows, Object{"rowId": x.ChoiceToken + ":" + o.ID, "title": o.Label})
	}
	r.Sections = []Object{{"title": "Opções", "rows": rows}}
	return "sendList", r
}

// A claim is persisted before provider send. 'sending' is deliberately never
// replayed: a crash or provider error leaves an uncertain receipt.
func (s *Server) miniappWork(instance, slot string) {
	var x miniAppSession
	c, e := s.store.miniLoad(instance, miniSessionKind, slot, &x)
	if e != nil || x.State != "pending" {
		return
	}
	cfg, _, e := s.store.miniSettings(instance)
	if e != nil {
		return
	}
	d, _, e := s.store.miniDefinition(instance, x.Definition.Code)
	stop := ""
	if x.Epoch != s.miniappEpoch {
		stop = "interrupted"
	} else if x.Expires <= time.Now().Unix() || x.QueuedAt < time.Now().Add(-miniInputAge).Unix() {
		stop = "expired"
	} else if !cfg.Enabled || cfg.Generation != x.Generation || e != nil || !d.Enabled {
		stop = "cancelled"
	}
	n, valid := miniNode(x.Definition, x.Node)
	if !valid {
		stop = "failed"
	}
	if stop != "" {
		x.State = stop
		_, _ = s.store.miniSave(instance, miniSessionKind, slot, x.ID, x.State, c, x)
		return
	}
	i, e := scanInstance(s.store.db.QueryRow("SELECT "+cols+" FROM instances WHERE id=?", instance))
	if e != nil || i.Integration != "WHATSAPP-WHATSMEOW" {
		return
	}
	engine, e := s.engine(i)
	if e != nil || engine.State() != "open" {
		x.State = "disconnected"
		_, _ = s.store.miniSave(instance, miniSessionKind, slot, x.ID, x.State, c, x)
		return
	}
	x.State = "sending"
	x.ChoiceToken = uuid.NewString()
	ok, e := s.store.miniSave(instance, miniSessionKind, slot, x.ID, x.State, c, x)
	if e != nil || !ok {
		return
	}
	c, e = s.store.miniLoad(instance, miniSessionKind, slot, &x)
	if e != nil || x.State != "sending" {
		return
	}
	// Recheck enablement just before the external operation, never retry.
	cfg, _, e = s.store.miniSettings(instance)
	latest, _, defErr := s.store.miniDefinition(instance, x.Definition.Code)
	if e != nil || !cfg.Enabled || cfg.Generation != x.Generation || defErr != nil || !latest.Enabled {
		x.State = "cancelled"
		_, _ = s.store.miniSave(instance, miniSessionKind, slot, x.ID, x.State, c, x)
		return
	}
	op, req := miniRequest(x, n)
	ctx, cancel := context.WithTimeout(s.ctx, 90*time.Second)
	m, e := engine.Send(ctx, op, req)
	cancel()
	if e != nil || str(m.Key, "id") == "" {
		x.State = "uncertain"
	} else {
		m.InstanceID = i.ID
		x.Expected = str(m.Key, "id")
		x.State = "waiting"
		if len(n.Options) == 0 {
			x.State = "completed"
		}
		if e = s.persistTemplateSend(i, m); e != nil {
			x.State = "uncertain"
		}
	}
	ok, e = s.store.miniSave(instance, miniSessionKind, slot, x.ID, x.State, c, x)
	if e == nil && ok {
		// The normal inbound and send.message webhooks are retained. This
		// optional event contains correlation only, never conversation content.
		s.enqueue(i, Event{Name: "miniapp.transition", Data: miniSessionPublic(x, cfg, s.miniappEpoch)})
	}
}
func (s *Server) miniappSignal() {
	select {
	case s.miniappWake <- struct{}{}:
	default:
	}
}
func (s *Server) miniappPrune() {
	cutoff := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339Nano)
	for _, kind := range []string{miniSessionKind, miniCommandReceiptKind} {
		rows, e := s.store.db.Query("SELECT instance_id,id,cipher FROM integration_records WHERE record_kind=? AND updated<? LIMIT 200", kind, cutoff)
		if e != nil {
			continue
		}
		var entries [][3]string
		for rows.Next() {
			var entry [3]string
			if rows.Scan(&entry[0], &entry[1], &entry[2]) == nil {
				entries = append(entries, entry)
			}
		}
		rows.Close()
		for _, entry := range entries {
			_, _ = s.store.db.Exec("DELETE FROM integration_records WHERE instance_id=? AND record_kind=? AND id=? AND cipher=? AND updated<?", entry[0], kind, entry[1], entry[2], cutoff)
		}
	}
}
func (s *Server) miniappWorker() {
	defer s.wg.Done()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	cleanup := time.NewTicker(time.Hour)
	defer cleanup.Stop()
	s.miniappSignal()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.miniappWake:
		case <-t.C:
		case <-cleanup.C:
			s.miniappPrune()
		}
		rows, e := s.store.db.Query("SELECT instance_id,id FROM integration_records WHERE record_kind=? AND record_name=? ORDER BY updated LIMIT 16", miniSessionKind, "pending")
		if e != nil {
			continue
		}
		var jobs [][2]string
		for rows.Next() {
			var job [2]string
			if rows.Scan(&job[0], &job[1]) == nil {
				jobs = append(jobs, job)
			}
		}
		rows.Close()
		if len(jobs) >= 16 {
			s.miniappSignal()
		}
		for _, job := range jobs {
			if s.ctx.Err() != nil {
				return
			}
			s.miniappWork(job[0], job[1])
		}
	}
}
