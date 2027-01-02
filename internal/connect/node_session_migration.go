package connect

// Offline, explicit import of one already paired device from a protected
// operator-provided conversion envelope. Never connects to WhatsApp, opens
// the source database, exports key material or initializes an HTTP service.
import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.mau.fi/whatsmeow/types"
)

const nodeSessionEnvelopeMagic = "CONNECT-WA-SESSION-1\n"
const nodeSessionFormat = "connect-wa-session/v1"
const nodeSessionConverter = "wa-store-migrate@0.1.1"
const nodeSessionMaxEnvelope = 128 << 20
const nodeSessionMaxRows = 200000

type NodeSessionMigrationOptions struct {
	DataDir, EnvelopeFile, KeyFile, ExpectedPlan string
	ConfirmSourceStopped                         bool
}
type NodeSessionMigrationReport struct {
	Format         string         `json:"format"`
	SourceProvider string         `json:"sourceProvider"`
	Converter      string         `json:"converter"`
	PlanSHA256     string         `json:"planSha256"`
	Counts         map[string]int `json:"counts"`
	CacheDiscarded int            `json:"deviceListCacheDiscarded"`
	Applied        bool           `json:"applied"`
}
type sessionKeyPair struct {
	PubKey  []byte `json:"pubKey"`
	PrivKey []byte `json:"privKey"`
}
type sessionSignedPreKey struct {
	KeyID     uint32         `json:"keyId"`
	KeyPair   sessionKeyPair `json:"keyPair"`
	Signature []byte         `json:"signature"`
}
type sessionAccount struct {
	Details             []byte `json:"details"`
	AccountSignatureKey []byte `json:"accountSignatureKey"`
	AccountSignature    []byte `json:"accountSignature"`
	DeviceSignature     []byte `json:"deviceSignature"`
}
type sessionDevice struct {
	NoiseKey       sessionKeyPair      `json:"noiseKey"`
	IdentityKey    sessionKeyPair      `json:"identityKey"`
	SignedPreKey   sessionSignedPreKey `json:"signedPreKey"`
	RegistrationID uint32              `json:"registrationId"`
	AdvSecretKey   []byte              `json:"advSecretKey"`
	Account        *sessionAccount     `json:"account"`
	MeJID          string              `json:"meJid"`
	MeLID          string              `json:"meLid,omitempty"`
	Platform       string              `json:"platform,omitempty"`
	BusinessName   string              `json:"businessName,omitempty"`
	PushName       string              `json:"pushName,omitempty"`
	FacebookUUID   string              `json:"facebookUuid,omitempty"`
	Initialized    *bool               `json:"initialized,omitempty"`
}
type sessionPreKey struct {
	KeyID    uint32         `json:"keyId"`
	KeyPair  sessionKeyPair `json:"keyPair"`
	Uploaded bool           `json:"uploaded"`
}
type sessionIdentity struct {
	Addr        string `json:"addr"`
	IdentityKey []byte `json:"identityKey"`
}
type sessionRecord struct {
	Addr    string `json:"addr"`
	Session []byte `json:"session"`
}
type sessionSenderKey struct {
	GroupID    string `json:"groupId"`
	SenderAddr string `json:"senderAddr"`
	Record     []byte `json:"record"`
}
type sessionAppKey struct {
	KeyID       []byte `json:"keyId"`
	KeyData     []byte `json:"keyData"`
	Timestamp   int64  `json:"timestamp"`
	Fingerprint []byte `json:"fingerprint"`
}
type sessionAppVersion struct {
	Collection string `json:"collection"`
	Version    uint64 `json:"version"`
	Hash       []byte `json:"hash"`
}
type sessionAppMAC struct {
	Collection string `json:"collection"`
	Version    uint64 `json:"version"`
	IndexMAC   []byte `json:"indexMac"`
	ValueMAC   []byte `json:"valueMac"`
}
type sessionContact struct {
	JID          string `json:"jid"`
	FirstName    string `json:"firstName,omitempty"`
	FullName     string `json:"fullName,omitempty"`
	PushName     string `json:"pushName,omitempty"`
	BusinessName string `json:"businessName,omitempty"`
}
type sessionPrivacy struct {
	UserJID          string `json:"userJid"`
	Token            []byte `json:"token"`
	TimestampS       int64  `json:"timestampS"`
	SenderTimestampS *int64 `json:"senderTimestampS,omitempty"`
}
type sessionMessageSecret struct {
	ChatJID   string `json:"chatJid"`
	SenderJID string `json:"senderJid"`
	MessageID string `json:"messageId"`
	Key       []byte `json:"key"`
}
type sessionLIDMap struct {
	LID string `json:"lid"`
	PN  string `json:"pn"`
}
type nodeSessionSnapshot struct {
	Device               sessionDevice          `json:"device"`
	PreKeys              []sessionPreKey        `json:"preKeys,omitempty"`
	Identities           []sessionIdentity      `json:"identities,omitempty"`
	Sessions             []sessionRecord        `json:"sessions,omitempty"`
	SenderKeys           []sessionSenderKey     `json:"senderKeys,omitempty"`
	AppStateSyncKeys     []sessionAppKey        `json:"appStateSyncKeys,omitempty"`
	AppStateVersions     []sessionAppVersion    `json:"appStateVersions,omitempty"`
	AppStateMutationMACs []sessionAppMAC        `json:"appStateMutationMacs,omitempty"`
	Contacts             []sessionContact       `json:"contacts,omitempty"`
	PrivacyTokens        []sessionPrivacy       `json:"privacyTokens,omitempty"`
	MessageSecrets       []sessionMessageSecret `json:"messageSecrets,omitempty"`
	LIDMappings          []sessionLIDMap        `json:"lidMappings,omitempty"`
	NCTSalt              []byte                 `json:"nctSalt,omitempty"`
}
type sessionLoss struct {
	Domain   string `json:"domain"`
	Severity string `json:"severity"`
	Count    int    `json:"count"`
}
type sessionAudit struct {
	Complete       bool           `json:"complete"`
	UnknownDomains int            `json:"unknownDomains"`
	Counts         map[string]int `json:"counts"`
	Losses         []sessionLoss  `json:"losses"`
}
type sessionEnvelope struct {
	Format             string              `json:"format"`
	Converter          string              `json:"converter"`
	SourceProvider     string              `json:"sourceProvider"`
	SourceInstanceID   string              `json:"sourceInstanceId"`
	SourceBackupSHA256 string              `json:"sourceBackupSHA256"`
	SourceStopped      bool                `json:"sourceStopped"`
	Audit              sessionAudit        `json:"audit"`
	Snapshot           nodeSessionSnapshot `json:"snapshot"`
}

