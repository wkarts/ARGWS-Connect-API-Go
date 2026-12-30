package connect

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"connect-api-go/internal/findhub"
	"github.com/google/uuid"
)

const nativeFindHubKind = "findhub-native-account"
const nativeFindHubRecordID = "account"
const nativeFindHubMode = "native_catalogue"

type nativeFindHubChallenge struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	TokenHash string `json:"token_hash"`
	Expires   int64  `json:"expires"`
}
type nativeFindHubDevice struct {
	ID                   string  `json:"id"`
	GoogleDeviceID       string  `json:"googleDeviceId"`
	Name                 string  `json:"name"`
	IdentifierType       string  `json:"identifierType"`
	DeviceType           string  `json:"deviceType"`
	Manufacturer         string  `json:"manufacturer,omitempty"`
	Model                string  `json:"model,omitempty"`
	BatteryTier          string  `json:"batteryTier,omitempty"`
	BatteryTierSource    string  `json:"batteryTierSource,omitempty"`
	DeviceCodename       string  `json:"deviceCodename,omitempty"`
	ProductName          string  `json:"productName,omitempty"`
	Carrier              string  `json:"carrier,omitempty"`
	AndroidSDKVersion    uint64  `json:"androidSdkVersion,omitempty"`
	GMSCoreVersionCode   uint64  `json:"gmsCoreVersionCode,omitempty"`
	ProviderRegisteredAt *string `json:"providerRegisteredAt"`
	ProviderResponseAt   *string `json:"providerResponseAt"`
	FamilyLinkManaged    bool    `json:"familyLinkManaged"`
	FastPairModelID      string  `json:"fastPairModelId,omitempty"`
	PairedAt             *string `json:"pairedAt"`
	OwnerVerified        bool    `json:"ownerVerified"`
	CatalogueStale       bool    `json:"catalogueStale,omitempty"`
	AvatarVersion        *string `json:"avatarVersion,omitempty"`
	ProviderStatusAt     *string `json:"providerStatusAt"`
	LocateSupported      bool    `json:"locateSupported"` // always false until native location transport exists
	TrackingEnabled      bool    `json:"trackingEnabled"`
}
type nativeFindHubAccount struct {
	Mode         string                  `json:"mode"`
	State        string                  `json:"state"`
	Email        string                  `json:"email,omitempty"`
	AndroidID    string                  `json:"android_id,omitempty"`
	AccountToken string                  `json:"account_token,omitempty"`
	Challenge    *nativeFindHubChallenge `json:"challenge,omitempty"`
	Catalogue    []nativeFindHubDevice   `json:"catalogue"`
	Partial      bool                    `json:"partial"`
	VerifiedAt   string                  `json:"verified_at,omitempty"`
	LastAttempt  int64                   `json:"last_attempt,omitempty"`
	FailureCode  string                  `json:"failure_code,omitempty"`
}
type nativeFindHubLister func(context.Context, string, string, string) (findhub.CatalogueResult, error)

