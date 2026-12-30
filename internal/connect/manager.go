package connect

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"connect-api-go/docs"
)

func (s *Server) managerAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !s.admin(r) {
		write(w, 403, Object{"error": "Acesso administrativo necessário."})
		return false
	}
	return true
}
func (s *Store) config(key string, defaultValue Object) (Object, error) {
	var raw string
	err := s.db.QueryRow("SELECT body FROM manager_settings WHERE key=?", key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultValue, nil
	}
	if err != nil {
		return nil, err
	}
	var row Object
	err = json.Unmarshal([]byte(raw), &row)
	return row, err
}
func (s *Store) saveConfig(key string, version int, body Object) error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var current int
	e = tx.QueryRow("SELECT version FROM manager_settings WHERE key=?", key).Scan(&current)
	body["version"] = version + 1
	body["updatedAt"] = time.Now().UTC().Format(time.RFC3339Nano)
	b, e2 := json.Marshal(body)
	if e2 != nil {
		return e2
	}
	if errors.Is(e, sql.ErrNoRows) {
		if version != 1 {
			return &ResponseError{409, "Configuration changed"}
		}
		_, e = tx.Exec("INSERT INTO manager_settings(key,version,body) VALUES(?,?,?)", key, version+1, string(b))
	} else if e == nil {
		if current != version {
			return &ResponseError{409, "Configuration changed"}
		}
		_, e = tx.Exec("UPDATE manager_settings SET version=?,body=? WHERE key=? AND version=?", version+1, string(b), key, version)
	}
	if e != nil {
		return e
	}
	return tx.Commit()
}
func frameOrigins(values []any) ([]string, error) {
	if len(values) > 12 {
		return nil, bad("At most 12 origins")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, v := range values {
		raw, ok := v.(string)
		if !ok {
			return nil, bad("Invalid iframe origin")
		}
		raw = strings.TrimSpace(raw)
		if len(raw) > 300 || strings.ContainsAny(raw, "*\r\n\t ;\\") {
			return nil, bad("Invalid iframe origin")
		}
		u, e := url.Parse(raw)
		if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return nil, bad("Provide origin without path or credentials")
		}
		local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
		if u.Scheme != "https" && !(local && u.Scheme == "http" && os.Getenv("NODE_ENV") != "production" && os.Getenv("NODE_ENV") != "PROD") {
			return nil, bad("HTTPS origin required")
		}
		origin := strings.ToLower(u.Scheme + "://" + u.Host)
		if !seen[origin] {
			seen[origin] = true
			out = append(out, origin)
		}
	}
	return out, nil
}
func (s *Server) embeddingSettings() (Object, error) {
	d := Object{"version": 1, "configured": false, "enabled": false, "allowedOrigins": []string{}, "updatedAt": nil}
	row, e := s.store.config("embedding", d)
	if e != nil {
		return nil, e
	}
	configured := boolv(row, "configured")
	source := "database"
	if !configured {
		source = "environment"
		flag := strings.ToLower(os.Getenv("MANAGER_IFRAME_ENABLED"))
		if flag == "true" || flag == "1" || flag == "yes" || flag == "on" {
			raw := strings.Fields(strings.ReplaceAll(os.Getenv("MANAGER_FRAME_ANCESTORS"), ",", " "))
			var vs []any
			for _, v := range raw {
				if v != "'self'" {
					vs = append(vs, v)
				}
			}
			if origins, e := frameOrigins(vs); e == nil && len(origins) > 0 {
				row["enabled"] = true
				row["allowedOrigins"] = origins
			}
		}
	}
	vals := []string{}
	switch v := row["allowedOrigins"].(type) {
	case []string:
		vals = v
	case []any:
		var err error
		vals, err = frameOrigins(v)
		if err != nil {
			row["enabled"] = false
		}
	}
	ancestors := "'none'"
	media := "self"
	if boolv(row, "enabled") && len(vals) > 0 {
		ancestors = "'self' " + strings.Join(vals, " ")
		for _, o := range vals {
			media += " \"" + o + "\""
		}
	}
	row["enabled"] = ancestors != "'none'"
	row["allowedOrigins"] = vals
	row["effectiveFrameAncestors"] = ancestors
	row["permissionsPolicy"] = fmt.Sprintf("camera=(%s), microphone=(%s), geolocation=()", media, media)
	row["source"] = source
	row["allowAnyOrigin"] = false
	return row, nil
}
func (s *Server) embedding(w http.ResponseWriter, r *http.Request) {
	if !s.managerAdmin(w, r) {
		return
	}
	if r.Method == "PUT" {
		var b Object
		if e := decode(w, r, &b); e != nil {
			writeError(w, e)
			return
		}
		on, ok := b["enabled"].(bool)
		raw, ok2 := b["allowedOrigins"].([]any)
		ver := intv(b, "version")
		if len(b) != 3 || !ok || !ok2 || ver < 1 {
			writeError(w, bad("Invalid embedding configuration"))
			return
		}
		origins, e := frameOrigins(raw)
		if e != nil {
			writeError(w, e)
			return
		}
		if on && len(origins) == 0 {
			writeError(w, bad("At least one origin is required"))
			return
		}
		if e = s.store.saveConfig("embedding", ver, Object{"configured": true, "enabled": on, "allowedOrigins": origins}); e != nil {
			writeError(w, e)
			return
		}
	}
	v, e := s.embeddingSettings()
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, v)
}
func (s *Server) operations(w http.ResponseWriter, r *http.Request) {
	if !s.managerAdmin(w, r) {
		return
	}
	op := strings.TrimPrefix(r.URL.Path, "/operations/")
	allowed := map[string][]string{"snapshot": {}, "statistics": {"from", "to"}, "history": {"from", "to", "cursor", "limit"}, "archives": {}, "export": {"day", "format"}}
	fields, ok := allowed[op]
	if !ok {
		writeError(w, bad("Invalid operation"))
		return
	}
	q := url.Values{}
	for k, v := range r.URL.Query() {
		found := false
		for _, x := range fields {
			if k == x {
				found = true
			}
		}
		if !found || len(v) != 1 || len(v[0]) > 256 {
			writeError(w, bad("Invalid filter"))
			return
		}
		q.Set(k, v[0])
	}
	target, token := os.Getenv("OPERATIONS_AGENT_URL"), os.Getenv("OPERATIONS_AGENT_TOKEN")
	if target == "" || token == "" {
		s.operationsNative.handle(w, r, op)
		return
	}
	u, e := url.Parse(target)
	if target == "" || token == "" || e != nil || validURL(target) != nil || u.RawQuery != "" || u.Fragment != "" {
		write(w, 503, Object{"error": "Serviço operacional indisponível."})
		return
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + op
	u.RawQuery = q.Encode()
	req, e := http.NewRequestWithContext(r.Context(), "GET", u.String(), nil)
	if e != nil {
		writeError(w, e)
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	// Only the explicitly configured host is permitted; no cross-host redirects.
	resp, e := s.network.Client.Do(req)
	if e != nil {
		write(w, 503, Object{"error": "Serviço operacional indisponível."})
		return
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (32<<20)+1))
	if e != nil || len(raw) > 32<<20 {
		write(w, 503, Object{"error": "Resposta operacional indisponível."})
		return
	}
	content := resp.Header.Get("Content-Type")
	if content == "" {
		content = "application/json"
	}
	w.Header().Set("Content-Type", content)
	if d := resp.Header.Get("Content-Disposition"); d != "" {
		w.Header().Set("Content-Disposition", d)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
}

// Serve the existing Manager SPA from an immutable, operator-selected build directory.
func (s *Server) managerView(w http.ResponseWriter, r *http.Request) {
	// The public reference is embedded in the binary and intentionally works
	// in a same-origin iframe even when the Manager forbids external framing.
	if r.URL.Path == "/manager/docs" {
		http.Redirect(w, r, docs.Prefix, http.StatusTemporaryRedirect)
		return
	}
	if strings.HasPrefix(r.URL.Path, docs.Prefix) {
		docs.Serve(w, r)
		return
	}

	dir := managerDirectory()
	policy, e := s.embeddingSettings()
	if e != nil {
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	} else {
		w.Header().Set("Content-Security-Policy", "frame-ancestors "+str(policy, "effectiveFrameAncestors"))
		w.Header().Set("Permissions-Policy", str(policy, "permissionsPolicy"))
	}
	if r.URL.Path == "/manager/assets/runtime-config.js" {
		speech, _, _, _ := speechConfig()
		menu := readManagerMenuConfig(s.dataDir)
		features := Object{"voice": true, "pairingSnapshot": true, "voiceExtensions": false, "voiceQueues": false, "flows": false, "automations": false, "docs": true, "conversations": menu.Conversations, "contacts": menu.Contacts, "messages": menu.Messages, "instanceTestMessage": true, "testMessageContacts": menu.Contacts, "users": false, "permissions": false, "audit": false, "security": false, "updates": false, "settings": true, "storage": true, "backup": true, "transcription": speech, "dictation": speech && nativeDefaultEnabled("DICTATION_ENABLED"), "pusher": externalEnabled("pusher"), "sqs": externalEnabled("sqs"), "findhub": os.Getenv("FINDHUB_UPSTREAM_URL") != "" || nativeFindHubEnabled(), "findhubExternal": os.Getenv("FINDHUB_UPSTREAM_URL") != "", "findhubNative": nativeFindHubEnabled(), "metaBusiness": false, "metaCompat": s.graphEnabled()}
		config, _ := json.Marshal(Object{"appVersion": Version, "compatibility": "current", "authMode": "access-code", "features": features})
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("window.__CONNECT_WEB__ = " + string(config) + ";\n"))
		return
	}
	if r.URL.Path == "/manager" {
		http.Redirect(w, r, "/manager/", http.StatusTemporaryRedirect)
		return
	}
	rel := strings.TrimPrefix(r.URL.Path, "/manager/")
	if rel == "" {
		rel = "index.html"
	}
	if strings.Contains(rel, "\\") || strings.HasPrefix(rel, ".") || strings.Contains(rel, "/../") || rel == "downloads" || strings.HasPrefix(rel, "downloads/") {
		http.NotFound(w, r)
		return
	}
	f := filepath.Join(dir, rel)
	info, e := os.Stat(f)
	if e != nil || info.IsDir() {
		if strings.Contains(filepath.Base(rel), ".") {
			http.NotFound(w, r)
			return
		}
		f = filepath.Join(dir, "index.html")
	}
	if _, e = os.Stat(f); e != nil {
		write(w, 503, Object{"error": "Manager bundle unavailable; build the packaged frontend"})
		return
	}
	http.ServeFile(w, r, f)
}
