package connect

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Traccar is an optional external REST integration, not a Google location
// provider. Native catalogue mode cannot acquire or forward positions.
const nativeTraccarKind = "findhub-native-traccar"
const nativeTraccarRecord = "configuration"

type nativeTraccarConfig struct {
	Mode        string                          `json:"mode"`
	URL         string                          `json:"url,omitempty"`
	ReceiverURL string                          `json:"receiverUrl,omitempty"`
	Token       string                          `json:"token,omitempty"`
	TimeoutMS   int                             `json:"timeoutMs"`
	VerifiedAt  string                          `json:"verifiedAt,omitempty"`
	Bindings    map[string]nativeTraccarBinding `json:"bindings"`
}
type nativeTraccarBinding struct {
	DeviceID  string `json:"deviceId"`
	UniqueID  string `json:"traccarDeviceId"`
	NumericID int64  `json:"traccarNumericId"`
	Enabled   bool   `json:"enabled"`
}
type nativeTraccarConfigInput struct {
	Mode        string `json:"mode"`
	URL         string `json:"url"`
	ReceiverURL string `json:"receiverUrl"`
	Token       string `json:"token"`
	TimeoutMS   int    `json:"timeoutMs"`
}
type nativeTraccarRemote struct {
	ID         int64          `json:"id"`
	UniqueID   string         `json:"uniqueId"`
	Attributes map[string]any `json:"attributes"`
}

func nativeTraccarEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("TRACCAR_ENABLED")), "true")
}

