package connect

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.mau.fi/libsignal/ecc"
	"go.mau.fi/libsignal/groups/ratchet"
	groupRecord "go.mau.fi/libsignal/groups/state/record"
	"go.mau.fi/libsignal/keys/chain"
	signalRecord "go.mau.fi/libsignal/state/record"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/util/keys"
	"google.golang.org/protobuf/proto"
)

func syntheticSessionEnvelope(t *testing.T) sessionEnvelope {
	t.Helper()
	identity, noise, remote, account, ratchetKey := keys.NewKeyPair(), keys.NewKeyPair(), keys.NewKeyPair(), keys.NewKeyPair(), keys.NewKeyPair()
	spk := identity.CreateSignedPreKey(7)
	pair := func(k *keys.KeyPair) sessionKeyPair { return sessionKeyPair{PubKey: k.Pub[:], PrivKey: k.Priv[:]} }
	typed := func(k *keys.KeyPair) []byte { return append([]byte{ecc.DjbType}, k.Pub[:]...) }
	details, e := proto.Marshal(&waAdv.ADVDeviceIdentity{RawID: proto.Uint32(42), Timestamp: proto.Uint64(1700000000), KeyIndex: proto.Uint32(1)})
	if e != nil {
		t.Fatal(e)
	}
	accountSig := ecc.CalculateSignature(ecc.NewDjbECPrivateKey(*account.Priv), bytes.Join([][]byte{whatsmeow.AdvAccountSignaturePrefix, details, identity.Pub[:]}, nil))
	deviceSig := ecc.CalculateSignature(ecc.NewDjbECPrivateKey(*identity.Priv), bytes.Join([][]byte{whatsmeow.AdvDeviceSignaturePrefix, details, identity.Pub[:], account.Pub[:]}, nil))
	sigstate := signalRecord.SessionStructure{SessionState: &signalRecord.StateStructure{LocalIdentityPublic: typed(identity), LocalRegistrationID: 123, RemoteIdentityPublic: typed(remote), RemoteRegistrationID: 456, SenderBaseKey: typed(ratchetKey), RootKey: bytes.Repeat([]byte{9}, 32), SenderChain: &signalRecord.ChainStructure{SenderRatchetKeyPublic: typed(ratchetKey), SenderRatchetKeyPrivate: ratchetKey.Priv[:], ChainKey: &chain.KeyStructure{Key: bytes.Repeat([]byte{8}, 32), Index: 11}}, SessionVersion: 3}}
	session, e := json.Marshal(sigstate)
	if e != nil {
		t.Fatal(e)
	}
	sender := groupRecord.SenderKeyStructure{SenderKeyStates: []*groupRecord.SenderKeyStateStructure{{KeyID: 17, SigningKeyPublic: typed(remote), SenderChainKey: &ratchet.SenderChainKeyStructure{Iteration: 8, ChainKey: bytes.Repeat([]byte{3}, 32)}, Keys: []*ratchet.SenderMessageKeyStructure{{Iteration: 7, Seed: bytes.Repeat([]byte{4}, 32)}}}}}
	senderJSON, e := json.Marshal(sender)
	if e != nil {
		t.Fatal(e)
	}
	pkey := keys.NewKeyPair()
	senderTS := int64(1700000000)
	snap := nodeSessionSnapshot{
		Device:               sessionDevice{NoiseKey: pair(noise), IdentityKey: pair(identity), SignedPreKey: sessionSignedPreKey{KeyID: 7, KeyPair: pair(&spk.KeyPair), Signature: spk.Signature[:]}, RegistrationID: 123, AdvSecretKey: bytes.Repeat([]byte{1}, 32), Account: &sessionAccount{Details: details, AccountSignatureKey: account.Pub[:], AccountSignature: accountSig[:], DeviceSignature: deviceSig[:]}, MeJID: "550000000001:3@s.whatsapp.net", MeLID: "123000000001:3@lid", Platform: "fixture", PushName: "fixture"},
		PreKeys:              []sessionPreKey{{KeyID: 8, KeyPair: pair(pkey), Uploaded: true}},
		Identities:           []sessionIdentity{{Addr: "550000000002:1", IdentityKey: remote.Pub[:]}},
		Sessions:             []sessionRecord{{Addr: "550000000002:1", Session: session}},
		SenderKeys:           []sessionSenderKey{{GroupID: "120000000001@g.us", SenderAddr: "550000000002:1", Record: senderJSON}},
		AppStateSyncKeys:     []sessionAppKey{{KeyID: []byte{1, 2}, KeyData: bytes.Repeat([]byte{2}, 32), Timestamp: 1700000000000, Fingerprint: []byte{8, 1}}},
		AppStateVersions:     []sessionAppVersion{{Collection: "regular", Version: 3, Hash: bytes.Repeat([]byte{1}, 128)}},
		AppStateMutationMACs: []sessionAppMAC{{Collection: "regular", Version: 2, IndexMAC: bytes.Repeat([]byte{3}, 32), ValueMAC: bytes.Repeat([]byte{4}, 32)}, {Collection: "regular", Version: 3, IndexMAC: bytes.Repeat([]byte{5}, 32), ValueMAC: bytes.Repeat([]byte{6}, 32)}},
		Contacts:             []sessionContact{{JID: "550000000002@s.whatsapp.net", FullName: "Synthetic Contact", PushName: "Fixture"}},
		PrivacyTokens:        []sessionPrivacy{{UserJID: "550000000002@s.whatsapp.net", Token: []byte{1, 2, 3}, TimestampS: 1700000001, SenderTimestampS: &senderTS}},
		MessageSecrets:       []sessionMessageSecret{{ChatJID: "120000000001@g.us", SenderJID: "550000000002@s.whatsapp.net", MessageID: "SYNTHETIC-ID", Key: bytes.Repeat([]byte{7}, 32)}},
		LIDMappings:          []sessionLIDMap{{LID: "123000000001@lid", PN: "550000000001@s.whatsapp.net"}},
		NCTSalt:              bytes.Repeat([]byte{8}, 32),
	}
	counts := sessionCounts(snap)
	counts["deviceLists"] = 1
	return sessionEnvelope{Format: nodeSessionFormat, Converter: nodeSessionConverter, SourceProvider: "WHATSAPP-ZAPO", SourceInstanceID: "fixture-session", SourceBackupSHA256: strings.Repeat("a", 64), SourceStopped: true, Audit: sessionAudit{Complete: true, Counts: counts, Losses: []sessionLoss{{Domain: "deviceLists", Severity: "drop", Count: 1}}}, Snapshot: snap}
}
func fixtureSessionInput(t *testing.T, root string, env sessionEnvelope) NodeSessionMigrationOptions {
	t.Helper()
	in := filepath.Join(root, "handoff")
	if e := CreatePrivateBackupDirectory(in); e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(env)
	if e != nil {
		t.Fatal(e)
	}
	key := make([]byte, 32)
	if _, e = rand.Read(key); e != nil {
		t.Fatal(e)
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, gcm.NonceSize())
	rand.Read(nonce)
	encrypted := append([]byte(nodeSessionEnvelopeMagic), nonce...)
	encrypted = append(encrypted, gcm.Seal(nil, nonce, raw, []byte(nodeSessionEnvelopeMagic))...)
	clear(raw)
	// The Windows runner temp ACL is not private. The two explicitly
	// protected directories above exercise real importer ACL checks, rather
	// than bypassing them for the fixture.
	ep, kp := filepath.Join(in, "session.enc"), filepath.Join(in, "session.key")
	if e = os.WriteFile(ep, encrypted, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(kp, key, 0600); e != nil {
		t.Fatal(e)
	}
	clear(key)
	target := filepath.Join(root, "target")
	if e = CreatePrivateBackupDirectory(target); e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(target)
	if e != nil {
		t.Fatal(e)
	}
	i := Instance{ID: env.SourceInstanceID, Name: "fixture", Integration: "WHATSAPP-WHATSMEOW", Number: "550000000001", TokenHash: digest("synthetic-api-token"), Created: nowISO()}
	if e = s.Insert(i, "synthetic-api-token", Object{}, Webhook{}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("INSERT INTO node_migration_instances(instance_id,source_provider,source_state) VALUES(?,?,?)", i.ID, env.SourceProvider, "close"); e != nil {
		t.Fatal(e)
	}
	if e = s.Identity(i.ID, "550000000001@s.whatsapp.net", "fixture"); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	return NodeSessionMigrationOptions{DataDir: target, EnvelopeFile: ep, KeyFile: kp}
}
func assertSessionImported(t *testing.T, o NodeSessionMigrationOptions, env sessionEnvelope) {
	t.Helper()
	path := filepath.Join(o.DataDir, "sessions", env.SourceInstanceID, "auth.db")
	c, e := sqlstore.New(context.Background(), "sqlite3", sessionSQLite(path, true), nil)
	if e != nil {
		t.Fatal("native reopen", e)
	}
	defer c.Close()
	d, e := c.GetFirstDevice(context.Background())
	if e != nil || d.ID == nil || d.ID.String() != env.Snapshot.Device.MeJID || d.LID.String() != env.Snapshot.Device.MeLID || !d.Initialized {
		t.Fatal("paired device identity unavailable")
	}
	b, e := d.Sessions.GetSession(context.Background(), env.Snapshot.Sessions[0].Addr)
	if e != nil || !bytes.Equal(b, env.Snapshot.Sessions[0].Session) {
		t.Fatal("signal session mismatch")
	}
	b, e = d.SenderKeys.GetSenderKey(context.Background(), env.Snapshot.SenderKeys[0].GroupID, env.Snapshot.SenderKeys[0].SenderAddr)
	if e != nil {
		t.Fatal(e)
	}
	var key groupRecord.SenderKeyStructure
	if e = json.Unmarshal(b, &key); e != nil || len(key.SenderKeyStates[0].Keys[0].IV) != 16 || len(key.SenderKeyStates[0].Keys[0].CipherKey) != 32 {
		t.Fatal("cached group message keys incomplete")
	}
	p, e := d.PreKeys.GetPreKey(context.Background(), 8)
	if e != nil || p == nil || p.KeyID != 8 {
		t.Fatal("prekey mismatch")
	}
	v, _, e := d.AppState.GetAppStateVersion(context.Background(), "regular")
	if e != nil || v != 3 {
		t.Fatal("app-state version")
	}
	salt, e := d.NCTSalt.GetNCTSalt(context.Background())
	if e != nil || !bytes.Equal(salt, env.Snapshot.NCTSalt) {
		t.Fatal("NCT salt mismatch")
	}
}
func TestNodeSessionMigrationOfflinePreflightAndApply(t *testing.T) {
	env := syntheticSessionEnvelope(t)
	o := fixtureSessionInput(t, t.TempDir(), env)
	ctx := context.Background()
	r, e := MigrateNodeSession(ctx, o)
	if e != nil || r.Applied || len(r.PlanSHA256) != 64 {
		t.Fatal("preflight", e)
	}
	if _, e = os.Stat(filepath.Join(o.DataDir, "sessions", env.SourceInstanceID)); !os.IsNotExist(e) {
		t.Fatal("preflight wrote target")
	}
	o.ConfirmSourceStopped = true
	o.ExpectedPlan = strings.Repeat("0", 64)
	if _, e = MigrateNodeSession(ctx, o); e == nil {
		t.Fatal("wrong digest accepted")
	}
	o.ExpectedPlan = r.PlanSHA256
	r, e = MigrateNodeSession(ctx, o)
	if e != nil || !r.Applied {
		t.Fatal("apply", e)
	}
	assertSessionImported(t, o, env)
	if _, e = MigrateNodeSession(ctx, o); e == nil {
		t.Fatal("existing session replaced")
	}
}
func TestNodeSessionRejectsIncompleteOrMismatchedFixture(t *testing.T) {
	for _, change := range []func(*sessionEnvelope){
		func(e *sessionEnvelope) { e.Audit.Counts["sessions"]++ },
		func(e *sessionEnvelope) { e.Audit.UnknownDomains = 1 },
		func(e *sessionEnvelope) { e.SourceProvider = "WHATSAPP-BAILEYS" },
		func(e *sessionEnvelope) { e.Snapshot.Device.MeJID = "550000000009:3@s.whatsapp.net" },
		func(e *sessionEnvelope) { e.Snapshot.Device.SignedPreKey.Signature[0] ^= 1 },
		func(e *sessionEnvelope) { e.Snapshot.Sessions[0].Addr = "550000000099:1" },
		func(e *sessionEnvelope) { e.Snapshot.SenderKeys[0].Record = []byte("{}") },
		func(e *sessionEnvelope) { e.Snapshot.LIDMappings[0].PN = "550000000099@s.whatsapp.net" },
	} {
		env := syntheticSessionEnvelope(t)
		change(&env)
		o := fixtureSessionInput(t, t.TempDir(), env)
		if _, e := MigrateNodeSession(context.Background(), o); e == nil {
			t.Fatal("invalid state accepted")
		}
		if _, e := os.Stat(filepath.Join(o.DataDir, "sessions", env.SourceInstanceID)); !os.IsNotExist(e) {
			t.Fatal("partial target write")
		}
	}
}
func TestNodeSessionMigrationActualCLI(t *testing.T) {
	binary := os.Getenv("CONNECT_SESSION_MIGRATION_TEST_BINARY")
	if binary == "" {
		t.Skip("set path to separately built connect-api binary")
	}
	env := syntheticSessionEnvelope(t)
	o := fixtureSessionInput(t, t.TempDir(), env)
	run := func(extra ...string) (NodeSessionMigrationReport, error) {
		args := append([]string{"--migrate-node-session", "--envelope", o.EnvelopeFile, "--key-file", o.KeyFile}, extra...)
		cmd := exec.Command(binary, args...)
		cmd.Env = append(os.Environ(), "DATA_DIR="+o.DataDir, "AUTO_CONNECT=false")
		out, e := cmd.Output()
		if e != nil {
			return NodeSessionMigrationReport{}, e
		}
		if bytes.Contains(out, []byte(env.Snapshot.Device.MeJID)) || bytes.Contains(out, []byte(env.Snapshot.Device.NoiseKey.PrivKey)) {
			t.Fatal("CLI output secret")
		}
		var report NodeSessionMigrationReport
		e = json.Unmarshal(out, &report)
		return report, e
	}
	r, e := run()
	if e != nil || r.Applied {
		t.Fatal("actual CLI preflight", e)
	}
	r, e = run("--apply", r.PlanSHA256, "--confirm-source-stopped")
	if e != nil || !r.Applied {
		t.Fatal("actual CLI import", e)
	}
	assertSessionImported(t, o, env)
}
