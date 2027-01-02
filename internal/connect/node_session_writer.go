package connect

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"os"
	"strconv"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/libsignal/ecc"
	"go.mau.fi/libsignal/groups/ratchet"
	groupRecord "go.mau.fi/libsignal/groups/state/record"
	"go.mau.fi/libsignal/serialize"
	signalRecord "go.mau.fi/libsignal/state/record"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waAdv"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/util/keys"
	"google.golang.org/protobuf/proto"
)

func nonzero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return true
		}
	}
	return false
}
func pub32(b []byte) ([32]byte, bool) {
	var v [32]byte
	if len(b) == 33 && b[0] == ecc.DjbType {
		b = b[1:]
	}
	if len(b) != 32 || !nonzero(b) {
		return v, false
	}
	copy(v[:], b)
	return v, true
}
func nativeKeyPair(p sessionKeyPair) (*keys.KeyPair, error) {
	pub, ok := pub32(p.PubKey)
	if !ok || len(p.PrivKey) != 32 || !nonzero(p.PrivKey) {
		return nil, sessionErr("key pair length")
	}
	var priv [32]byte
	copy(priv[:], p.PrivKey)
	kp := keys.NewKeyPairFromPrivateKey(priv)
	clear(priv[:])
	if *kp.Pub != pub {
		return nil, sessionErr("key pair public/private mismatch")
	}
	return kp, nil
}
func verifySessionSig(pub [32]byte, msg, sig []byte) bool {
	if len(sig) != 64 {
		return false
	}
	var s [64]byte
	copy(s[:], sig)
	return ecc.VerifySignature(ecc.NewDjbECPublicKey(pub), msg, s)
}
func validSessionText(s string, n int) bool {
	return len(s) <= n && len(s) == len(bytes.ReplaceAll([]byte(s), []byte{0}, nil))
}
func sessionDeviceFromSnapshot(c *sqlstore.Container, s sessionDevice) (*waStore.Device, error) {
	if s.RegistrationID == 0 || s.SignedPreKey.KeyID >= 1<<24 || len(s.AdvSecretKey) != 32 || !nonzero(s.AdvSecretKey) || s.Account == nil || (s.Initialized != nil && !*s.Initialized) {
		return nil, sessionErr("paired device material incomplete")
	}
	pn, e := strictSessionJID(s.MeJID, true, false)
	if e != nil || pn.Server != types.DefaultUserServer {
		return nil, sessionErr("linked PN JID required")
	}
	lid := types.EmptyJID
	if s.MeLID != "" {
		lid, e = strictSessionJID(s.MeLID, true, false)
		if e != nil || lid.Server != types.HiddenUserServer || lid.Device != pn.Device {
			return nil, sessionErr("paired LID mismatch")
		}
	}
	noise, e := nativeKeyPair(s.NoiseKey)
	if e != nil {
		return nil, e
	}
	identity, e := nativeKeyPair(s.IdentityKey)
	if e != nil {
		return nil, e
	}
	spk, e := nativeKeyPair(s.SignedPreKey.KeyPair)
	if e != nil {
		return nil, e
	}
	msg := append([]byte{ecc.DjbType}, spk.Pub[:]...)
	if !verifySessionSig(*identity.Pub, msg, s.SignedPreKey.Signature) {
		return nil, sessionErr("invalid signed prekey signature")
	}
	if len(s.Account.Details) == 0 || len(s.Account.Details) > 4096 {
		return nil, sessionErr("signed device identity incomplete")
	}
	var details waAdv.ADVDeviceIdentity
	if proto.Unmarshal(s.Account.Details, &details) != nil || details.GetDeviceType() != waAdv.ADVEncryptionType_E2EE || details.GetAccountType() != waAdv.ADVEncryptionType_E2EE || details.RawID == nil || details.KeyIndex == nil || details.Timestamp == nil {
		return nil, sessionErr("unsupported signed device identity")
	}
	accountKey, ok := pub32(s.Account.AccountSignatureKey)
	if !ok {
		return nil, sessionErr("account signature key")
	}
	accountMsg := bytes.Join([][]byte{whatsmeow.AdvAccountSignaturePrefix, s.Account.Details, identity.Pub[:]}, nil)
	if !verifySessionSig(accountKey, accountMsg, s.Account.AccountSignature) {
		return nil, sessionErr("account signature invalid")
	}
	deviceMsg := bytes.Join([][]byte{whatsmeow.AdvDeviceSignaturePrefix, s.Account.Details, identity.Pub[:], accountKey[:]}, nil)
	if !verifySessionSig(*identity.Pub, deviceMsg, s.Account.DeviceSignature) {
		return nil, sessionErr("device signature invalid")
	}
	if !validSessionText(s.Platform, 128) || !validSessionText(s.BusinessName, 512) || !validSessionText(s.PushName, 512) {
		return nil, sessionErr("device metadata invalid")
	}
	fb := uuid.Nil
	if s.FacebookUUID != "" {
		fb, e = uuid.Parse(s.FacebookUUID)
		if e != nil {
			return nil, sessionErr("device UUID invalid")
		}
	}
	// NewDevice creates random in-memory material only; replace it completely
	// with the validated paired material prior to Save. Never pair/reconnect.
	d := c.NewDevice()
	d.ID = &pn
	d.LID = lid
	d.RegistrationID = s.RegistrationID
	d.NoiseKey = noise
	d.IdentityKey = identity
	var sig [64]byte
	copy(sig[:], s.SignedPreKey.Signature)
	d.SignedPreKey = &keys.PreKey{KeyPair: *spk, KeyID: s.SignedPreKey.KeyID, Signature: &sig}
	d.AdvSecretKey = bytes.Clone(s.AdvSecretKey)
	d.Account = &waAdv.ADVSignedDeviceIdentity{Details: bytes.Clone(s.Account.Details), AccountSignatureKey: accountKey[:], AccountSignature: bytes.Clone(s.Account.AccountSignature), DeviceSignature: bytes.Clone(s.Account.DeviceSignature)}
	d.Platform = s.Platform
	d.BusinessName = s.BusinessName
	d.PushName = s.PushName
	d.FacebookUUID = fb
	return d, nil
}
func typedSignalKey(b []byte) bool { return len(b) == 33 && b[0] == ecc.DjbType && nonzero(b[1:]) }
func validateSignalChain(c *signalRecord.ChainStructure, sender bool) bool {
	if c == nil || !typedSignalKey(c.SenderRatchetKeyPublic) || c.ChainKey == nil || len(c.ChainKey.Key) != 32 || !nonzero(c.ChainKey.Key) || len(c.MessageKeys) > 2000 {
		return false
	}
	if sender || len(c.SenderRatchetKeyPrivate) != 0 {
		if _, e := nativeKeyPair(sessionKeyPair{PubKey: c.SenderRatchetKeyPublic, PrivKey: c.SenderRatchetKeyPrivate}); e != nil {
			return false
		}
	}
	seen := map[uint32]bool{}
	for _, m := range c.MessageKeys {
		if m == nil || len(m.CipherKey) != 32 || len(m.MacKey) != 32 || len(m.IV) != 16 || seen[m.Index] {
			return false
		}
		seen[m.Index] = true
	}
	return true
}
func safeSessionRecord(raw []byte, local, remote [32]byte, registration uint32) (out []byte, err error) {
	defer func() {
		if recover() != nil {
			out = nil
			err = sessionErr("Signal session deserialize")
		}
	}()
	if len(raw) == 0 || len(raw) > 4<<20 {
		return nil, sessionErr("Signal session size")
	}
	var s signalRecord.SessionStructure
	if e := sessionStrictJSON(raw, &s); e != nil {
		return nil, e
	}
	if s.SessionState == nil || len(s.PreviousStates) > 40 {
		return nil, sessionErr("Signal session state")
	}
	states := append([]*signalRecord.StateStructure{s.SessionState}, s.PreviousStates...)
	for _, v := range states {
		if v == nil || v.SessionVersion != 3 || v.LocalRegistrationID != registration || v.RemoteRegistrationID == 0 || !typedSignalKey(v.LocalIdentityPublic) || !typedSignalKey(v.RemoteIdentityPublic) || !typedSignalKey(v.SenderBaseKey) || len(v.RootKey) != 32 || !nonzero(v.RootKey) || v.PendingKeyExchange != nil || len(v.ReceiverChains) > 5 || !validateSignalChain(v.SenderChain, true) {
			return nil, sessionErr("Signal ratchet incompatible")
		}
		lp, _ := pub32(v.LocalIdentityPublic)
		rp, _ := pub32(v.RemoteIdentityPublic)
		if lp != local || rp != remote {
			return nil, sessionErr("Signal identity mismatch")
		}
		for _, chain := range v.ReceiverChains {
			if !validateSignalChain(chain, false) {
				return nil, sessionErr("Signal receiver chain incompatible")
			}
		}
		if v.PendingPreKey != nil && (!typedSignalKey(v.PendingPreKey.BaseKey) || v.PendingPreKey.SignedPreKeyID >= 1<<24) {
			return nil, sessionErr("Signal pending prekey incompatible")
		}
	}
	// Actual target serializer/constructor, not just JSON field names.
	ser := serialize.NewJSONSerializer()
	if _, e := signalRecord.NewSessionFromStructure(&s, ser.Session, ser.State); e != nil {
		return nil, sessionErr("Signal session decode")
	}
	return raw, nil
}
func safeSenderRecord(raw []byte) (out []byte, err error) {
	defer func() {
		if recover() != nil {
			out = nil
			err = sessionErr("sender-key deserialize")
		}
	}()
	if len(raw) == 0 || len(raw) > 4<<20 {
		return nil, sessionErr("sender-key size")
	}
	var r groupRecord.SenderKeyStructure
	if e := sessionStrictJSON(raw, &r); e != nil {
		return nil, e
	}
	if len(r.SenderKeyStates) == 0 || len(r.SenderKeyStates) > 5 {
		return nil, sessionErr("sender-key states")
	}
	ids := map[uint32]bool{}
	for _, s := range r.SenderKeyStates {
		if s == nil || ids[s.KeyID] || s.SenderChainKey == nil || len(s.SenderChainKey.ChainKey) != 32 || !nonzero(s.SenderChainKey.ChainKey) || !typedSignalKey(s.SigningKeyPublic) || len(s.Keys) > 2000 {
			return nil, sessionErr("sender-key state invalid")
		}
		ids[s.KeyID] = true
		if len(s.SigningKeyPrivate) != 0 {
			if _, e := nativeKeyPair(sessionKeyPair{PubKey: s.SigningKeyPublic, PrivKey: s.SigningKeyPrivate}); e != nil {
				return nil, e
			}
		}
		cached := map[uint32]bool{}
		for _, k := range s.Keys {
			if k == nil || cached[k.Iteration] || len(k.Seed) != 32 || !nonzero(k.Seed) {
				return nil, sessionErr("sender message key invalid")
			}
			cached[k.Iteration] = true
			// 0.1.1 writer omits IV/CipherKey; v0.2.3 does NOT derive them on
			// load. Reconstruct only from the exact source seed via native KDF.
			derived, e := ratchet.NewSenderMessageKey(k.Iteration, k.Seed)
			if e != nil {
				return nil, sessionErr("sender message key derivation")
			}
			if (len(k.IV) != 0 && !bytes.Equal(k.IV, derived.Iv())) || (len(k.CipherKey) != 0 && !bytes.Equal(k.CipherKey, derived.CipherKey())) {
				return nil, sessionErr("sender message key mismatch")
			}
			k.IV = derived.Iv()
			k.CipherKey = derived.CipherKey()
		}
	}
	ser := serialize.NewJSONSerializer()
	if _, e := groupRecord.NewSenderKeyFromStruct(&r, ser.SenderKeyRecord, ser.SenderKeyState); e != nil {
		return nil, sessionErr("sender-key decode")
	}
	out, e := json.Marshal(r)
	if e != nil {
		return nil, sessionErr("sender-key encode")
	}
	return out, nil
}