func nativeTraccarOrigin(raw string) (string, error) {
	if len(raw) == 0 || len(raw) > 1024 || strings.ContainsAny(raw, "?#\\\r\n\t ") {
		return "", bad("Traccar requires an HTTPS origin without path, query or credentials")
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.RawFragment != "" {
		return "", bad("Traccar requires an HTTPS origin without path, query or credentials")
	}
	if strings.ContainsAny(u.Host, "%,") || strings.HasSuffix(u.Hostname(), ".") {
		return "", bad("Invalid Traccar origin")
	}
	return "https://" + strings.ToLower(u.Host), nil
}
func nativeTraccarAllowed(raw string) (string, error) {
	origin, e := nativeTraccarOrigin(raw)
	if e != nil {
		return "", e
	}
	for _, item := range strings.Split(os.Getenv("TRACCAR_ALLOWED_ORIGINS"), ",") {
		v, err := nativeTraccarOrigin(strings.TrimSpace(item))
		if err == nil && v == origin {
			return origin, nil
		}
	}
	return "", &ResponseError{403, "Traccar HTTPS origin is not authorized by installation"}
}
func nativeTraccarTokenValid(v string) bool {
	return len(v) > 0 && len(v) <= 8192 && strings.IndexFunc(v, func(r rune) bool { return r <= 32 || r >= 127 }) < 0
}
func nativeTraccarUnique(instance, device string) string {
	return "connect-" + digest(instance + ":" + device)[:40]
}
func nativeTraccarDefault() nativeTraccarConfig {
	return nativeTraccarConfig{Mode: "disabled", TimeoutMS: 10000, Bindings: map[string]nativeTraccarBinding{}}
}

func (s *Store) nativeTraccarRead(instance string) (nativeTraccarConfig, string, error) {
	c := nativeTraccarDefault()
	var cipher string
	e := s.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?", instance, nativeTraccarKind, nativeTraccarRecord).Scan(&cipher)
	if errors.Is(e, sql.ErrNoRows) {
		return c, "", nil
	}
	if e != nil {
		return c, "", e
	}
	raw, e := s.openValue(integrationRecordAAD(instance, nativeTraccarKind, nativeTraccarRecord), cipher)
	if e != nil || json.Unmarshal([]byte(raw), &c) != nil || (c.Mode != "disabled" && c.Mode != "external") || c.Bindings == nil || len(c.Bindings) > 10000 {
		return nativeTraccarDefault(), "", &ResponseError{503, "Traccar record unavailable"}
	}
	return c, cipher, nil
}
func (s *Store) nativeTraccarCAS(instance, old, accountCipher string, c nativeTraccarConfig) error {
	raw, e := json.Marshal(c)
	if e != nil || len(raw) > 4<<20 {
		return bad("Traccar configuration exceeds limit")
	}
	defer clear(raw)
	next, e := s.seal(integrationRecordAAD(instance, nativeTraccarKind, nativeTraccarRecord), string(raw))
	if e != nil {
		return e
	}
	const accountCheck = " EXISTS (SELECT 1 FROM integration_records WHERE instance_id=? AND record_kind=? AND id=? AND cipher=?)"
	var res sql.Result
	if old == "" {
		res, e = s.db.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) SELECT ?,?,?,?,?,?,?,? WHERE"+accountCheck+" AND NOT EXISTS (SELECT 1 FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?)", instance, nativeTraccarKind, nativeTraccarRecord, "", "", next, nowISO(), nowISO(), instance, nativeFindHubKind, nativeFindHubRecordID, accountCipher, instance, nativeTraccarKind, nativeTraccarRecord)
	} else if s.db.mysql {
		// MySQL 8.4 refuses an UPDATE whose subquery directly reads
		// the target table (ER_UPDATE_TABLE_USED / 1093). Join the exact
		// account row instead: the old configuration and authorized
		// account ciphertext are still compared in one atomic statement.
		res, e = s.db.Exec("UPDATE integration_records AS cfg INNER JOIN integration_records AS acct ON acct.instance_id=cfg.instance_id AND acct.record_kind=? AND acct.id=? AND acct.cipher=? SET cfg.cipher=?,cfg.updated=? WHERE cfg.instance_id=? AND cfg.record_kind=? AND cfg.id=? AND cfg.cipher=?", nativeFindHubKind, nativeFindHubRecordID, accountCipher, next, nowISO(), instance, nativeTraccarKind, nativeTraccarRecord, old)
	} else {
		res, e = s.db.Exec("UPDATE integration_records SET cipher=?,updated=? WHERE instance_id=? AND record_kind=? AND id=? AND cipher=? AND"+accountCheck, next, nowISO(), instance, nativeTraccarKind, nativeTraccarRecord, old, instance, nativeFindHubKind, nativeFindHubRecordID, accountCipher)
	}
	if e != nil {
		return conflict("Traccar or account configuration changed")
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return conflict("Traccar or account configuration changed")
	}
	return nil
}
func nativeTraccarPublic(c nativeTraccarConfig) Object {
	state := "disabled"
	if c.Mode == "external" {
		state = "configured"
		if !nativeTraccarEnabled() {
			state = "disabled"
		} else if nativeTraccarActive(c) != nil {
			state = "blocked"
		}
	}
	return Object{"mode": c.Mode, "url": c.URL, "receiverUrl": c.ReceiverURL, "hasToken": nativeTraccarTokenValid(c.Token), "timeoutMs": c.TimeoutMS, "state": state, "available": nativeTraccarEnabled(), "internalAvailable": false, "restVerifiedAt": c.VerifiedAt, "positionForwardingAvailable": false, "remoteDeleteAvailable": false, "provisionRequiresVerifiedOwner": true}
}
func nativeTraccarBindingPublic(i Instance, b nativeTraccarBinding, c nativeTraccarConfig, a nativeFindHubAccount) Object {
	_, owned := nativeTraccarOwnedDevice(a, b.DeviceID)
	return Object{"instanceId": i.ID, "deviceId": b.DeviceID, "enabled": b.Enabled && nativeTraccarActive(c) == nil && owned == nil, "url": c.ReceiverURL, "traccarDeviceId": b.UniqueID, "traccarNumericId": b.NumericID, "positionForwardingAvailable": false, "remoteDeleteAvailable": false}
}
func nativeTraccarOwnedDevice(a nativeFindHubAccount, id string) (nativeFindHubDevice, error) {
	if a.AccountToken == "" || a.State != "CATALOGUE_READY" || a.Partial {
		return nativeFindHubDevice{}, conflict("Complete verified Find Hub catalogue required")
	}
	at, e := time.Parse(time.RFC3339Nano, a.VerifiedAt)
	if e != nil || time.Since(at) > 10*time.Minute || time.Until(at) > time.Minute {
		return nativeFindHubDevice{}, conflict("Refresh the verified Find Hub catalogue before provisioning")
	}
	for _, d := range a.Catalogue {
		if d.ID == id {
			if !d.OwnerVerified {
				return nativeFindHubDevice{}, &ResponseError{403, "The provider has not verified this account as device owner"}
			}
			return d, nil
		}
	}
	return nativeFindHubDevice{}, &ResponseError{404, "Find Hub device not found"}
}
func nativeTraccarDecode(w http.ResponseWriter, r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return bad("Invalid Traccar JSON request")
	}
	return nil
}
func (s *Server) nativeTraccarDedicated(i Instance, a nativeFindHubAccount, token string) bool {
	return nativeTraccarTokenValid(token) && !eq(digest(token), s.tokenHash) && !eq(digest(token), i.TokenHash) && token != a.AccountToken
}