var sessionSignalAddress = regexp.MustCompile(`^[0-9]{1,25}(_1)?:([0-9]{1,5})$`)
var sessionUser = regexp.MustCompile(`^[0-9]{1,25}$`)
var sessionGroup = regexp.MustCompile(`^[0-9-]{1,64}$`)
var sessionCollection = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func sessionErr(stage string) error { return errors.New("Node session migration refused: " + stage) }

// strict JSON checks duplicate/unknown fields and structural depth before
// decoding. Error messages never include JSON, JIDs or credential bytes.
func sessionStrictJSON(raw []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 64 {
			return sessionErr("JSON depth")
		}
		tok, e := d.Token()
		if e != nil {
			return sessionErr("JSON shape")
		}
		if typ, ok := tok.(json.Delim); ok {
			switch typ {
			case '{':
				keys := map[string]bool{}
				for d.More() {
					key, e := d.Token()
					if e != nil {
						return sessionErr("JSON object")
					}
					k, ok := key.(string)
					if !ok || keys[strings.ToLower(k)] {
						return sessionErr("duplicate JSON field")
					}
					keys[strings.ToLower(k)] = true
					if e = walk(depth + 1); e != nil {
						return e
					}
				}
			case '[':
				for d.More() {
					if e = walk(depth + 1); e != nil {
						return e
					}
				}
			default:
				return sessionErr("JSON shape")
			}
			if _, e = d.Token(); e != nil {
				return sessionErr("JSON end")
			}
		}
		return nil
	}
	if e := walk(0); e != nil {
		return e
	}
	if _, e := d.Token(); e != io.EOF {
		return sessionErr("trailing JSON")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(out); e != nil {
		return sessionErr("incompatible JSON schema")
	}
	if d.Decode(new(any)) != io.EOF {
		return sessionErr("trailing JSON")
	}
	return nil
}
func sessionReadProtected(path string, limit int64) ([]byte, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, sessionErr("explicit absolute local path required")
	}
	if e := checkSessionPath(path, false); e != nil {
		return nil, e
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, sessionErr("protected input unavailable")
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > limit {
		return nil, sessionErr("protected input size")
	}
	now, e := os.Lstat(path)
	if e != nil || !os.SameFile(st, now) {
		return nil, sessionErr("input changed")
	}
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(b)) != st.Size() {
		clear(b)
		return nil, sessionErr("protected input read")
	}
	return b, nil
}
func openSessionEnvelope(raw, key []byte) (sessionEnvelope, error) {
	var env sessionEnvelope
	if len(key) != 32 || len(raw) < len(nodeSessionEnvelopeMagic)+12+16 || !bytes.Equal(raw[:len(nodeSessionEnvelopeMagic)], []byte(nodeSessionEnvelopeMagic)) {
		return env, sessionErr("encrypted handoff format")
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return env, sessionErr("cipher")
	}
	aead, e := cipher.NewGCM(block)
	if e != nil {
		return env, sessionErr("cipher")
	}
	off := len(nodeSessionEnvelopeMagic)
	plain, e := aead.Open(nil, raw[off:off+12], raw[off+12:], []byte(nodeSessionEnvelopeMagic))
	if e != nil {
		return env, sessionErr("encrypted handoff authentication")
	}
	defer clear(plain)
	if e = sessionStrictJSON(plain, &env); e != nil {
		return env, e
	}
	return env, nil
}
func sessionCounts(s nodeSessionSnapshot) map[string]int {
	return map[string]int{"identity": 1, "signedPreKey": 1, "preKeys": len(s.PreKeys), "signalIdentities": len(s.Identities), "sessions": len(s.Sessions), "senderKeys": len(s.SenderKeys), "appStateSyncKeys": len(s.AppStateSyncKeys), "appStateVersions": len(s.AppStateVersions), "appStateMutationMacs": len(s.AppStateMutationMACs), "contacts": len(s.Contacts), "privacyTokens": len(s.PrivacyTokens), "messageSecrets": len(s.MessageSecrets), "lidMappings": len(s.LIDMappings), "deviceLists": 0, "senderKeyDistributions": 0}
}
func validateSessionAudit(e sessionEnvelope) (map[string]int, int, error) {
	if e.Format != nodeSessionFormat || e.Converter != nodeSessionConverter || (e.SourceProvider != "WHATSAPP-BAILEYS" && e.SourceProvider != "WHATSAPP-ZAPO") || !migrationID.MatchString(e.SourceInstanceID) || !migrationDigest.MatchString(e.SourceBackupSHA256) || !e.SourceStopped || !e.Audit.Complete || e.Audit.UnknownDomains != 0 {
		return nil, 0, sessionErr("unverified source audit")
	}
	counts := sessionCounts(e.Snapshot)
	a := e.Audit
	if len(a.Counts) != len(counts) {
		return nil, 0, sessionErr("incomplete source inventory")
	}
	cache := 0
	total := 0
	for name, n := range counts {
		source, ok := a.Counts[name]
		if !ok || source < 0 || source > nodeSessionMaxRows {
			return nil, 0, sessionErr("source inventory bounds")
		}
		total += source
		if name == "deviceLists" {
			cache = source
			continue
		}
		if source != n {
			return nil, 0, sessionErr("domain count mismatch or unsupported domain")
		}
	}
	if total > nodeSessionMaxRows {
		return nil, 0, sessionErr("source inventory bounds")
	}
	// Only device list cache can be regenerated by the destination; it is
	// not a ratchet, identity or key. No partial approval for critical state.
	if cache == 0 && len(a.Losses) != 0 {
		return nil, 0, sessionErr("converter reported loss")
	}
	if cache > 0 && (len(a.Losses) != 1 || a.Losses[0].Domain != "deviceLists" || a.Losses[0].Severity != "drop" || a.Losses[0].Count != cache) {
		return nil, 0, sessionErr("unapproved converter loss")
	}
	// Package 0.1.1 marks Baileys sessions/sender keys/privacy lossy. Refuse
	// even a fabricated zero-loss report when those domains are nonempty.
	if e.SourceProvider == "WHATSAPP-BAILEYS" && (counts["sessions"] > 0 || counts["senderKeys"] > 0 || counts["privacyTokens"] > 0) {
		return nil, 0, sessionErr("Baileys converter critical-domain loss")
	}
	return counts, cache, nil
}