func writeNativeSession(ctx context.Context, path string, s nodeSessionSnapshot, counts map[string]int) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return sessionErr("private session file")
	}
	if e = f.Close(); e != nil {
		return sessionErr("private session close")
	}
	if e = checkSessionPath(path, false); e != nil {
		return e
	}
	db, e := sql.Open("sqlite3", sessionSQLite(path, false))
	if e != nil {
		return sessionErr("native session database")
	}
	db.SetMaxOpenConns(1)
	container := sqlstore.NewWithDB(db, "sqlite3", nil)
	defer container.Close()
	if e = container.Upgrade(ctx); e != nil {
		return sessionErr("native session schema")
	}
	dev, e := sessionDeviceFromSnapshot(container, s.Device)
	if e != nil {
		return e
	}
	if e = dev.Save(ctx); e != nil {
		return sessionErr("persist paired device")
	}
	dev, e = container.GetDevice(ctx, *dev.ID)
	if e != nil || dev == nil || !dev.Initialized {
		return sessionErr("paired device reload")
	}
	seen := map[string]bool{}
	unique := func(key string) bool {
		if seen[key] {
			return false
		}
		seen[key] = true
		return true
	}
	for _, x := range s.PreKeys {
		if x.KeyID >= 1<<24 || !unique("p:"+strconv.FormatUint(uint64(x.KeyID), 10)) {
			return sessionErr("duplicate/invalid prekey")
		}
		key, e := nativeKeyPair(x.KeyPair)
		if e != nil {
			return e
		}
		// Public PreKeyStore cannot insert arbitrary exact key IDs. The pinned
		// native SQLite schema requires the original private key and uploaded bit.
		if _, e = db.ExecContext(ctx, "INSERT INTO whatsmeow_pre_keys(jid,key_id,key,uploaded) VALUES(?,?,?,?)", dev.ID.String(), x.KeyID, key.Priv[:], x.Uploaded); e != nil {
			return sessionErr("persist prekey")
		}
	}
	identityMap := map[string][32]byte{}
	for _, x := range s.Identities {
		if sessionAddress(x.Addr) != nil || !unique("i:"+x.Addr) {
			return sessionErr("duplicate/ambiguous Signal identity")
		}
		key, ok := pub32(x.IdentityKey)
		if !ok {
			return sessionErr("Signal identity length")
		}
		identityMap[x.Addr] = key
		if e = dev.Identities.PutIdentity(ctx, x.Addr, key); e != nil {
			return sessionErr("persist Signal identity")
		}
	}
	for _, x := range s.Sessions {
		if sessionAddress(x.Addr) != nil || !unique("s:"+x.Addr) {
			return sessionErr("duplicate/ambiguous Signal session")
		}
		remote, ok := identityMap[x.Addr]
		if !ok {
			return sessionErr("Signal session lacks verified identity")
		}
		valid, e := safeSessionRecord(x.Session, *dev.IdentityKey.Pub, remote, dev.RegistrationID)
		if e != nil {
			return e
		}
		if e = dev.Sessions.PutSession(ctx, x.Addr, valid); e != nil {
			return sessionErr("persist Signal session")
		}
	}
	for _, x := range s.SenderKeys {
		group, e := strictSessionJID(x.GroupID, false, true)
		if e != nil || group.Server != types.GroupServer || sessionAddress(x.SenderAddr) != nil || !unique("k:"+x.GroupID+"|"+x.SenderAddr) {
			return sessionErr("duplicate/ambiguous sender key")
		}
		valid, e := safeSenderRecord(x.Record)
		if e != nil {
			return e
		}
		if e = dev.SenderKeys.PutSenderKey(ctx, x.GroupID, x.SenderAddr, valid); e != nil {
			return sessionErr("persist sender key")
		}
	}
	for _, x := range s.AppStateSyncKeys {
		if len(x.KeyID) == 0 || len(x.KeyID) > 64 || len(x.KeyData) != 32 || !nonzero(x.KeyData) || len(x.Fingerprint) > 4096 || x.Timestamp < 0 || !unique("a:"+string(x.KeyID)) {
			return sessionErr("invalid app-state key")
		}
		if e = dev.AppStateKeys.PutAppStateSyncKey(ctx, x.KeyID, waStore.AppStateSyncKey{Data: x.KeyData, Fingerprint: x.Fingerprint, Timestamp: x.Timestamp}); e != nil {
			return sessionErr("persist app-state key")
		}
	}
	versions := map[string]uint64{}
	for _, x := range s.AppStateVersions {
		if !sessionCollection.MatchString(x.Collection) || x.Version == 0 || x.Version > math.MaxInt64 || len(x.Hash) != 128 || !unique("v:"+x.Collection) {
			return sessionErr("invalid app-state version")
		}
		versions[x.Collection] = x.Version
		var hash [128]byte
		copy(hash[:], x.Hash)
		if e = dev.AppState.PutAppStateVersion(ctx, x.Collection, x.Version, hash); e != nil {
			return sessionErr("persist app-state version")
		}
	}
	for _, x := range s.AppStateMutationMACs {
		if x.Version == 0 || x.Version > versions[x.Collection] || len(x.IndexMAC) != 32 || len(x.ValueMAC) != 32 || !unique("m:"+x.Collection+":"+strconv.FormatUint(x.Version, 10)+":"+string(x.IndexMAC)) {
			return sessionErr("invalid app-state MAC")
		}
		// Preserve the specific source version; never collapse every MAC into
		// the highest collection version as the upstream sample does.
		if e = dev.AppState.PutAppStateMutationMACs(ctx, x.Collection, x.Version, []waStore.AppStateMutationMAC{{IndexMAC: x.IndexMAC, ValueMAC: x.ValueMAC}}); e != nil {
			return sessionErr("persist app-state MAC")
		}
	}
	for _, x := range s.Contacts {
		j, e := strictSessionJID(x.JID, false, false)
		if e != nil || !unique("c:"+x.JID) || !validSessionText(x.FirstName, 512) || !validSessionText(x.FullName, 512) || !validSessionText(x.PushName, 512) || !validSessionText(x.BusinessName, 512) {
			return sessionErr("invalid contact")
		}
		// The SDK setters intentionally omit empty-name-only rows; this schema
		// insert preserves exact rows and names from the validated snapshot.
		if _, e = db.ExecContext(ctx, "INSERT INTO whatsmeow_contacts(our_jid,their_jid,first_name,full_name,push_name,business_name) VALUES(?,?,?,?,?,?)", dev.ID.String(), j.String(), x.FirstName, x.FullName, x.PushName, x.BusinessName); e != nil {
			return sessionErr("persist contact")
		}
	}
	for _, x := range s.PrivacyTokens {
		j, e := strictSessionJID(x.UserJID, false, false)
		if e != nil || !unique("t:"+x.UserJID) || len(x.Token) == 0 || len(x.Token) > 4096 || x.TimestampS <= 0 || x.TimestampS > 253402300799 {
			return sessionErr("invalid privacy token")
		}
		token := waStore.PrivacyToken{User: j, Token: x.Token, Timestamp: time.Unix(x.TimestampS, 0)}
		if x.SenderTimestampS != nil {
			if *x.SenderTimestampS <= 0 || *x.SenderTimestampS > 253402300799 {
				return sessionErr("invalid privacy sender timestamp")
			}
			token.SenderTimestamp = time.Unix(*x.SenderTimestampS, 0)
		}
		if e = dev.PrivacyTokens.PutPrivacyTokens(ctx, token); e != nil {
			return sessionErr("persist privacy token")
		}
	}
	if len(s.NCTSalt) > 0 {
		if len(s.NCTSalt) != 32 || !nonzero(s.NCTSalt) {
			return sessionErr("invalid NCT salt")
		}
		if e = dev.NCTSalt.PutNCTSalt(ctx, s.NCTSalt); e != nil {
			return sessionErr("persist NCT salt")
		}
	}
	for _, x := range s.MessageSecrets {
		chat, e := strictSessionJID(x.ChatJID, false, true)
		sender, se := strictSessionJID(x.SenderJID, false, false)
		if e != nil || se != nil || !validSessionText(x.MessageID, 256) || x.MessageID == "" || len(x.Key) != 32 || !unique("q:"+x.ChatJID+"|"+x.SenderJID+"|"+x.MessageID) {
			return sessionErr("ambiguous message secret")
		}
		if e = dev.MsgSecrets.PutMessageSecret(ctx, chat, sender, x.MessageID, x.Key); e != nil {
			return sessionErr("persist message secret")
		}
	}
	selfMap := dev.LID.IsEmpty()
	for _, x := range s.LIDMappings {
		lid, e := strictSessionJID(x.LID, false, false)
		pn, pe := strictSessionJID(x.PN, false, false)
		if e != nil || pe != nil || lid.Server != types.HiddenUserServer || pn.Server != types.DefaultUserServer || !unique("l:"+x.LID) || !unique("n:"+x.PN) {
			return sessionErr("duplicate/ambiguous LID mapping")
		}
		if pn == dev.ID.ToNonAD() || lid == dev.LID.ToNonAD() {
			if pn != dev.ID.ToNonAD() || lid != dev.LID.ToNonAD() {
				return sessionErr("own LID mapping mismatch")
			}
			selfMap = true
		}
		if e = dev.LIDs.PutLIDMapping(ctx, lid, pn); e != nil {
			return sessionErr("persist LID mapping")
		}
	}
	if !selfMap {
		return sessionErr("missing own verified LID mapping")
	}
	// Verify every represented domain, intact SQLite integrity and actual
	// sqlstore device reload before publishing the staged directory.
	tables := map[string]string{"identity": "whatsmeow_device", "preKeys": "whatsmeow_pre_keys", "signalIdentities": "whatsmeow_identity_keys", "sessions": "whatsmeow_sessions", "senderKeys": "whatsmeow_sender_keys", "appStateSyncKeys": "whatsmeow_app_state_sync_keys", "appStateVersions": "whatsmeow_app_state_version", "appStateMutationMacs": "whatsmeow_app_state_mutation_macs", "contacts": "whatsmeow_contacts", "privacyTokens": "whatsmeow_privacy_tokens", "messageSecrets": "whatsmeow_message_secrets", "lidMappings": "whatsmeow_lid_map"}
	for domain, table := range tables {
		var count int
		if e = db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); e != nil || count != counts[domain] {
			return sessionErr("native DB inventory mismatch")
		}
	}
	var integrity string
	if e = db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); e != nil || integrity != "ok" {
		return sessionErr("native DB integrity")
	}
	if e = container.Close(); e != nil {
		return sessionErr("native DB close")
	}
	// No WAL/journal dependency: SQLite uses DELETE mode in private stage.
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e = os.Lstat(path + suffix); !os.IsNotExist(e) {
			return sessionErr("unexpected native DB sidecar")
		}
	}
	f, e = os.OpenFile(path, os.O_RDWR, 0)
	if e != nil {
		return sessionErr("native DB sync")
	}
	defer f.Close()
	if e = f.Sync(); e != nil {
		return sessionErr("native DB sync")
	}
	return nil
}
