package connect

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type flowEndpointConfig struct {
	Enabled               bool   `json:"enabled"`
	RequireTokenSignature bool   `json:"requireTokenSignature"`
	CallbackURL           string `json:"callbackURL"`
	CallbackSecret        string `json:"callbackSecret"`
	PrivateKey            []byte `json:"privateKey"`
}

func (s *Store) loadFlowEndpoint(id string) (flowEndpointConfig, error) {
	var cfg flowEndpointConfig
	var encrypted string
	e := s.db.QueryRow("SELECT cipher FROM meta_flow_endpoints WHERE instance_id=?", id).Scan(&encrypted)
	if e != nil {
		return cfg, e
	}
	raw, e := s.openValue("flow:endpoint:"+id, encrypted)
	if e != nil {
		return cfg, e
	}
	e = json.Unmarshal([]byte(raw), &cfg)
	return cfg, e
}
func (s *Store) saveFlowEndpoint(id string, cfg flowEndpointConfig) error {
	raw, e := json.Marshal(cfg)
	if e != nil {
		return e
	}
	defer clear(raw)
	encrypted, e := s.seal("flow:endpoint:"+id, string(raw))
	if e != nil {
		return e
	}
	_, e = s.db.Exec("INSERT INTO meta_flow_endpoints(instance_id,cipher) VALUES(?,?) ON CONFLICT(instance_id) DO UPDATE SET cipher=excluded.cipher", id, encrypted)
	return e
}
func publicFlowKey(cfg flowEndpointConfig) (string, error) {
	key, e := parseFlowRSA(cfg.PrivateKey)
	if e != nil {
		return "", e
	}
	raw, e := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if e != nil {
		return "", e
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: raw})), nil
}
func (s *Server) flowEndpointSettings(w http.ResponseWriter, r *http.Request) {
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
	// Only the global administrator can repoint ERP callbacks or register
	// the phone encryption key. Instance users can inspect non-secret state.
	if r.Method != "GET" && !s.admin(r) {
		writeError(w, unauthorized())
		return
	}
	if r.Method != "GET" {
		s.flowCfgMu.Lock()
		defer s.flowCfgMu.Unlock()
	}
	cfg, e := s.store.loadFlowEndpoint(i.ID)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		writeError(w, e)
		return
	}
	if r.Method == "POST" {
		if len(cfg.PrivateKey) == 0 {
			writeError(w, conflict("Configure Flow endpoint first"))
			return
		}
		var v Object
		if e = decode(w, r, &v); e != nil {
			writeError(w, e)
			return
		}
		if !boolv(v, "confirm") {
			writeError(w, bad("Explicit public key registration confirmation required"))
			return
		}
		pub, e := publicFlowKey(cfg)
		if e != nil {
			writeError(w, e)
			return
		}
		// No private key ever sent to Meta; provider token stays server-side.
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		result, e := s.metaJSON(ctx, "POST", "/"+b.PhoneID+"/whatsapp_business_encryption", b.Token, Object{"business_public_key": pub})
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, result)
		return
	}
	if r.Method == "PUT" {
		var in struct {
			Enabled               *bool   `json:"enabled"`
			RequireTokenSignature *bool   `json:"requireTokenSignature"`
			CallbackURL           *string `json:"callbackURL"`
			CallbackSecret        *string `json:"callbackSecret"`
		}
		if e = decode(w, r, &in); e != nil {
			writeError(w, e)
			return
		}
		if in.Enabled != nil {
			cfg.Enabled = *in.Enabled
		}
		if in.RequireTokenSignature != nil {
			cfg.RequireTokenSignature = *in.RequireTokenSignature
		}
		if in.CallbackURL != nil {
			raw := strings.TrimSpace(*in.CallbackURL)
			if raw != "" {
				u, e := url.Parse(raw)
				if e != nil || validURL(raw) != nil || u.Scheme != "https" || u.Fragment != "" {
					writeError(w, bad("Flow callback must be a credential-free HTTPS URL"))
					return
				}
			}
			cfg.CallbackURL = raw
		}
		if in.CallbackSecret != nil {
			cfg.CallbackSecret = *in.CallbackSecret
		}
		if cfg.CallbackURL != "" && len(cfg.CallbackSecret) < 32 {
			writeError(w, bad("Flow callback requires a signing secret of at least 32 characters"))
			return
		}
		if len(cfg.PrivateKey) == 0 {
			// Generate once. No automatic rotation destroys keys in use.
			key, e := rsa.GenerateKey(rand.Reader, 2048)
			if e != nil {
				writeError(w, e)
				return
			}
			cfg.PrivateKey, e = x509.MarshalPKCS8PrivateKey(key)
			if e != nil {
				writeError(w, e)
				return
			}
		}
		if e = s.store.saveFlowEndpoint(i.ID, cfg); e != nil {
			writeError(w, e)
			return
		}
	}
	pub := ""
	if len(cfg.PrivateKey) > 0 {
		pub, e = publicFlowKey(cfg)
		if e != nil {
			writeError(w, e)
			return
		}
	}
	out := Object{"enabled": cfg.Enabled, "configured": len(cfg.PrivateKey) > 0, "publicKey": pub, "callbackConfigured": cfg.CallbackURL != "", "requireTokenSignature": cfg.RequireTokenSignature,
		"endpointURL": strings.TrimRight(s.serverURL, "/") + "/webhook/meta/flows/" + url.PathEscape(i.Name)}
	if s.admin(r) {
		out["callbackURL"] = cfg.CallbackURL
	}
	write(w, 200, out)
}

