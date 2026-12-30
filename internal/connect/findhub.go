package connect

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const findHubProvider = "GOOGLE-FIND-HUB"

type findHubBinding struct {
	RemoteName string `json:"remoteName"`
	Token      string `json:"token"`
}

func (s *Server) findHubURL() (string, error) {
	raw := strings.TrimRight(os.Getenv("FINDHUB_UPSTREAM_URL"), "/")
	if raw == "" {
		return "", &ResponseError{503, "Find Hub upstream is not configured"}
	}
	u, e := url.Parse(raw)
	if e != nil || validURL(raw) != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", &ResponseError{503, "Invalid Find Hub upstream configuration"}
	}
	// An explicitly configured private hostname must also be allowed by ALLOWED_PRIVATE_HOSTS.
	return raw, nil
}
func (s *Store) findHubBinding(id string) (findHubBinding, error) {
	var remote, cipher string
	var b findHubBinding
	e := s.db.QueryRow("SELECT remote_name,token_cipher FROM findhub_bindings WHERE instance_id=?", id).Scan(&remote, &cipher)
	if e != nil {
		return b, e
	}
	token, e := s.openValue("findhub:"+id, cipher)
	b = findHubBinding{RemoteName: remote, Token: token}
	return b, e
}
func (s *Store) insertFindHub(i Instance, localToken string, remote findHubBinding) error {
	local, e := s.seal(i.ID, localToken)
	if e != nil {
		return e
	}
	cipher, e := s.seal("findhub:"+i.ID, remote.Token)
	if e != nil {
		return e
	}
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec("INSERT INTO instances(id,name,integration,number,token_hash,token_cipher,created_at,settings,webhook) VALUES(?,?,?,?,?,?,?,?,?)", i.ID, i.Name, i.Integration, "", i.TokenHash, local, i.Created, "{}", "{}")
	if e != nil {
		return e
	}
	_, e = tx.Exec("INSERT INTO findhub_bindings(instance_id,remote_name,token_cipher) VALUES(?,?,?)", i.ID, remote.RemoteName, cipher)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Server) findHubRequest(ctx context.Context, b findHubBinding, method, path, query, content string, body io.Reader, stream bool) (*http.Response, error) {
	endpoint, e := s.findHubURL()
	if e != nil {
		return nil, e
	}
	req, e := http.NewRequestWithContext(ctx, method, endpoint+path, body)
	if e != nil {
		return nil, e
	}
	req.URL.RawQuery = query
	req.Header.Set("apikey", b.Token)
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	// Never follow redirects or forward any client cookies, auth headers, or global API key.
	c := *s.network.Client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("Find Hub redirect blocked") }
	if stream {
		c.Timeout = 0
	} else {
		c.Timeout = 150 * time.Second
	}
	resp, e := c.Do(req)
	if e != nil {
		return nil, &ResponseError{503, "Find Hub upstream unavailable"}
	}
	return resp, nil
}
func (s *Server) findHubBind(w http.ResponseWriter, r *http.Request, b Object) {
	switch str(b, "findHubMode") {
	case "native":
		s.nativeFindHubBind(w, r, b)
		return
	case "":
		if nativeFindHubEnabled() && os.Getenv("FINDHUB_UPSTREAM_URL") == "" {
			s.nativeFindHubBind(w, r, b)
			return
		}
	case "external":
	default:
		writeError(w, bad("Invalid Find Hub mode"))
		return
	}
	name, local := str(b, "instanceName"), str(b, "token")
	if !namePattern.MatchString(name) {
		writeError(w, bad("Invalid local instance name"))
		return
	}
	if _, e := s.store.Get(name); e == nil {
		writeError(w, conflict("instance name already exists"))
		return
	}
	cfg := map[string]findHubBinding{}
	if v := os.Getenv("FINDHUB_UPSTREAM_INSTANCES_JSON"); v != "" {
		if json.Unmarshal([]byte(v), &cfg) != nil {
			writeError(w, &ResponseError{503, "Invalid Find Hub bindings configuration"})
			return
		}
	}
	upstream := cfg[name]
	if str(b, "findHubUpstreamToken") != "" {
		upstream.Token = str(b, "findHubUpstreamToken")
		upstream.RemoteName = str(b, "findHubUpstreamName")
	}
	if upstream.RemoteName == "" {
		upstream.RemoteName = name
	}
	if !namePattern.MatchString(upstream.RemoteName) || upstream.Token == "" || len(upstream.Token) > 4096 {
		writeError(w, &ResponseError{409, "Configure a dedicated existing Find Hub instance and scoped upstream token"})
		return
	}
	if local == "" {
		key := make([]byte, 32)
		if _, e := rand.Read(key); e != nil {
			writeError(w, e)
			return
		}
		local = hex.EncodeToString(key)
	}
	if len(local) > 512 || local == upstream.Token {
		writeError(w, bad("Use a separate local API token"))
		return
	}
	if eq(digest(upstream.Token), s.tokenHash) {
		writeError(w, bad("Use a dedicated upstream instance token, never the global local key"))
		return
	}
	// Verify the configured token actually sees precisely this provider instance.
	q := url.Values{}
	resp, e := s.findHubRequest(r.Context(), upstream, "GET", "/instance/fetchInstances", q.Encode(), "", nil, false)
	if e != nil {
		writeError(w, e)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		writeError(w, &ResponseError{409, "Upstream instance/token not verified"})
		return
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	var list []Object
	if e != nil || len(data) > 2<<20 || json.Unmarshal(data, &list) != nil || len(list) != 1 || str(list[0], "name") != upstream.RemoteName || str(list[0], "integration") != findHubProvider {
		writeError(w, &ResponseError{409, "Expected one scoped Find Hub instance"})
		return
	}
	i := Instance{ID: uuid.NewString(), Name: name, Integration: findHubProvider, TokenHash: digest(local), Created: nowISO(), Status: "close"}
	if e = s.store.insertFindHub(i, local, upstream); e != nil {
		writeError(w, conflict("Instance name, token or upstream binding already exists"))
		return
	}
	state := str(list[0], "connectionStatus")
	if state != "open" && state != "close" && state != "connecting" {
		state = "close"
	}
	write(w, 201, Object{"instance": Object{"instanceName": i.Name, "instanceId": i.ID, "integration": findHubProvider, "status": state}, "hash": local, "provider": findHubProvider, "adapter": "external-findhub", "settings": Object{}})
}
func (s *Server) findHubState(ctx context.Context, i Instance) (string, error) {
	// A verified catalogue does not establish a live FCM/location connection.
	if _, _, native, e := s.nativeFindHubLookup(i); e != nil {
		return "unknown", e
	} else if native {
		return "close", nil
	}
	b, e := s.store.findHubBinding(i.ID)
	if e != nil {
		return "unknown", e
	}
	resp, e := s.findHubRequest(ctx, b, "GET", "/instance/connectionState/"+url.PathEscape(b.RemoteName), "", "", nil, false)
	if e != nil {
		return "unknown", e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "unknown", &ResponseError{503, "Find Hub state unavailable"}
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
	var v Object
	if e != nil || len(data) > 65536 || json.Unmarshal(data, &v) != nil {
		return "unknown", &ResponseError{502, "Invalid Find Hub state"}
	}
	state, _ := v["instance"].(Object)
	x := str(state, "state")
	if x != "open" && x != "close" && x != "connecting" {
		return "unknown", &ResponseError{502, "Invalid Find Hub state"}
	}
	return x, nil
}
func (s *Server) findHubLifecycle(w http.ResponseWriter, r *http.Request, i Instance, op string) {
	if op == "delete" {
		// Delete the local binding only; an external account may also be used by another deployment.
		if e := s.store.Delete(i.ID); e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, Object{"status": "SUCCESS", "error": false, "response": Object{"message": "Local Find Hub binding removed; external account retained"}})
		return
	}
	if op == "connectionState" || op == "connect" {
		state, e := s.findHubState(r.Context(), i)
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, Object{"instance": Object{"instanceName": i.Name, "state": state}})
		return
	}
	if _, _, native, e := s.nativeFindHubLookup(i); e != nil {
		writeError(w, e)
		return
	} else if native {
		writeError(w, &ResponseError{501, "Native catalogue does not provide a live Find Hub connection"})
		return
	}
	remote, e := s.store.findHubBinding(i.ID)
	if e != nil {
		writeError(w, e)
		return
	}
	path := "/findhub/disconnect/" + url.PathEscape(remote.RemoteName)
	if op == "restart" {
		path = "/instance/restart/" + url.PathEscape(remote.RemoteName)
	}
	s.forwardFindHub(w, r, remote, "POST", path, false)
}
func (s *Server) findHubRoute(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if i.Integration != findHubProvider {
		writeError(w, &ResponseError{409, "Find Hub channel required"})
		return
	}
	a, c, native, e := s.nativeFindHubLookup(i)
	if e != nil {
		writeError(w, e)
		return
	}
	if native {
		if s.nativeFindHubTrackingSettingsRoute(w, r, i) {
			return
		}
		if s.nativeFindHubAvatarRoute(w, r, i, a, c) {
			return
		}
		if s.nativeFindHubTraccarRoute(w, r, i, a, c) {
			return
		}
		s.nativeFindHubRoute(w, r, i, a, c)
		return
	}
	remote, e := s.store.findHubBinding(i.ID)
	if e != nil {
		writeError(w, e)
		return
	}
	// Build the upstream path from the registered inventory, not a caller-supplied URL.
	segments := strings.Split(strings.SplitN(r.Pattern, " ", 2)[1], "/")
	for index, v := range segments {
		if strings.HasPrefix(v, "{") && strings.HasSuffix(v, "}") {
			k := strings.Trim(v, "{}")
			p := r.PathValue(k)
			if k == "instanceName" {
				p = remote.RemoteName
			}
			if p == "" || len(p) > 512 || p == "." || p == ".." || strings.ContainsAny(p, "/\\\r\n") {
				writeError(w, bad("Invalid Find Hub path argument"))
				return
			}
			segments[index] = url.PathEscape(p)
		}
	}
	path := strings.Join(segments, "/")
	// Diagnostics that export encrypted wire material and credential imports are never anonymous; scoped token required.
	// The upstream remains the authority for Google consent, device ownership, and supported protocol actions.
	s.forwardFindHub(w, r, remote, r.Method, path, strings.HasSuffix(path, "/stream/"+url.PathEscape(remote.RemoteName)))
}
func (s *Server) forwardFindHub(w http.ResponseWriter, r *http.Request, b findHubBinding, method, path string, stream bool) {
	if len(r.URL.RawQuery) > 4096 {
		writeError(w, bad("Find Hub query too large"))
		return
	}
	body := io.Reader(nil)
	if method != "GET" && method != "DELETE" && r.Body != nil {
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
		if e != nil {
			writeError(w, &ResponseError{413, "Find Hub request exceeds limit"})
			return
		}
		body = bytes.NewReader(raw)
	}
	resp, e := s.findHubRequest(r.Context(), b, method, path, r.URL.RawQuery, r.Header.Get("Content-Type"), body, stream)
	if e != nil {
		writeError(w, e)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Upstream failure details can contain location or credentials; do not reflect them.
		code := resp.StatusCode
		if code < 400 || code > 599 {
			code = 502
		}
		writeError(w, &ResponseError{code, "Find Hub upstream rejected the operation"})
		return
	}
	ctype := resp.Header.Get("Content-Type")
	if ctype == "" {
		ctype = "application/json"
	}
	mediaType, _, err := mime.ParseMediaType(ctype)
	if err != nil {
		writeError(w, &ResponseError{502, "Unexpected Find Hub response type"})
		return
	}
	switch mediaType {
	case "application/json", "application/x-protobuf", "application/protobuf", "application/zip", "application/octet-stream", "image/png", "image/jpeg", "image/webp", "text/event-stream":
	default:
		writeError(w, &ResponseError{502, "Unexpected Find Hub response type"})
		return
	}
	w.Header().Set("Content-Type", ctype)
	if disposition := resp.Header.Get("Content-Disposition"); disposition != "" {
		w.Header().Set("Content-Disposition", disposition)
	}
	if stream {
		if !strings.HasPrefix(ctype, "text/event-stream") {
			writeError(w, &ResponseError{502, "Unexpected Find Hub stream format"})
			return
		}
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(resp.StatusCode)
		rc := http.NewResponseController(w)
		buf := make([]byte, 16<<10)
		for {
			n, e := resp.Body.Read(buf)
			if n > 0 {
				if _, x := w.Write(buf[:n]); x != nil {
					return
				}
				_ = rc.Flush()
			}
			if e != nil || r.Context().Err() != nil {
				return
			}
		}
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (32<<20)+1))
	if e != nil || len(raw) > 32<<20 {
		writeError(w, &ResponseError{502, "Find Hub response exceeds limit"})
		return
	}
	if r.Pattern == "GET /findhub/auth/status/{instanceName}" {
		// This adapter marker comes from the verified local binding, never an
		// upstream assertion. A legacy upstream can omit or mislabel its mode.
		var status Object
		if mediaType != "application/json" || len(raw) > 65536 || json.Unmarshal(raw, &status) != nil || status == nil {
			writeError(w, &ResponseError{502, "Invalid Find Hub authorization status"})
			return
		}
		status["adapter"] = "external-findhub"
		w.Header().Set("Cache-Control", "no-store")
		write(w, resp.StatusCode, status)
		return
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
}