func nativeTraccarActive(c nativeTraccarConfig) error {
	if !nativeTraccarEnabled() || c.Mode != "external" {
		return conflict("Configure optional external Traccar first")
	}
	if _, e := nativeTraccarAllowed(c.URL); e != nil {
		return e
	}
	if _, e := nativeTraccarAllowed(c.ReceiverURL); e != nil {
		return e
	}
	if !nativeTraccarTokenValid(c.Token) || c.TimeoutMS < 1000 || c.TimeoutMS > 60000 {
		return conflict("Traccar credentials or timeout unavailable")
	}
	return nil
}

// Only two fixed REST operations; credentials are never sent in query strings,
// to the OsmAnd receiver, redirects, browser cookies or error text.
func (s *Server) nativeTraccarREST(ctx context.Context, c nativeTraccarConfig, method, unique string, body []byte, v any) error {
	if e := nativeTraccarActive(c); e != nil {
		return e
	}
	if method != "GET" && method != "POST" {
		return bad("Unsupported Traccar operation")
	}
	if method == "GET" && (!strings.HasPrefix(unique, "connect-") || len(unique) != 48) {
		return bad("Invalid Traccar binding identifier")
	}
	endpoint := c.URL + "/api/devices"
	if method == "GET" {
		endpoint += "?" + url.Values{"uniqueId": {unique}}.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutMS)*time.Millisecond)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if e != nil {
		return &ResponseError{502, "Traccar request unavailable"}
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	client := *s.network.Client
	client.Jar = nil
	client.Timeout = time.Duration(c.TimeoutMS) * time.Millisecond
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("Traccar redirect blocked") }
	resp, e := client.Do(req)
	if e != nil {
		return &ResponseError{502, "Traccar REST request failed"}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &ResponseError{502, "Traccar REST rejected the operation"}
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if e != nil || len(raw) > 4<<20 || json.Unmarshal(raw, v) != nil {
		return &ResponseError{502, "Invalid Traccar REST response"}
	}
	return nil
}
func nativeTraccarRemoteMatches(remote nativeTraccarRemote, i Instance, device string) bool {
	return remote.ID > 0 && remote.ID <= 9007199254740991 && remote.UniqueID == nativeTraccarUnique(i.ID, device) && remote.Attributes["connectInstanceId"] == i.ID && remote.Attributes["connectDeviceId"] == device
}
func (s *Server) nativeTraccarLookup(ctx context.Context, c nativeTraccarConfig, i Instance, device string) (nativeTraccarRemote, bool, error) {
	var rows []nativeTraccarRemote
	unique := nativeTraccarUnique(i.ID, device)
	if e := s.nativeTraccarREST(ctx, c, "GET", unique, nil, &rows); e != nil {
		return nativeTraccarRemote{}, false, e
	}
	if rows == nil || len(rows) > 1 {
		return nativeTraccarRemote{}, false, conflict("Traccar device ownership unavailable")
	}
	if len(rows) == 0 {
		return nativeTraccarRemote{}, false, nil
	}
	if !nativeTraccarRemoteMatches(rows[0], i, device) {
		return nativeTraccarRemote{}, false, conflict("Traccar device belongs to a different binding")
	}
	return rows[0], true, nil
}
func (s *Server) nativeTraccarProvision(ctx context.Context, c nativeTraccarConfig, i Instance, device string) (nativeTraccarRemote, error) {
	remote, found, e := s.nativeTraccarLookup(ctx, c, i, device)
	if e != nil {
		return remote, e
	}
	if found {
		return remote, nil
	}
	unique := nativeTraccarUnique(i.ID, device)
	// Opaque mapping identifiers only; no Google IDs, real device name,
	// email, IMEI, credentials, battery information or location.
	body, _ := json.Marshal(Object{"name": "Connect|API " + unique[len(unique)-8:], "uniqueId": unique, "attributes": Object{"connectInstanceId": i.ID, "connectDeviceId": device}})
	e = s.nativeTraccarREST(ctx, c, "POST", "", body, &remote)
	if e != nil {
		// Resolve uncertainty without retrying the create or deleting anything.
		res, found, re := s.nativeTraccarLookup(ctx, c, i, device)
		if re == nil && found {
			return res, nil
		}
		return nativeTraccarRemote{}, e
	}
	if !nativeTraccarRemoteMatches(remote, i, device) {
		return nativeTraccarRemote{}, conflict("Traccar did not prove the provisioned binding")
	}
	// Re-read under the scoped credential to prove actual persisted mapping.
	res, found, e := s.nativeTraccarLookup(ctx, c, i, device)
	if e != nil {
		return res, e
	}
	if !found || res.ID != remote.ID {
		return nativeTraccarRemote{}, conflict("Traccar did not confirm the provisioned device")
	}
	return res, nil
}