func strictSessionJID(raw string, device bool, group bool) (types.JID, error) {
	// ParseJID truncates out-of-range device numbers; canonical equality
	// and explicit suffix checks prevent ambiguous domain/device coercion.
	j, e := types.ParseJID(raw)
	if e != nil || j.String() != raw || j.RawAgent != 0 || j.Integrator != 0 {
		return types.EmptyJID, sessionErr("invalid JID shape")
	}
	if j.Server == types.GroupServer && group && !device && j.Device == 0 && sessionGroup.MatchString(j.User) {
		return j, nil
	}
	if (j.Server != types.DefaultUserServer && j.Server != types.HiddenUserServer) || !sessionUser.MatchString(j.User) || (device && j.Device == 0) || (!device && j.Device != 0) {
		return types.EmptyJID, sessionErr("incompatible JID domain")
	}
	return j, nil
}
func sessionAddress(raw string) error {
	if !sessionSignalAddress.MatchString(raw) {
		return sessionErr("ambiguous Signal address")
	}
	_, d, _ := strings.Cut(raw, ":")
	if _, e := strconv.ParseUint(d, 10, 16); e != nil {
		return sessionErr("Signal device out of range")
	}
	if len(d) > 1 && d[0] == '0' {
		return sessionErr("noncanonical Signal device")
	}
	return nil
}
func sessionSQLite(path string, readOnly bool) string {
	// On Windows C:/... must be a path, not a URI authority. Keep the
	// empty authority and leading slash (file:///C:/...), like storage migration.
	slash := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{Scheme: "file", Path: slash}
	q := url.Values{"_foreign_keys": {"on"}, "_busy_timeout": {"1000"}}
	if readOnly {
		q.Set("mode", "ro")
		q.Set("_query_only", "1")
	} else {
		q.Set("_journal_mode", "DELETE")
	}
	u.RawQuery = q.Encode()
	return u.String()
}
func sessionTarget(ctx context.Context, dir string, e sessionEnvelope) (string, error) {
	if x := checkSessionPath(dir, true); x != nil {
		return "", x
	}
	if _, x := os.Lstat(filepath.Join(dir, backendMarker)); !os.IsNotExist(x) {
		return "", sessionErr("local SQLite metadata required")
	}
	if x := refuseIncompleteStorage(dir); x != nil {
		return "", sessionErr("unfinished storage migration")
	}
	file := filepath.Join(dir, "connect.db")
	if x := checkSessionPath(file, false); x != nil {
		return "", x
	}
	db, x := sql.Open("sqlite3", sessionSQLite(file, true))
	if x != nil {
		return "", sessionErr("target metadata unavailable")
	}
	defer db.Close()
	var provider, number, owner, source string
	if x = db.QueryRowContext(ctx, `SELECT i.integration,i.number,i.owner_jid,m.source_provider FROM instances i JOIN node_migration_instances m ON i.id=m.instance_id WHERE i.id=?`, e.SourceInstanceID).Scan(&provider, &number, &owner, &source); x != nil || provider != "WHATSAPP-WHATSMEOW" || source != e.SourceProvider {
		return "", sessionErr("target migrated instance/provider mismatch")
	}
	pn, x := strictSessionJID(e.Snapshot.Device.MeJID, true, false)
	if x != nil || pn.Server != types.DefaultUserServer {
		return "", sessionErr("linked PN device required")
	}
	if number == "" && owner == "" {
		return "", sessionErr("target identity unknown")
	}
	if number != "" && strings.TrimPrefix(number, "+") != pn.User {
		return "", sessionErr("target number mismatch")
	}
	if owner != "" {
		j, z := types.ParseJID(owner)
		if z != nil || j.String() != owner || j.RawAgent != 0 || j.Integrator != 0 {
			return "", sessionErr("ambiguous target identity")
		}
		match := j.ToNonAD() == pn.ToNonAD() && (j.Device == 0 || j.Device == pn.Device)
		if !match && e.Snapshot.Device.MeLID != "" {
			lid, z := strictSessionJID(e.Snapshot.Device.MeLID, true, false)
			match = z == nil && j.ToNonAD() == lid.ToNonAD() && (j.Device == 0 || j.Device == lid.Device)
		}
		if !match {
			return "", sessionErr("target owner mismatch")
		}
	}
	parent := filepath.Join(dir, "sessions")
	if _, x = os.Lstat(parent); x == nil {
		if x = checkSessionPath(parent, true); x != nil {
			return "", x
		}
	} else if !os.IsNotExist(x) {
		return "", sessionErr("session directory unavailable")
	}
	dest := filepath.Join(parent, e.SourceInstanceID)
	if _, x = os.Lstat(dest); !os.IsNotExist(x) {
		return "", sessionErr("target session already exists; refusing replacement")
	}
	return dest, nil
}

