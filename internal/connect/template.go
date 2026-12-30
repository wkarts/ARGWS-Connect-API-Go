package connect

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"io"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var templateName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
var templateLanguage = regexp.MustCompile(`^[a-z]{2,3}(?:_[A-Z]{2})?$`)
var templatePlaceholder = regexp.MustCompile(`\{\{([1-9][0-9]*)\}\}`)

type TemplateComponent struct {
	Type                      string           `json:"type"`
	Text                      string           `json:"text"`
	Format                    string           `json:"format,omitempty"`
	Buttons                   []TemplateButton `json:"buttons,omitempty"`
	AddSecurityRecommendation *bool            `json:"add_security_recommendation,omitempty"`
	CodeExpirationMinutes     *int             `json:"code_expiration_minutes,omitempty"`
}
type LocalTemplate struct {
	ID, InstanceID, Name, Language string
	Components                     []TemplateComponent
	Enabled                        bool
	Version                        int
	Created, Updated               string
	Deleted                        bool
}

func (t LocalTemplate) public() Object {
	return Object{"id": t.ID, "name": t.Name, "language": t.Language, "category": templateCategory(t), "components": t.Components, "status": "APPROVED", "approved": true, "source": "connectapi_local", "execution": templateExecution(t), "approval_scope": "local", "official_approval": false, "enabled": t.Enabled && !t.Deleted, "available": t.Enabled && !t.Deleted, "version": t.Version, "created_at": t.Created, "updated_at": t.Updated}
}
func localTemplateMetadata(t LocalTemplate) Object {
	return Object{"template": Object{"id": t.ID, "name": t.Name, "language": t.Language, "version": t.Version, "source": "connectapi_local", "execution": templateExecution(t), "status": "APPROVED", "approved": true, "approval_scope": "local", "official_approval": false}}
}
func templateIdentity(name, language string) error {
	if !templateName.MatchString(name) || !templateLanguage.MatchString(language) {
		return bad("invalid template name or language")
	}
	return nil
}
func placeholders(text string) (int, error) {
	max := 0
	seen := map[int]bool{}
	for _, m := range templatePlaceholder.FindAllStringSubmatch(text, -1) {
		i, e := strconv.Atoi(m[1])
		if e != nil || i > 20 {
			return 0, bad("placeholders must use 1–20")
		}
		seen[i] = true
		max = maxi(max, i)
	}
	rest := templatePlaceholder.ReplaceAllString(text, "")
	if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
		return 0, bad("invalid placeholder")
	}
	for i := 1; i <= max; i++ {
		if !seen[i] {
			return 0, bad("placeholders must be consecutive")
		}
	}
	return max, nil
}
func maxi(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func validateTemplate(v []TemplateComponent) ([]TemplateComponent, error) {
	if hasTemplateOTP(v) {
		return validateAuthenticationTemplate(v)
	}
	if len(v) < 1 || len(v) > 4 {
		return nil, bad("BODY and optional HEADER/FOOTER/BUTTONS required")
	}
	seen := map[string]bool{}
	order := map[string]int{"HEADER": 0, "BODY": 1, "FOOTER": 2, "BUTTONS": 3}
	total := 0
	for i := range v {
		c := &v[i]
		c.Type = strings.ToUpper(c.Type)
		if c.AddSecurityRecommendation != nil || c.CodeExpirationMinutes != nil {
			return nil, bad("authentication fields require OTP COPY_CODE")
		}
		if _, ok := order[c.Type]; !ok || seen[c.Type] {
			return nil, bad("invalid or duplicate template component")
		}
		seen[c.Type] = true
		if c.Type == "BUTTONS" {
			if c.Text != "" || c.Format != "" {
				return nil, bad("BUTTONS cannot contain text or header format")
			}
			if e := validateTemplateButtons(c.Buttons); e != nil {
				return nil, e
			}
			continue
		}
		if len(c.Buttons) != 0 {
			return nil, bad("buttons only valid in BUTTONS component")
		}
		// Extension to the original text-only definition: media headers
		// store a format, not a remote asset or an account credential.
		if c.Type == "HEADER" && templateMediaFormat(c.Format) != "" {
			c.Format = strings.ToUpper(c.Format)
			if c.Text != "" {
				return nil, bad("media header cannot contain text")
			}
			continue
		}
		limit := 60
		if c.Type == "BODY" {
			limit = 4096
		}
		if strings.TrimSpace(c.Text) == "" || len([]rune(c.Text)) > limit || strings.ContainsRune(c.Text, 0) {
			return nil, bad("invalid template text")
		}
		if c.Type == "HEADER" {
			if c.Format != "" && c.Format != "TEXT" {
				return nil, bad("unsupported template header format")
			}
			c.Format = "TEXT"
		} else if c.Format != "" {
			return nil, bad("format only valid for HEADER")
		}
		n, e := placeholders(c.Text)
		if e != nil {
			return nil, e
		}
		if c.Type != "BODY" && n > 0 {
			return nil, bad("only BODY may contain variables")
		}
		total += len([]rune(c.Text))
	}
	textParts := len(v)
	if seen["BUTTONS"] {
		textParts--
	}
	if !seen["BODY"] || total+2*(textParts-1) > 4096 {
		return nil, bad("BODY required, max 4096 characters")
	}
	sort.Slice(v, func(i, j int) bool { return order[v[i].Type] < order[v[j].Type] })
	return v, nil
}

type TemplateMediaParameter struct {
	Link     string `json:"link,omitempty"`
	ID       string `json:"id,omitempty"`
	Filename string `json:"filename,omitempty"`
	MIME     string `json:"mime_type,omitempty"`
}
type TemplateParameter struct {
	Type       string                  `json:"type"`
	Text       string                  `json:"text,omitempty"`
	Image      *TemplateMediaParameter `json:"image,omitempty"`
	Video      *TemplateMediaParameter `json:"video,omitempty"`
	Document   *TemplateMediaParameter `json:"document,omitempty"`
	Payload    string                  `json:"payload,omitempty"`
	CouponCode string                  `json:"coupon_code,omitempty"`
}
type TemplateArguments struct {
	Type       string              `json:"type"`
	SubType    string              `json:"sub_type,omitempty"`
	Index      string              `json:"index,omitempty"`
	Parameters []TemplateParameter `json:"parameters"`
}

func renderTemplate(t LocalTemplate, args []TemplateArguments) (string, error) {
	parts, e := renderTemplateParts(t, args)
	if e != nil {
		return "", e
	}
	return strings.Join(parts, "\n\n"), nil
}

func renderTemplateParts(t LocalTemplate, args []TemplateArguments) ([]string, error) {
	if !t.Enabled || t.Deleted {
		return nil, conflict("template unavailable")
	}
	p := map[string][]string{}
	has := map[string]bool{}
	for _, c := range t.Components {
		if c.Type == "BUTTONS" || (c.Type == "HEADER" && templateMediaFormat(c.Format) != "") {
			return nil, bad("media header requires native delivery")
		}
		has[c.Type] = true
	}
	for _, a := range args {
		typ := strings.ToUpper(a.Type)
		if !has[typ] || (typ != "HEADER" && typ != "BODY") || a.Index != "" || a.SubType != "" {
			return nil, bad("invalid component arguments")
		}
		if _, ok := p[typ]; ok {
			return nil, bad("duplicate component arguments")
		}
		values := []string{}
		if len(a.Parameters) > 20 {
			return nil, bad("too many parameters")
		}
		for _, v := range a.Parameters {
			if v.Type != "text" || v.Payload != "" || v.CouponCode != "" || v.Image != nil || v.Video != nil || v.Document != nil || strings.TrimSpace(v.Text) == "" || len([]rune(v.Text)) > 1024 || strings.ContainsRune(v.Text, 0) {
				return nil, bad("invalid text parameter")
			}
			values = append(values, v.Text)
		}
		p[typ] = values
	}
	out := []string{}
	for _, c := range t.Components {
		n, e := placeholders(c.Text)
		if e != nil {
			return nil, e
		}
		values := p[c.Type]
		if len(values) != n {
			return nil, bad("incorrect parameter count")
		}
		out = append(out, templatePlaceholder.ReplaceAllStringFunc(c.Text, func(m string) string {
			i, _ := strconv.Atoi(templatePlaceholder.FindStringSubmatch(m)[1])
			return values[i-1]
		}))
	}
	v := strings.Join(out, "\n\n")
	if len([]rune(v)) > 4096 {
		return nil, bad("rendered text exceeds 4096 characters")
	}
	return out, nil
}

const templateCols = "id,instance_id,name,language,components,enabled,version,created,updated,deleted"

func readTemplate(r interface{ Scan(...any) error }) (LocalTemplate, error) {
	var t LocalTemplate
	var c string
	e := r.Scan(&t.ID, &t.InstanceID, &t.Name, &t.Language, &c, &t.Enabled, &t.Version, &t.Created, &t.Updated, &t.Deleted)
	if e == nil {
		e = json.Unmarshal([]byte(c), &t.Components)
	}
	return t, e
}
func (s *Store) Template(i, name, lang string) (LocalTemplate, error) {
	return readTemplate(s.db.QueryRow("SELECT "+templateCols+" FROM local_templates WHERE instance_id=? AND name=? AND language=?", i, name, lang))
}
func (s *Store) TemplateCreate(i, name, lang string, components []TemplateComponent, enabled bool) (LocalTemplate, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	t := LocalTemplate{ID: "lt_" + uuid.NewString(), InstanceID: i, Name: name, Language: lang, Components: components, Enabled: enabled, Version: 1, Created: now, Updated: now}
	b, _ := json.Marshal(components)
	_, e := s.db.Exec("INSERT INTO local_templates(id,instance_id,name,language,components,enabled,version,created,updated) VALUES(?,?,?,?,?,?,?,?,?)", t.ID, i, name, lang, string(b), enabled, 1, now, now)
	if e != nil {
		return t, conflict("template identity already exists or could not be saved")
	}
	return t, nil
}
func (s *Store) TemplateList(i, after string, limit int) ([]LocalTemplate, error) {
	r, e := s.db.Query("SELECT "+templateCols+" FROM local_templates WHERE instance_id=? AND deleted=0 AND id>? ORDER BY id LIMIT ?", i, after, limit)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	out := []LocalTemplate{}
	for r.Next() {
		t, e := readTemplate(r)
		if e != nil {
			return nil, e
		}
		out = append(out, t)
	}
	return out, r.Err()
}
func (s *Store) TemplateUpdate(i, name, lang string, version int, components *[]TemplateComponent, enabled *bool, archive bool) (LocalTemplate, error) {
	t, e := s.Template(i, name, lang)
	if errors.Is(e, sql.ErrNoRows) || e == nil && (t.Deleted || t.Version != version) {
		return t, conflict("template changed, archived or not found")
	}
	if e != nil {
		return t, e
	}
	if components != nil {
		t.Components = *components
	}
	if enabled != nil {
		t.Enabled = *enabled
	}
	if archive {
		t.Deleted = true
		t.Enabled = false
	}
	b, _ := json.Marshal(t.Components)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	r, e := s.db.Exec("UPDATE local_templates SET components=?,enabled=?,deleted=?,version=version+1,updated=? WHERE instance_id=? AND name=? AND language=? AND version=? AND deleted=0", string(b), t.Enabled, t.Deleted, now, i, name, lang, version)
	if e != nil {
		return t, e
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return t, conflict("template changed concurrently")
	}
	t.Version++
	t.Updated = now
	return t, nil
}

// Node validates an explicitly provided version rather than interpreting
// malformed, zero, fractional or negative values as an omitted version.
func localTemplateVersion(raw Object, fields ...string) (int, error) {
	version := 0
	for _, field := range fields {
		value, exists := raw[field]
		if !exists {
			continue
		}
		n, ok := value.(float64)
		if !ok || n < 1 || n > 2147483647 || math.Trunc(n) != n {
			return 0, bad("template version must be a positive integer")
		}
		if version != 0 && int(n) != version {
			return 0, bad("conflicting template versions")
		}
		version = int(n)
	}
	return version, nil
}

func (s *Server) localTemplatePage(w http.ResponseWriter, r *http.Request, i Instance) {
	var e error
	limit := 100
	query := r.URL.Query()
	for _, k := range []string{"limit", "after"} {
		if values, ok := query[k]; ok && (len(values) != 1 || values[0] == "") {
			writeError(w, bad("invalid template pagination"))
			return
		}
	}
	if v := query.Get("limit"); v != "" {
		limit, e = strconv.Atoi(v)
		if e != nil || limit < 1 || limit > 100 {
			writeError(w, bad("invalid limit"))
			return
		}
	}
	after := query.Get("after")
	if after != "" {
		if !strings.HasPrefix(after, "lt_") {
			writeError(w, bad("invalid cursor"))
			return
		}
		if _, e = uuid.Parse(strings.TrimPrefix(after, "lt_")); e != nil {
			writeError(w, bad("invalid cursor"))
			return
		}
	}
	rows, e := s.store.TemplateList(i.ID, after, limit+1)
	if e != nil {
		writeError(w, e)
		return
	}
	data := []Object{}
	for _, t := range rows[:min(len(rows), limit)] {
		data = append(data, t.public())
	}
	execution := "rendered_text"
	for _, row := range data {
		if str(row, "execution") != "rendered_text" {
			execution = "mixed_local"
			break
		}
	}
	res := Object{"data": data, "connect_api": Object{"source": "connectapi_local", "execution": execution, "status": "APPROVED", "approved": true, "approval_scope": "local", "official_approval": false}}
	if len(rows) > limit {
		cursor := rows[limit-1].ID
		res["paging"] = Object{"cursors": Object{"after": cursor}, "next": "?after=" + cursor + "&limit=" + strconv.Itoa(limit)}
	}
	write(w, 200, res)
}
func (s *Server) localTemplate(w http.ResponseWriter, r *http.Request, op string) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if i.Integration != "WHATSAPP-WHATSMEOW" {
		writeError(w, ErrUnsupported)
		return
	}
	if op == "find" {
		s.localTemplatePage(w, r, i)
		return
	}
	var b struct {
		Name       string               `json:"name"`
		Language   string               `json:"language"`
		Version    int                  `json:"version"`
		Components *[]TemplateComponent `json:"components"`
		Category   string               `json:"category"`
		Enabled    *bool                `json:"enabled"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if e = dec.Decode(&b); e != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, bad("invalid template definition"))
		return
	}
	if e = templateIdentity(b.Name, b.Language); e != nil {
		writeError(w, e)
		return
	}
	if b.Components != nil {
		v, e := validateTemplate(*b.Components)
		if e != nil {
			writeError(w, e)
			return
		}
		if hasTemplateOTP(v) {
			if b.Category != "" && b.Category != "AUTHENTICATION" {
				writeError(w, bad("OTP requires AUTHENTICATION category"))
				return
			}
			if _, e := authenticationLayout(b.Language, v); e != nil {
				writeError(w, e)
				return
			}
		} else if b.Category != "" && b.Category != "OPENING" {
			writeError(w, bad("unsupported local template category"))
			return
		}
		b.Components = &v
	}
	switch op {
	case "create":
		if b.Components == nil {
			writeError(w, bad("components required"))
			return
		}
		enabled := true
		if b.Enabled != nil {
			enabled = *b.Enabled
		}
		t, e := s.store.TemplateCreate(i.ID, b.Name, b.Language, *b.Components, enabled)
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 201, t.public())
	case "edit", "delete":
		if b.Version < 1 || op == "edit" && b.Components == nil && b.Enabled == nil {
			writeError(w, bad("current version and changes required"))
			return
		}
		t, e := s.store.TemplateUpdate(i.ID, b.Name, b.Language, b.Version, b.Components, b.Enabled, op == "delete")
		if e != nil {
			writeError(w, e)
			return
		}
		if op == "delete" {
			write(w, 200, Object{"success": true})
			return
		}
		write(w, 200, t.public())
	}
}
func (s *Server) sendTemplate(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if i.Integration != "WHATSAPP-WHATSMEOW" {
		writeError(w, ErrUnsupported)
		return
	}

	raw := Object{}
	if e = decode(w, r, &raw); e != nil {
		writeError(w, e)
		return
	}
	raw = normalizePayload(raw)
	name := str(raw, "name")
	lang := str(raw, "language")
	if obj, ok := raw["language"].(map[string]any); ok {
		lang = str(obj, "code")
	}
	if e = templateIdentity(name, lang); e != nil {
		writeError(w, e)
		return
	}
	var args []TemplateArguments
	v, _ := json.Marshal(raw["components"])
	dec := json.NewDecoder(bytes.NewReader(v))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&args); e != nil {
		writeError(w, bad("invalid template arguments"))
		return
	}
	t, e := s.store.Template(i.ID, name, lang)
	if e != nil {
		writeError(w, e)
		return
	}
	ver, e := localTemplateVersion(raw, "version")
	if e != nil {
		writeError(w, e)
		return
	}
	if ver > 0 && ver != t.Version {
		writeError(w, conflict("template version changed"))
		return
	}
	number := str(raw, "number")
	if !phonePattern.MatchString(number) {
		writeError(w, bad("international phone required"))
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
	var q json.RawMessage
	if value, ok := raw["quoted"]; ok {
		q, _ = json.Marshal(value)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	op, request, e := s.templateDelivery(ctx, i, t, args, Request{Number: number, Delay: intv(raw, "delay"), Quoted: q})
	if e != nil {
		writeError(w, e)
		return
	}
	m, e := engine.Send(ctx, op, request)
	if e != nil {
		writeError(w, e)
		return
	}
	m.InstanceID = i.ID
	if e = s.persistTemplateSend(i, m); e != nil {
		write(w, 202, Object{"key": m.Key, "warning": "Message accepted; local persistence failed, do not resend automatically"})
		return
	}
	b, _ := json.Marshal(m)
	res := Object{}
	_ = json.Unmarshal(b, &res)
	res["connect_api"] = localTemplateMetadata(t)
	write(w, 201, res)
}