func nativeFindHubEnabled() bool {
	return true // native module is intrinsic; account enrollment remains authorized
}
func secureNativeFindHubRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	// A forwarded header is not proof of TLS. Allow direct loopback only.
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Forwarded-Proto") != "" {
		return false
	}
	h := r.Host
	if v, _, e := net.SplitHostPort(h); e == nil {
		h = v
	}
	h = strings.Trim(h, "[]")
	return strings.EqualFold(h, "localhost") || (net.ParseIP(h) != nil && net.ParseIP(h).IsLoopback())
}
func nativeEmail(raw string) string {
	email := strings.ToLower(strings.TrimSpace(raw))
	if len(email) > 320 || strings.Count(email, "@") != 1 || strings.IndexFunc(email, func(r rune) bool { return r <= ' ' || r >= 127 }) >= 0 {
		return ""
	}
	local, domain, _ := strings.Cut(email, "@")
	if local == "" || domain == "" || !strings.Contains(domain, ".") {
		return ""
	}
	return email
}
func (s *Store) nativeFindHubRead(id string) (nativeFindHubAccount, string, error) {
	var a nativeFindHubAccount
	var cipher string
	e := s.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?", id, nativeFindHubKind, nativeFindHubRecordID).Scan(&cipher)
	if e != nil {
		return a, "", e
	}
	raw, e := s.openValue(integrationRecordAAD(id, nativeFindHubKind, nativeFindHubRecordID), cipher)
	if e != nil || json.Unmarshal([]byte(raw), &a) != nil || a.Mode != nativeFindHubMode {
		return nativeFindHubAccount{}, "", errors.New("native Find Hub record unavailable")
	}
	return a, cipher, nil
}
func (s *Store) nativeFindHubCipher(id string, a nativeFindHubAccount) (string, error) {
	raw, e := json.Marshal(a)
	if e != nil || len(raw) > 8<<20 {
		return "", errors.New("native Find Hub record exceeds limit")
	}
	defer clear(raw)
	return s.seal(integrationRecordAAD(id, nativeFindHubKind, nativeFindHubRecordID), string(raw))
}
func (s *Store) nativeFindHubCAS(id, old string, a nativeFindHubAccount) (string, error) {
	cipher, e := s.nativeFindHubCipher(id, a)
	if e != nil {
		return "", e
	}
	res, e := s.db.Exec("UPDATE integration_records SET cipher=?,updated=? WHERE instance_id=? AND record_kind=? AND id=? AND cipher=?", cipher, nowISO(), id, nativeFindHubKind, nativeFindHubRecordID, old)
	if e != nil {
		return "", e
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return "", conflict("Find Hub account state changed")
	}
	return cipher, nil
}
func (s *Store) insertNativeFindHub(i Instance, token, email string) error {
	local, e := s.seal(i.ID, token)
	if e != nil {
		return e
	}
	a := nativeFindHubAccount{Mode: nativeFindHubMode, State: "WAITING_AUTH", Email: email, Catalogue: []nativeFindHubDevice{}}
	cipher, e := s.nativeFindHubCipher(i.ID, a)
	if e != nil {
		return e
	}
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("INSERT INTO instances(id,name,integration,number,token_hash,token_cipher,created_at,settings,webhook) VALUES(?,?,?,?,?,?,?,?,?)", i.ID, i.Name, i.Integration, "", i.TokenHash, local, i.Created, "{}", "{}"); e != nil {
		return e
	}
	now := nowISO()
	if _, e = tx.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) VALUES(?,?,?,?,?,?,?,?)", i.ID, nativeFindHubKind, nativeFindHubRecordID, "", "", cipher, now, now); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Server) nativeFindHubBind(w http.ResponseWriter, r *http.Request, b Object) {
	if !nativeFindHubEnabled() {
		writeError(w, &ResponseError{503, "Native Find Hub catalogue is disabled"})
		return
	}
	if !s.admin(r) {
		writeError(w, unauthorized())
		return
	}
	name, token := str(b, "instanceName"), str(b, "token")
	// Email is an account intent, not evidence of Google authorization.
	// Optional for existing API clients; protected and normalized before
	// creating the instance, and never sent to Google at this step.
	email := ""
	if raw, supplied := b["findHubEmail"]; supplied {
		value, ok := raw.(string)
		if !ok || nativeEmail(value) == "" {
			writeError(w, bad("Valid account email required"))
			return
		}
		if !secureNativeFindHubRequest(r) {
			writeError(w, &ResponseError{403, "Native account enrollment requires TLS or direct loopback"})
			return
		}
		email = nativeEmail(value)
	}
	if !namePattern.MatchString(name) || str(b, "findHubUpstreamToken") != "" || str(b, "findHubUpstreamName") != "" {
		writeError(w, bad("Invalid native Find Hub instance"))
		return
	}
	if token == "" {
		k := make([]byte, 32)
		if _, e := rand.Read(k); e != nil {
			writeError(w, e)
			return
		}
		token = hex.EncodeToString(k)
	}
	if len(token) > 512 || eq(digest(token), s.tokenHash) {
		writeError(w, bad("Use an independent local API token"))
		return
	}
	i := Instance{ID: uuid.NewString(), Name: name, Integration: findHubProvider, TokenHash: digest(token), Created: nowISO(), Status: "close"}
	if e := s.store.insertNativeFindHub(i, token, email); e != nil {
		writeError(w, conflict("Instance name or token already exists"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	write(w, 201, Object{"instance": Object{"instanceName": i.Name, "instanceId": i.ID, "integration": findHubProvider, "status": "close"}, "hash": token, "provider": findHubProvider, "adapter": nativeFindHubMode, "settings": Object{}})
}
func nativeCatalogueStatus(a nativeFindHubAccount) Object {
	now := time.Now()
	pending := a.Challenge != nil && a.Challenge.Expires > now.Unix()
	expires := ""
	if pending {
		expires = time.Unix(a.Challenge.Expires, 0).UTC().Format(time.RFC3339)
	}
	available := a.State != "CATALOGUE_READY" && !((a.State == "VERIFYING" || a.State == "REFRESHING") && now.Unix()-a.LastAttempt < 120)
	out := Object{"state": a.State, "lastAttemptAt": nativeCatalogueAttemptAt(a.LastAttempt), "failureCode": a.FailureCode, "email": a.Email, "linked": a.AccountToken != "", "ready": false, "catalogueReady": a.State == "CATALOGUE_READY", "cataloguePartial": a.Partial, "verifiedAt": a.VerifiedAt, "adapter": nativeFindHubMode, "enrollmentAvailable": available, "enrollmentPending": pending, "enrollmentExpiresAt": expires, "capabilities": Object{"catalogue": true, "location": false, "sound": false, "tracking": false, "browserAuth": false}}
	canRefresh := a.AccountToken != "" && (a.State == "CATALOGUE_READY" || a.State == "CATALOGUE_STALE" || a.State == "REFRESHING" && now.Unix()-a.LastAttempt >= 120)
	out["refreshAvailable"] = canRefresh && now.Unix()-a.LastAttempt >= 60
	if a.AccountToken != "" && (a.State == "CATALOGUE_READY" || a.State == "CATALOGUE_STALE") {
		out["catalogueCount"] = len(a.Catalogue)
	}
	return out
}

// Only fixed diagnostic codes may cross the API or enter persistent state.
// Provider responses, credentials and raw error messages are never exposed.
func nativeCatalogueAttemptAt(value int64) string {
	if value <= 0 {
		return ""
	}
	return time.Unix(value, 0).UTC().Format(time.RFC3339)
}

func nativeCatalogueFailure(err error) (string, bool) {
	var auth *findhub.AuthFailure
	if errors.As(err, &auth) {
		switch auth.Code {
		case "invalid_credentials", "interactive_auth_required", "integrity_required", "account_mismatch", "token_missing", "authorization_required":
			return auth.Code, true
		case "rate_limited", "service_unavailable", "invalid_response", "invalid_request":
			return auth.Code, false
		}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "request_interrupted", false
	}
	return "catalogue_unavailable", false
}

func (s *Server) nativeFindHubCatalogue(ctx context.Context, email, id, token string) (findhub.CatalogueResult, error) {
	if s.nativeCatalogue != nil {
		return s.nativeCatalogue(ctx, email, id, token)
	}
	a, e := findhub.NewAuthorizedAccount(email, id, token)
	if e != nil {
		return findhub.CatalogueResult{}, e
	}
	c, e := findhub.NewNovaClient(a)
	if e != nil {
		return findhub.CatalogueResult{}, e
	}
	return c.ListDevices(ctx)
}
func projectNativeCatalogue(instance string, result findhub.CatalogueResult, previous []nativeFindHubDevice) ([]nativeFindHubDevice, error) {
	if len(result.Devices) > 10000 {
		return nil, bad("Device catalogue exceeds limit")
	}
	items := map[string]nativeFindHubDevice{}
	// A partial provider response is never authority to remove earlier devices.
	if len(result.Failures) > 0 {
		for _, d := range previous {
			d.OwnerVerified = false // stale metadata cannot prove current authorization
			d.CatalogueStale = true
			items[d.ID] = d
		}
	}
	for _, d := range result.Devices {
		if d.GoogleDeviceID == "" || len(d.GoogleDeviceID) > 512 || strings.IndexFunc(d.GoogleDeviceID, func(r rune) bool { return r < 32 }) >= 0 {
			return nil, errors.New("invalid provider device identity")
		}
		id := "fh_" + digest(instance + "\x00" + d.GoogleDeviceID)[:32]
		ownerVerified, conflictingAccess := false, false
		for _, access := range d.AccessInformation {
			if !access.ThisAccount {
				continue
			}
			if access.IsOwner && access.HasAccess {
				ownerVerified = true
			} else {
				conflictingAccess = true
			}
		}
		ownerVerified = ownerVerified && !conflictingAccess
		items[id] = nativeFindHubDevice{ID: id, GoogleDeviceID: d.GoogleDeviceID, Name: d.Name, IdentifierType: d.IdentifierType, DeviceType: d.DeviceType, Manufacturer: d.Manufacturer, Model: d.Model, BatteryTier: d.BatteryTier, ProviderStatusAt: d.ProviderStatusAt,
			BatteryTierSource: d.BatteryTierSource, DeviceCodename: d.DeviceCodename, ProductName: d.ProductName,
			Carrier: d.Carrier, AndroidSDKVersion: d.AndroidSDKVersion, GMSCoreVersionCode: d.GMSCoreVersionCode,
			ProviderRegisteredAt: d.ProviderRegisteredAt, ProviderResponseAt: d.ProviderResponseAt,
			FamilyLinkManaged: d.FamilyLinkManaged, FastPairModelID: d.FastPairModelID, PairedAt: d.PairedAt,
			OwnerVerified: ownerVerified}
	}
	if len(items) > 10000 {
		return nil, bad("Device catalogue exceeds limit")
	}
	out := make([]nativeFindHubDevice, 0, len(items))
	for _, v := range items {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].ID < out[j].ID
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (s *Server) nativeFindHubAuthStart(w http.ResponseWriter, r *http.Request, i Instance, a nativeFindHubAccount, cipher string) {
	if !s.admin(r) || !secureNativeFindHubRequest(r) {
		writeError(w, &ResponseError{403, "Native account enrollment requires administrator and TLS or direct loopback"})
		return
	}
	var b struct {
		Email string `json:"email"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(&b) != nil || d.Decode(new(any)) != io.EOF {
		writeError(w, bad("Invalid enrollment request"))
		return
	}
	email := nativeEmail(b.Email)
	if email == "" {
		writeError(w, bad("Valid account email required"))
		return
	}
	if a.Email != "" && a.Email != email && (a.VerifiedAt != "" || a.AccountToken != "" || len(a.Catalogue) > 0) {
		writeError(w, conflict("Use the originally linked Google account or create another instance"))
		return
	}
	if a.State == "CATALOGUE_READY" || ((a.State == "VERIFYING" || a.State == "REFRESHING") && time.Now().Unix()-a.LastAttempt < 120) {
		writeError(w, conflict("An account is already linked or busy"))
		return
	}
	secret := make([]byte, 32)
	if _, e := rand.Read(secret); e != nil {
		writeError(w, e)
		return
	}
	token := hex.EncodeToString(secret)
	a.Email = email
	a.State = "WAITING_AUTH"
	a.Challenge = &nativeFindHubChallenge{ID: uuid.NewString(), Email: email, TokenHash: digest(token), Expires: time.Now().Add(10 * time.Minute).Unix()}
	if _, e := s.store.nativeFindHubCAS(i.ID, cipher, a); e != nil {
		writeError(w, e)
		return
	}
	write(w, 201, Object{"sessionId": a.Challenge.ID, "bridgeToken": token, "state": a.State, "authMode": "authorized-catalogue-credential", "renewal": a.VerifiedAt != "", "expiresAt": time.Unix(a.Challenge.Expires, 0).UTC().Format(time.RFC3339)})
}
func (s *Server) nativeFindHubAuthImport(w http.ResponseWriter, r *http.Request, i Instance, a nativeFindHubAccount, cipher string) {
	if !s.admin(r) || !secureNativeFindHubRequest(r) {
		writeError(w, &ResponseError{403, "Native account enrollment requires administrator and TLS or direct loopback"})
		return
	}
	var b struct {
		SessionID    string `json:"sessionId"`
		BridgeToken  string `json:"bridgeToken"`
		Email        string `json:"email"`
		AndroidID    string `json:"androidId"`
		AccountToken string `json:"accountToken"`
		Authorized   bool   `json:"authorizedAccount"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
	d.DisallowUnknownFields()
	if d.Decode(&b) != nil || d.Decode(new(any)) != io.EOF || !b.Authorized {
		writeError(w, bad("Expected explicitly authorized account catalogue credentials"))
		return
	}
	c := a.Challenge
	if c == nil || c.Expires <= time.Now().Unix() || c.ID != b.SessionID || c.Email != nativeEmail(b.Email) || !eq(c.TokenHash, digest(b.BridgeToken)) {
		writeError(w, unauthorized())
		return
	}
	if _, e := findhub.NewAuthorizedAccount(b.Email, b.AndroidID, b.AccountToken); e != nil {
		writeError(w, bad("Invalid authorized account credentials"))
		return
	}
	// Single-use challenge is consumed atomically before any provider request.
	a.Challenge = nil
	a.State = "VERIFYING"
	a.FailureCode = ""
	a.LastAttempt = time.Now().Unix()
	next, e := s.store.nativeFindHubCAS(i.ID, cipher, a)
	if e != nil {
		writeError(w, e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	result, e := s.nativeFindHubCatalogue(ctx, b.Email, b.AndroidID, b.AccountToken)
	if e == nil {
		var projected []nativeFindHubDevice
		projected, e = projectNativeCatalogue(i.ID, result, nil)
		if e == nil {
			a.Catalogue = projected
		}
	}
	if e != nil {
		a.State = "AUTH_REQUIRED"
		a.FailureCode, _ = nativeCatalogueFailure(e)
		a.AccountToken = ""
		a.AndroidID = ""
		a.Catalogue = []nativeFindHubDevice{}
		a.Partial = false
		if _, saveErr := s.store.nativeFindHubCAS(i.ID, next, a); saveErr != nil {
			writeError(w, saveErr)
			return
		}
		writeError(w, &ResponseError{409, "Provider catalogue authorization failed; start a new enrollment"})
		return
	}
	a.State = "CATALOGUE_READY"
	a.FailureCode = ""
	a.Email = nativeEmail(b.Email)
	a.AndroidID = b.AndroidID
	a.AccountToken = b.AccountToken
	a.VerifiedAt = nowISO()
	a.Partial = len(result.Failures) > 0
	if _, e = s.store.nativeFindHubCAS(i.ID, next, a); e != nil {
		writeError(w, e)
		return
	}
	s.event(i, Event{Name: "findhub.devices.updated", Data: Object{"devices": s.nativeFindHubAvatarVersions(i.ID, a.Catalogue)}})
	write(w, 200, nativeCatalogueStatus(a))
}

func (s *Server) nativeFindHubRoute(w http.ResponseWriter, r *http.Request, i Instance, a nativeFindHubAccount, cipher string) {
	w.Header().Set("Cache-Control", "no-store")
	if !nativeFindHubEnabled() {
		writeError(w, &ResponseError{503, "Native Find Hub catalogue is disabled"})
		return
	}
	switch r.Pattern {
	case "POST /findhub/auth/start/{instanceName}":
		s.nativeFindHubAuthStart(w, r, i, a, cipher)
	case "POST /findhub/auth/import/{instanceName}":
		s.nativeFindHubAuthImport(w, r, i, a, cipher)
	case "POST /findhub/auth/browser/cancel/{instanceName}":
		s.nativeFindHubAuthCancel(w, r, i, a, cipher)
	case "GET /findhub/protocol/state/{instanceName}":
		write(w, 200, nativeFindHubProtocolState(a))
	case "GET /findhub/auth/status/{instanceName}":
		write(w, 200, nativeCatalogueStatus(a))
	case "POST /findhub/disconnect/{instanceName}":
		a.Challenge = nil
		a.AndroidID = ""
		a.AccountToken = ""
		a.State = "WAITING_AUTH"
		// Node disconnect preserves local device metadata; revoke all current
		// provider authority and hide the encrypted catalogue until a new verified link.
		for idx := range a.Catalogue {
			a.Catalogue[idx].OwnerVerified = false
			a.Catalogue[idx].CatalogueStale = true
		}
		a.Partial = false
		a.FailureCode = ""
		if _, e := s.store.nativeFindHubCAS(i.ID, cipher, a); e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, nativeCatalogueStatus(a))
	case "GET /findhub/devices/{instanceName}", "GET /findhub/device/{deviceId}/{instanceName}":
		if (a.State != "CATALOGUE_READY" && a.State != "CATALOGUE_STALE") || a.AccountToken == "" {
			writeError(w, conflict("Native catalogue is not authorized"))
			return
		}
		if a.State == "CATALOGUE_STALE" {
			w.Header().Set("X-Connect-FindHub-Catalogue", "stale")
		} else {
			w.Header().Set("X-Connect-FindHub-Catalogue", map[bool]string{true: "partial", false: "complete"}[a.Partial])
		}
		devices := s.nativeFindHubAvatarVersions(i.ID, a.Catalogue)
		if r.PathValue("deviceId") == "" {
			write(w, 200, devices)
			return
		}
		for _, device := range devices {
			if device.ID == r.PathValue("deviceId") {
				write(w, 200, device)
				return
			}
		}
		writeError(w, &ResponseError{404, "Device not found"})
	case "POST /findhub/devices/refresh/{instanceName}":
		if a.AccountToken == "" || (a.State != "CATALOGUE_READY" && a.State != "REFRESHING" && a.State != "CATALOGUE_STALE") {
			writeError(w, conflict("Native catalogue is not authorized"))
			return
		}
		if (a.State == "REFRESHING" && time.Now().Unix()-a.LastAttempt < 120) || time.Now().Unix()-a.LastAttempt < 60 {
			writeError(w, &ResponseError{429, "Wait before refreshing the provider catalogue"})
			return
		}
		a.State = "REFRESHING"
		a.FailureCode = ""
		a.LastAttempt = time.Now().Unix()
		next, e := s.store.nativeFindHubCAS(i.ID, cipher, a)
		if e != nil {
			writeError(w, e)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		result, e := s.nativeFindHubCatalogue(ctx, a.Email, a.AndroidID, a.AccountToken)
		if e == nil {
			var projected []nativeFindHubDevice
			projected, e = projectNativeCatalogue(i.ID, result, a.Catalogue)
			if e == nil {
				a.Catalogue = projected
			}
		}
		if e != nil {
			a.State = "CATALOGUE_STALE"
			var reauthorize bool
			a.FailureCode, reauthorize = nativeCatalogueFailure(e)
			if reauthorize {
				a.State = "AUTH_REQUIRED"
				a.AccountToken = ""
				a.AndroidID = ""
				a.Catalogue = []nativeFindHubDevice{}
				a.Partial = false
			} else {
				for idx := range a.Catalogue {
					a.Catalogue[idx].OwnerVerified = false
					a.Catalogue[idx].CatalogueStale = true
				}
			}
			if _, saveErr := s.store.nativeFindHubCAS(i.ID, next, a); saveErr != nil {
				writeError(w, saveErr)
				return
			}
			writeError(w, &ResponseError{503, "Provider catalogue unavailable; verification required"})
			return
		}
		a.State = "CATALOGUE_READY"
		a.FailureCode = ""
		a.VerifiedAt = nowISO()
		a.Partial = len(result.Failures) > 0
		if _, e = s.store.nativeFindHubCAS(i.ID, next, a); e != nil {
			writeError(w, e)
			return
		}
		w.Header().Set("X-Connect-FindHub-Catalogue", map[bool]string{true: "partial", false: "complete"}[a.Partial])
		devices := s.nativeFindHubAvatarVersions(i.ID, a.Catalogue)
		s.event(i, Event{Name: "findhub.devices.updated", Data: Object{"devices": devices}})
		write(w, 200, devices)
	default:
		writeError(w, &ResponseError{501, "Native Find Hub currently supports authorized device catalogue only"})
	}
}

// Distinguish an absent native record from failed/corrupted access. Never fall
// back to an external instance when the native binding cannot be verified.
func (s *Server) nativeFindHubLookup(i Instance) (nativeFindHubAccount, string, bool, error) {
	a, c, e := s.store.nativeFindHubRead(i.ID)
	if errors.Is(e, sql.ErrNoRows) {
		return a, "", false, nil
	}
	if e != nil {
		return a, "", false, &ResponseError{503, "Find Hub account record unavailable"}
	}
	return a, c, true, nil
}