// Use the same atomic private DACL/mode as portable backup staging, not
// os.MkdirTemp (0700 does not create a private Windows ACL). A preexisting
// path is never reused or re-permissioned.
func createPrivateNodeSessionStage(parent string) (string, error) {
	for i := 0; i < 4; i++ {
		var suffix [16]byte
		if _, e := rand.Read(suffix[:]); e != nil {
			return "", sessionErr("private staging unavailable")
		}
		path := filepath.Join(parent, ".node-session-stage-"+hex.EncodeToString(suffix[:]))
		if e := CreatePrivateBackupDirectory(path); os.IsExist(e) {
			continue
		} else if e != nil {
			return "", sessionErr("private staging unavailable")
		}
		return path, nil
	}
	return "", sessionErr("private staging unavailable")
}

// ValidateNodeSessionTargetDirectory refuses unsafe paths before the CLI lock.
func ValidateNodeSessionTargetDirectory(dir string) error {
	if e := refusePostgresSessionPortable(dir); e != nil {
		return e
	}
	return checkSessionPath(dir, true)
}

// MigrateNodeSession performs a full offline dry run to a private staging DB.
// Caller MUST hold the same exclusive DATA_DIR lock as the server for both
// preflight and apply. Apply requires matching plan digest and explicit
// source-stopped confirmation; never starts or reconnects a client.
func MigrateNodeSession(ctx context.Context, o NodeSessionMigrationOptions) (NodeSessionMigrationReport, error) {
	var r NodeSessionMigrationReport
	if e := refusePostgresSessionPortable(o.DataDir); e != nil {
		return r, e
	}
	if ctx == nil || ctx.Err() != nil || !filepath.IsAbs(o.DataDir) || filepath.Clean(o.DataDir) != o.DataDir {
		return r, sessionErr("explicit offline target directory")
	}
	if o.ExpectedPlan != "" && (!migrationDigest.MatchString(o.ExpectedPlan) || !o.ConfirmSourceStopped) {
		return r, sessionErr("apply requires approved digest and source stopped")
	}
	if o.ExpectedPlan == "" && o.ConfirmSourceStopped {
		return r, sessionErr("source confirmation only with apply")
	}
	key, e := sessionReadProtected(o.KeyFile, 32)
	if e != nil {
		return r, e
	}
	defer clear(key)
	raw, e := sessionReadProtected(o.EnvelopeFile, nodeSessionMaxEnvelope)
	if e != nil {
		return r, e
	}
	defer clear(raw)
	env, e := openSessionEnvelope(raw, key)
	if e != nil {
		return r, e
	}
	counts, cache, e := validateSessionAudit(env)
	if e != nil {
		return r, e
	}
	dest, e := sessionTarget(ctx, o.DataDir, env)
	if e != nil {
		return r, e
	}
	// Bind ciphertext and exact target installation path to the plan.
	h := sha256.New()
	h.Write([]byte(nodeSessionFormat))
	h.Write([]byte{0})
	h.Write(raw)
	h.Write([]byte{0})
	h.Write([]byte(dest))
	plan := hex.EncodeToString(h.Sum(nil))
	r = NodeSessionMigrationReport{Format: nodeSessionFormat, SourceProvider: env.SourceProvider, Converter: nodeSessionConverter, PlanSHA256: plan, Counts: counts, CacheDiscarded: cache}
	if o.ExpectedPlan != "" && o.ExpectedPlan != plan {
		return r, sessionErr("preflight digest changed")
	}
	stage, e := createPrivateNodeSessionStage(o.DataDir)
	if e != nil {
		return r, sessionErr("private staging unavailable")
	}
	defer os.RemoveAll(stage)
	if e = checkSessionPath(stage, true); e != nil {
		return r, e
	}
	if e = writeNativeSession(ctx, filepath.Join(stage, "auth.db"), env.Snapshot, counts); e != nil {
		return r, e
	}
	if o.ExpectedPlan == "" {
		return r, nil
	}
	if _, e = sessionTarget(ctx, o.DataDir, env); e != nil {
		return r, e
	}
	parent := filepath.Dir(dest)
	if e = CreatePrivateBackupDirectory(parent); e != nil && !os.IsExist(e) {
		return r, sessionErr("session directory create")
	}
	if e = checkSessionPath(parent, true); e != nil {
		return r, e
	}
	if _, e = os.Lstat(dest); !os.IsNotExist(e) {
		return r, sessionErr("target session already exists")
	}
	// Rename only our unique stage after validation, no partial target writes.
	// The application DATA_DIR lock excludes all Connect processes.
	if e = renameSessionNoReplace(stage, dest); e != nil {
		return r, sessionErr("atomic target publication failed")
	}
	r.Applied = true
	return r, nil
}