type flowSession struct {
	Recipient    string `json:"recipient"`
	FlowID       string `json:"flowId,omitempty"`
	CallbackHash string `json:"callbackHash"`
}

func (s *Store) createFlowSession(id string, session flowSession, expires int64) (string, error) {
	raw, e := json.Marshal(session)
	if e != nil {
		return "", e
	}
	var rnd [32]byte
	if _, e = rand.Read(rnd[:]); e != nil {
		return "", e
	}
	token := base64.RawURLEncoding.EncodeToString(rnd[:])
	hash := digest(token)
	enc, e := s.seal("flow:session:"+id+":"+hash, string(raw))
	if e != nil {
		return "", e
	}
	// Expire stale tokens; cap outstanding active authorization sessions per scope.
	tx, e := s.db.Begin()
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM meta_flow_sessions WHERE expires<=?", time.Now().Unix()); e != nil {
		return "", e
	}
	var n int
	if e = tx.QueryRow("SELECT count(*) FROM meta_flow_sessions WHERE instance_id=?", id).Scan(&n); e != nil {
		return "", e
	}
	if n >= 10000 {
		return "", conflict("Flow session capacity reached")
	}
	if _, e = tx.Exec("INSERT INTO meta_flow_sessions(instance_id,token_hash,cipher,expires) VALUES(?,?,?,?)", id, hash, enc, expires); e != nil {
		return "", e
	}
	return token, tx.Commit()
}
func (s *Store) verifyFlowSession(id, token string) (flowSession, int64, error) {
	var session flowSession
	if len(token) < 32 || len(token) > 256 {
		return session, 0, errors.New("Flow token invalid")
	}
	hash := digest(token)
	var cipher string
	var expiry int64
	e := s.db.QueryRow("SELECT cipher,expires FROM meta_flow_sessions WHERE instance_id=? AND token_hash=? AND expires>?", id, hash, time.Now().Unix()).Scan(&cipher, &expiry)
	if e != nil {
		return session, 0, e
	}
	raw, e := s.openValue("flow:session:"+id+":"+hash, cipher)
	if e != nil {
		return session, 0, e
	}
	e = json.Unmarshal([]byte(raw), &session)
	return session, expiry, e
}
func (s *Server) flowCreateSession(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if i.Integration != metaProvider {
		writeError(w, ErrUnsupported)
		return
	}
	cfg, e := s.store.loadFlowEndpoint(i.ID)
	if e != nil || !cfg.Enabled {
		writeError(w, conflict("Flow data endpoint disabled"))
		return
	}
	var in Object
	if e = decode(w, r, &in); e != nil {
		writeError(w, e)
		return
	}
	recipient := digitsPhone(str(in, "number"))
	if !phonePattern.MatchString(recipient) {
		writeError(w, bad("Individual international number required"))
		return
	}
	flowID := str(in, "flowId")
	if flowID != "" {
		b, e := s.store.metaGet(i.ID)
		if e != nil || !b.Active {
			writeError(w, ErrDisconnected)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		if e = s.ownsFlow(ctx, b, flowID); e != nil {
			writeError(w, e)
			return
		}
	}
	ttl := intv(in, "ttlSeconds")
	if ttl == 0 {
		ttl = 3600
	}
	if ttl < 60 || ttl > 86400 {
		writeError(w, bad("Flow session TTL must be 60–86400 seconds"))
		return
	}
	exp := time.Now().Unix() + int64(ttl)
	token, e := s.store.createFlowSession(i.ID, flowSession{Recipient: recipient, FlowID: flowID, CallbackHash: digest(cfg.CallbackURL)}, exp)
	if e != nil {
		writeError(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	write(w, 201, Object{"flow_token": token, "expires_at": exp})
}

// Durable claim/outcome. If ERP call result is uncertain, a retry never
// repeats the potentially mutating request automatically. Successful retries
// use the original cached response, encrypted for the current request's IV.
func (s *Store) flowClaim(id, hash string, expiry int64) (string, Object, error) {
	tx, e := s.db.Begin()
	if e != nil {
		return "", nil, e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM meta_flow_requests WHERE expires<=?", time.Now().Unix()); e != nil {
		return "", nil, e
	}
	var state, cipher string
	e = tx.QueryRow("SELECT state,response FROM meta_flow_requests WHERE instance_id=? AND request_hash=?", id, hash).Scan(&state, &cipher)
	if errors.Is(e, sql.ErrNoRows) {
		var n int
		if e = tx.QueryRow("SELECT count(*) FROM meta_flow_requests WHERE instance_id=?", id).Scan(&n); e != nil {
			return "", nil, e
		}
		if n >= 20000 {
			return "", nil, conflict("Flow exchange capacity reached")
		}
		if _, e = tx.Exec("INSERT INTO meta_flow_requests(instance_id,request_hash,state,expires) VALUES(?,?,'processing',?)", id, hash, expiry); e != nil {
			return "", nil, e
		}
		return "new", nil, tx.Commit()
	}
	if e != nil {
		return "", nil, e
	}
	var out Object
	if state == "complete" {
		p, e := s.openValue("flow:response:"+id+":"+hash, cipher)
		if e != nil {
			return "", nil, e
		}
		if e = json.Unmarshal([]byte(p), &out); e != nil {
			return "", nil, e
		}
	}
	return state, out, tx.Commit()
}
func (s *Store) flowFinish(id, hash, state string, out Object) error {
	cipher := ""
	if state == "complete" {
		raw, e := json.Marshal(out)
		if e != nil {
			return e
		}
		cipher, e = s.seal("flow:response:"+id+":"+hash, string(raw))
		if e != nil {
			return e
		}
	}
	_, e := s.db.Exec("UPDATE meta_flow_requests SET state=?,response=? WHERE instance_id=? AND request_hash=? AND state='processing'", state, cipher, id, hash)
	return e
}
func validateFlowReply(out Object, token string) bool {
	screen := str(out, "screen")
	data, ok := out["data"].(map[string]any)
	if !ok || screen == "" || len(screen) > 128 {
		return false
	}
	if screen == "SUCCESS" {
		params := asObject(asObject(data["extension_message_response"])["params"])
		return hmac.Equal([]byte(str(params, "flow_token")), []byte(token))
	}
	return true
}
func (s *Server) relayFlowData(ctx context.Context, cfg flowEndpointConfig, i Instance, session flowSession, input Object, hash string) (Object, error) {
	if cfg.CallbackURL == "" || len(cfg.CallbackSecret) < 32 {
		return nil, ErrUnsupported
	}
	forward := Object{"instanceName": i.Name, "flowId": session.FlowID, "recipient": session.Recipient, "version": input["version"], "action": input["action"], "screen": input["screen"], "data": input["data"], "flow_token": input["flow_token"]}
	raw, e := json.Marshal(forward)
	if e != nil || len(raw) > maxFlowBody {
		return nil, errFlowInvalid
	}
	req, e := http.NewRequestWithContext(ctx, "POST", cfg.CallbackURL, bytes.NewReader(raw))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Connect-Signature-256", flowRequestSignature(raw, cfg.CallbackSecret))
	req.Header.Set("Idempotency-Key", hash)
	client := *s.network.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("Flow callback redirect blocked") }
	client.Timeout = 10 * time.Second
	resp, e := client.Do(req)
	if e != nil {
		return nil, errors.New("Flow callback unavailable")
	}
	defer resp.Body.Close()
	raw, e = io.ReadAll(io.LimitReader(resp.Body, maxFlowBody+1))
	if e != nil || len(raw) > maxFlowBody || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.New("Flow callback response unavailable")
	}
	out, e := decodeFlowJSON(raw)
	if e != nil || !validateFlowReply(out, str(input, "flow_token")) {
		return nil, errors.New("Invalid Flow callback response")
	}
	return out, nil
}
func flowEncryptedReply(w http.ResponseWriter, c flowCrypt, status int, out Object) {
	resp, e := c.sealResponse(out)
	if e != nil {
		w.WriteHeader(500)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, resp)
}
func (s *Server) flowDataEndpoint(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(os.Getenv("META_BUSINESS_ENABLED"), "true") {
		w.WriteHeader(404)
		return
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFlowBody))
	if e != nil {
		w.WriteHeader(400)
		return
	}
	secret := os.Getenv("META_WEBHOOK_APP_SECRET")
	if secret == "" || !hmac.Equal([]byte(flowRequestSignature(raw, secret)), []byte(r.Header.Get("X-Hub-Signature-256"))) {
		w.WriteHeader(432)
		return
	}
	i, e := s.store.Get(r.PathValue("instanceName"))
	if e != nil || i.Integration != metaProvider {
		w.WriteHeader(404)
		return
	}
	b, e := s.store.metaGet(i.ID)
	if e != nil || !b.Active {
		w.WriteHeader(404)
		return
	}
	cfg, e := s.store.loadFlowEndpoint(i.ID)
	if e != nil || !cfg.Enabled {
		w.WriteHeader(404)
		return
	}
	key, e := parseFlowRSA(cfg.PrivateKey)
	if e != nil {
		w.WriteHeader(500)
		return
	}
	v, crypt, e := openFlowEnvelope(raw, key)
	if errors.Is(e, errFlowDecryptKey) {
		w.WriteHeader(421)
		return
	}
	if e != nil {
		w.WriteHeader(400)
		return
	}
	action := str(v, "action")
	if action == "ping" {
		flowEncryptedReply(w, crypt, 200, Object{"data": Object{"status": "active"}})
		return
	}
	token := str(v, "flow_token")
	if sig := str(v, "flow_token_signature"); cfg.RequireTokenSignature || sig != "" {
		if !validFlowJWT(sig, token, secret, time.Now()) {
			flowEncryptedReply(w, crypt, 427, Object{"error_msg": "Sessão indisponível"})
			return
		}
	}
	session, expiry, e := s.store.verifyFlowSession(i.ID, token)
	if e != nil || session.CallbackHash != digest(cfg.CallbackURL) {
		flowEncryptedReply(w, crypt, 427, Object{"error_msg": "Sessão indisponível"})
		return
	}
	if str(v, "version") == "" {
		w.WriteHeader(400)
		return
	}
	if data := asObject(v["data"]); data["error"] != nil {
		flowEncryptedReply(w, crypt, 200, Object{"data": Object{"acknowledged": true}})
		return
	}
	if action != "INIT" && action != "BACK" && action != "data_exchange" {
		w.WriteHeader(400)
		return
	}
	if cfg.CallbackURL == "" {
		w.WriteHeader(503)
		return
	}
	// Canonical logical request digest, excluding optional refreshed JWT.
	// An identical retry reuses one outcome without calling the ERP again.
	canonical := Object{"flow_token": token, "version": v["version"], "action": action, "screen": v["screen"], "data": v["data"]}
	p, e := json.Marshal(canonical)
	if e != nil {
		w.WriteHeader(400)
		return
	}
	sum := sha256.Sum256(p)
	hash := hex.EncodeToString(sum[:])
	state, out, e := s.store.flowClaim(i.ID, hash, expiry)
	if e != nil {
		w.WriteHeader(503)
		return
	}
	if state == "complete" {
		flowEncryptedReply(w, crypt, 200, out)
		return
	}
	if state != "new" {
		w.WriteHeader(503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out, e = s.relayFlowData(ctx, cfg, i, session, v, hash)
	if e != nil {
		_ = s.store.flowFinish(i.ID, hash, "uncertain", nil)
		w.WriteHeader(503)
		return
	}
	if e = s.store.flowFinish(i.ID, hash, "complete", out); e != nil {
		w.WriteHeader(503)
		return
	}
	flowEncryptedReply(w, crypt, 200, out)
}

// When the built-in data endpoint is enabled, Flow tokens are scoped to the
// intended recipient before the provider receives the outgoing message. External
// integrations retain their previous behavior unless this endpoint is enabled.
func (s *Server) verifyOutgoingFlow(i Instance, recipient, token, flowID string, required bool) error {
	cfg, e := s.store.loadFlowEndpoint(i.ID)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	if !cfg.Enabled {
		return nil
	}
	if token == "" {
		if required {
			return bad("Create a Flow session before sending a data-exchange Flow")
		}
		return nil
	}
	session, _, e := s.store.verifyFlowSession(i.ID, token)
	if e != nil || session.Recipient != recipient || session.CallbackHash != digest(cfg.CallbackURL) || (flowID != "" && session.FlowID != "" && flowID != session.FlowID) {
		return bad("Flow session is unavailable for this recipient or Flow")
	}
	return nil
}
func (s *Server) verifyInteractiveFlow(i Instance, recipient string, interactive Object) error {
	p := asObject(asObject(interactive["action"])["parameters"])
	return s.verifyOutgoingFlow(i, recipient, str(p, "flow_token"), str(p, "flow_id"), strings.EqualFold(str(p, "flow_action"), "data_exchange"))
}
func (s *Server) verifyTemplateFlow(i Instance, recipient string, template Object) error {
	var walk func(any, int) error
	count := 0
	walk = func(value any, depth int) error {
		if depth > 8 {
			return bad("Template component nesting too deep")
		}
		for _, item := range objectArray(value) {
			count++
			if count > 512 {
				return bad("Too many template components")
			}
			c := asObject(item)
			if strings.EqualFold(str(c, "type"), "carousel") {
				for _, card := range objectArray(c["cards"]) {
					if err := walk(asObject(card)["components"], depth+1); err != nil {
						return err
					}
				}
			}
			if !strings.EqualFold(str(c, "type"), "button") || !strings.EqualFold(str(c, "sub_type"), "flow") {
				continue
			}
			for _, parameter := range objectArray(c["parameters"]) {
				p := asObject(parameter)
				if !strings.EqualFold(str(p, "type"), "action") {
					continue
				}
				a := asObject(p["action"])
				if err := s.verifyOutgoingFlow(i, recipient, str(a, "flow_token"), "", false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(template["components"], 0)
}