func (s *Server) nativeFindHubTraccarRoute(w http.ResponseWriter, r *http.Request, i Instance, a nativeFindHubAccount, accountCipher string) bool {
	_, route, ok := strings.Cut(r.Pattern, " ")
	if !ok || !strings.HasPrefix(route, "/findhub/traccar/") {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	c, old, e := s.store.nativeTraccarRead(i.ID)
	if e != nil {
		writeError(w, e)
		return true
	}
	mutation := r.Method != "GET"
	if mutation && (!s.admin(r) || !secureNativeFindHubRequest(r)) {
		writeError(w, &ResponseError{403, "Traccar changes require administrator and TLS or direct loopback"})
		return true
	}
	device := r.PathValue("deviceId")
	switch r.Pattern {
	case "GET /findhub/traccar/configuration/{instanceName}":
		write(w, 200, nativeTraccarPublic(c))
	case "PUT /findhub/traccar/configuration/{instanceName}":
		var input nativeTraccarConfigInput
		if e = nativeTraccarDecode(w, r, &input); e != nil {
			writeError(w, e)
			break
		}
		next := nativeTraccarDefault()
		next.TimeoutMS = input.TimeoutMS
		if next.TimeoutMS == 0 {
			next.TimeoutMS = 10000
		}
		if next.TimeoutMS < 1000 || next.TimeoutMS > 60000 {
			writeError(w, bad("Traccar timeout must be 1000 to 60000 ms"))
			break
		}
		if input.Mode == "disabled" {
			if input.URL != "" || input.ReceiverURL != "" || input.Token != "" {
				writeError(w, bad("Disabled Traccar must not include credentials"))
				break
			}
			// Retain no token or active bindings. Remote records are untouched.
		} else if input.Mode == "external" {
			if !nativeTraccarEnabled() {
				writeError(w, conflict("Optional Traccar is disabled by installation"))
				break
			}
			next.Mode = "external"
			if input.URL == "" {
				input.URL = os.Getenv("TRACCAR_URL")
			}
			if input.ReceiverURL == "" {
				input.ReceiverURL = os.Getenv("TRACCAR_RECEIVER_URL")
			}
			next.URL, e = nativeTraccarAllowed(input.URL)
			if e != nil {
				writeError(w, e)
				break
			}
			next.ReceiverURL, e = nativeTraccarAllowed(input.ReceiverURL)
			if e != nil {
				writeError(w, e)
				break
			}
			next.Token = input.Token
			if next.Token == "" && c.Mode == "external" && c.URL == next.URL {
				next.Token = c.Token
			}
			if next.Token == "" {
				if u, x := nativeTraccarOrigin(os.Getenv("TRACCAR_URL")); x == nil && u == next.URL {
					next.Token = os.Getenv("TRACCAR_TOKEN")
				}
			}
			if !s.nativeTraccarDedicated(i, a, next.Token) {
				writeError(w, bad("Use a dedicated Traccar account token"))
				break
			}
			// Harmless authenticated existence probe for a fresh synthetic ID.
			var probe []nativeTraccarRemote
			e = s.nativeTraccarREST(r.Context(), next, "GET", "connect-"+digest(uuid.NewString())[:40], nil, &probe)
			if e != nil {
				writeError(w, e)
				break
			}
			if probe == nil || len(probe) != 0 {
				writeError(w, conflict("Traccar did not honor the scoped REST lookup"))
				break
			}
			next.VerifiedAt = nowISO()
			if c.Mode == next.Mode && c.URL == next.URL && c.ReceiverURL == next.ReceiverURL && eq(digest(c.Token), digest(next.Token)) {
				next.Bindings = c.Bindings
			}
		} else {
			writeError(w, bad("Traccar supports disabled or external only"))
			break
		}
		if e = s.store.nativeTraccarCAS(i.ID, old, accountCipher, next); e != nil {
			writeError(w, e)
			break
		}
		write(w, 200, nativeTraccarPublic(next))
	case "GET /findhub/traccar/{deviceId}/{instanceName}":
		if a.AccountToken == "" {
			writeError(w, conflict("Find Hub account is not authorized"))
			break
		}
		found := false
		for _, d := range a.Catalogue {
			if d.ID == device {
				found = true
				break
			}
		}
		if !found {
			writeError(w, &ResponseError{404, "Find Hub device not found"})
			break
		}
		b, ok := c.Bindings[device]
		if !ok {
			write(w, 200, nil)
			break
		}
		write(w, 200, nativeTraccarBindingPublic(i, b, c, a))
	case "POST /findhub/traccar/provision/{deviceId}/{instanceName}":
		if e = nativeTraccarActive(c); e != nil {
			writeError(w, e)
			break
		}
		if _, e = nativeTraccarOwnedDevice(a, device); e != nil {
			writeError(w, e)
			break
		}
		if len(c.Bindings) >= 10000 {
			if _, ok := c.Bindings[device]; !ok {
				writeError(w, conflict("Traccar binding limit reached"))
				break
			}
		}
		if !s.nativeTraccarDedicated(i, a, c.Token) {
			writeError(w, bad("Use a dedicated Traccar account token"))
			break
		}
		var remote nativeTraccarRemote
		if previous, ok := c.Bindings[device]; ok {
			// A lost/recreated remote device must never trigger a second create
			// from a stale binding. Explicit local unbind is required first.
			var found bool
			remote, found, e = s.nativeTraccarLookup(r.Context(), c, i, device)
			if e == nil && (!found || remote.ID != previous.NumericID) {
				e = conflict("Traccar binding changed; revoke old local binding first")
			}
		} else {
			remote, e = s.nativeTraccarProvision(r.Context(), c, i, device)
		}
		if e != nil {
			writeError(w, e)
			break
		}
		b := nativeTraccarBinding{DeviceID: device, UniqueID: remote.UniqueID, NumericID: remote.ID, Enabled: true}
		if previous, ok := c.Bindings[device]; ok && previous.NumericID != remote.ID {
			writeError(w, conflict("Traccar binding changed; revoke old local binding first"))
			break
		}
		c.Bindings[device] = b
		if e = s.store.nativeTraccarCAS(i.ID, old, accountCipher, c); e != nil {
			writeError(w, e)
			break
		}
		write(w, 200, nativeTraccarBindingPublic(i, b, c, a))
	case "PUT /findhub/traccar/{deviceId}/{instanceName}":
		var input struct {
			Enabled  *bool  `json:"enabled"`
			URL      string `json:"url"`
			DeviceID string `json:"deviceId"`
		}
		if e = nativeTraccarDecode(w, r, &input); e != nil {
			writeError(w, e)
			break
		}
		b, ok := c.Bindings[device]
		if !ok || input.Enabled == nil || input.DeviceID != b.UniqueID || input.URL != c.ReceiverURL || b.UniqueID != nativeTraccarUnique(i.ID, device) {
			writeError(w, conflict("Only an existing verified Traccar binding can be edited"))
			break
		}
		if *input.Enabled {
			if !s.nativeTraccarDedicated(i, a, c.Token) {
				writeError(w, bad("Use a dedicated Traccar account token"))
				break
			}
			if _, e = nativeTraccarOwnedDevice(a, device); e != nil {
				writeError(w, e)
				break
			}
			remote, found, x := s.nativeTraccarLookup(r.Context(), c, i, device)
			if x != nil {
				writeError(w, x)
				break
			}
			if !found || remote.ID != b.NumericID {
				writeError(w, conflict("Traccar binding unavailable"))
				break
			}
		}
		b.Enabled = *input.Enabled
		c.Bindings[device] = b
		if e = s.store.nativeTraccarCAS(i.ID, old, accountCipher, c); e != nil {
			writeError(w, e)
			break
		}
		write(w, 200, nativeTraccarBindingPublic(i, b, c, a))
	case "DELETE /findhub/traccar/{deviceId}/{instanceName}":
		b, ok := c.Bindings[device]
		if !ok {
			w.WriteHeader(204)
			break
		}
		if b.UniqueID != nativeTraccarUnique(i.ID, device) {
			writeError(w, conflict("Traccar binding identity mismatch"))
			break
		}
		// This request removes the local association only. No tracking,
		// remote device/history deletion, external authorization revocation.
		delete(c.Bindings, device)
		if e = s.store.nativeTraccarCAS(i.ID, old, accountCipher, c); e != nil {
			writeError(w, e)
			break
		}
		w.WriteHeader(204)
	default:
		writeError(w, &ResponseError{501, "Unsupported native Traccar operation"})
	}
	return true
}
