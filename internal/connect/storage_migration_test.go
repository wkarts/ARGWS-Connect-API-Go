package connect

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func storageMigrationFixture(t *testing.T, dir string, o databaseOptions) {
	t.Helper()
	s, e := openStoreWithOptions(dir, o)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	token := "synthetic-token-portability"
	i := Instance{ID: "fixture-instance", Name: "fixture", Integration: "WHATSAPP-WHATSMEOW", TokenHash: digest(token), Created: nowISO()}
	if e = s.Insert(i, token, Object{}, Webhook{}); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"z", "a"} {
		if _, e = s.db.Exec("INSERT INTO messages(instance_id,id,remote_jid,ts,body) VALUES(?,?,?,?,?)", i.ID, id, "50000@s.whatsapp.net", int64(9007199254740993), "{\"fixture\":\"ação 🚀\"}"); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = s.db.Exec("INSERT INTO speech_jobs(id,instance_id,mode,status,idem,fingerprint,created,updated,body,audio) VALUES(?,?,?,?,?,?,?,?,?,?)", "completed-speech", i.ID, "transcription", "completed", "idem", "fingerprint", int64(42), int64(43), "{}", []byte{0, 255, 128}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("INSERT INTO diagnostic_events(ts,level,category,code,trace,call,instance,body) VALUES(?,?,?,?,?,?,?,?)", int64(99), "info", "fixture", "migration", "trace", "call", i.ID, "{}"); e != nil {
		t.Fatal(e)
	}
	media, e := graphNewMedia(i.ID, "fixture-media", "upload", "fixture.bin", "application/octet-stream", []byte{0, 1, 255, 128})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.graphMediaInsert(media); e != nil {
		t.Fatal(e)
	}
	tx, e := s.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	row := Object{"id": "history-id", "instanceId": i.ID, "sessionId": "my-remote", "remoteJid": "50000@s.whatsapp.net", "status": "paused", "awaitUser": true, "context": Object{"secret": "fixture-history"}, "updatedAt": "2026-01-02T00:00:00Z"}
	if e = writeNodeIntegrationRecord(s, tx, "IntegrationSession", row); e != nil {
		tx.Rollback()
		t.Fatal(e)
	}
	mediaRow := Object{"id": "history-media", "instanceId": i.ID, "messageId": "history-message", "fileName": "private-fixture.pdf", "type": "document", "mimetype": "application/pdf", "createdAt": "2026-01-01", "parentInstance": i.ID, "parentKeyId": "a", "parentRemoteJid": "50000@s.whatsapp.net"}
	if e = writeNodeIntegrationRecord(s, tx, "Media", mediaRow); e != nil {
		tx.Rollback()
		t.Fatal(e)
	}
	if e = writeNodeSpeechHistory(s, tx, speechNodeFixture(t, "history-speech", i.ID)); e != nil {
		tx.Rollback()
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	// Synthetic WhatsMeow SQLite schema, created offline by the actual factory.
	factory := WhatsMeowFactory(dir)
	engine, e := factory(i, func(Event) {})
	if e != nil {
		t.Fatal(e)
	}
	if e = engine.Close(); e != nil {
		t.Fatal(e)
	}
}

func TestStorageMigrationSQLiteRoundtrip(t *testing.T) {
	ctx := context.Background()
	src, dst := t.TempDir(), t.TempDir()
	storageMigrationFixture(t, src, databaseOptions{provider: "sqlite"})
	o := StorageMigrationOptions{SourceDir: src, TargetDir: dst, SourceProvider: "sqlite", TargetProvider: "sqlite"}
	plan, e := MigrateStorage(ctx, o)
	if e != nil {
		t.Fatal(e)
	}
	if plan.PlanSHA256 == "" || plan.Rows["instances"] != 1 || plan.Rows["messages"] != 2 || plan.Rows["graph_media"] != 1 || plan.Rows["integration_records"] != 2 || plan.SessionFiles == 0 || len(plan.Pending) != 0 {
		t.Fatalf("plan: %+v", plan)
	}
	if entries, e := os.ReadDir(dst); e != nil || len(entries) != 0 {
		t.Fatal("dry-run wrote target")
	}
	o.ExpectedPlan = plan.PlanSHA256
	result, e := MigrateStorage(ctx, o)
	if e != nil {
		t.Fatal(e)
	}
	if !result.Applied || !result.ActivationRequired || result.MetadataSHA256 != plan.MetadataSHA256 {
		t.Fatal("migration not confirmed")
	}
	if _, e = NewServer(dst, "synthetic-admin-key", "", nil, nil); e == nil {
		t.Fatal("unactivated target started")
	}
	if e = ActivateStorageMigration(ctx, dst, "sqlite", "", "", "invalid"); e == nil {
		t.Fatal("wrong activation plan accepted")
	}
	if e = ActivateStorageMigration(ctx, dst, "sqlite", "", "", plan.PlanSHA256); e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(dst)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if token, e := s.Token("fixture-instance"); e != nil || token != "synthetic-token-portability" {
		t.Fatal("encrypted token not preserved")
	}
	var first, second string
	rows, e := s.db.Query("SELECT id FROM messages ORDER BY ts DESC,rowid DESC")
	if e != nil {
		t.Fatal(e)
	}
	if !rows.Next() || rows.Scan(&first) != nil || !rows.Next() || rows.Scan(&second) != nil {
		rows.Close()
		t.Fatal("messages missing")
	}
	rows.Close()
	if first != "a" || second != "z" {
		t.Fatal("message insertion order changed")
	}
	var audio []byte
	if e = s.db.QueryRow("SELECT audio FROM speech_jobs WHERE id='completed-speech'").Scan(&audio); e != nil || len(audio) != 3 || audio[1] != 255 {
		t.Fatal("binary payload lost")
	}
	media, e := s.graphMediaGet("fixture-instance", "fixture-media")
	if e != nil || len(media.Data) != 4 || media.Data[2] != 255 {
		t.Fatal("Graph media binary lost")
	}
	history, e := s.integrationRecord("fixture-instance", historicalBotSessionRecord, "history-id")
	if e != nil || str(asObject(history["context"]), "secret") != "fixture-history" || !boolv(history, "historical") {
		t.Fatal("encrypted integration history lost")
	}
	archived, e := s.integrationRecord("fixture-instance", historicalMediaRecord, "history-media")
	if e != nil || str(archived, "fileName") != "private-fixture.pdf" || archived["bytesRecovered"] != false {
		t.Fatal("historical media metadata lost or falsely recovered")
	}
	assertStorageSpeechHistory(t, s)
	// Source is still intact and dry-run produces the original digest.
	after, e := MigrateStorage(ctx, StorageMigrationOptions{SourceDir: src, TargetDir: dst, SourceProvider: "sqlite", TargetProvider: "sqlite"})
	if e != nil || after.PlanSHA256 != plan.PlanSHA256 {
		t.Fatal("source changed")
	}
	if _, e = os.Stat(filepath.Join(dst, "sessions", "fixture-instance", "auth.db")); e != nil {
		t.Fatal("session missing")
	}
}

func TestStorageMigrationRefusesPendingAndUnknownSchema(t *testing.T) {
	ctx := context.Background()
	src, dst := t.TempDir(), t.TempDir()
	storageMigrationFixture(t, src, databaseOptions{provider: "sqlite"})
	s, e := OpenStore(src)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Queue(Target{URL: "https://fixture.invalid"}, []byte("{}")); e != nil {
		t.Fatal(e)
	}
	s.Close()
	o := StorageMigrationOptions{SourceDir: src, TargetDir: dst, SourceProvider: "sqlite", TargetProvider: "sqlite"}
	plan, e := MigrateStorage(ctx, o)
	if e != nil || plan.Pending["outbox"] != 1 {
		t.Fatal("pending work not exposed")
	}
	o.ExpectedPlan = plan.PlanSHA256
	if _, e = MigrateStorage(ctx, o); e == nil {
		t.Fatal("pending work migration accepted")
	}
	if entries, _ := os.ReadDir(dst); len(entries) != 0 {
		t.Fatal("target changed after pending refusal")
	}
	s, e = OpenStore(src)
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.db.Exec("CREATE TABLE unknown_future_schema(id INTEGER)")
	s.Close()
	if e != nil {
		t.Fatal(e)
	}
	o.ExpectedPlan = ""
	if _, e = MigrateStorage(ctx, o); e == nil {
		t.Fatal("unknown table silently skipped")
	}
	if _, _, e = StorageMigrationPaths(src, filepath.Join(src, "new")); e == nil {
		t.Fatal("nested target accepted")
	}
}

func TestStorageMigrationReadOnlySource(t *testing.T) {
	src := t.TempDir()
	storageMigrationFixture(t, src, databaseOptions{provider: "sqlite"})
	key, e := existingStorageKey(src)
	if e != nil {
		t.Fatal(e)
	}
	defer clear(key)
	db, e := storageMigrationOpenSource(src, databaseOptions{provider: "sqlite"}, key)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("DELETE FROM instances"); e == nil {
		t.Fatal("source accepted write")
	}
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	var n int
	if e = tx.QueryRow("SELECT count(*) FROM instances").Scan(&n); e != nil || n != 1 {
		t.Fatal("source fixture not preserved")
	}
}

func TestStorageMigrationManifestMatchesSchema(t *testing.T) {
	s, e := OpenStore(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	tx, e := s.db.DB.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	if e = storageMigrationCheckSchema(context.Background(), tx, "sqlite", ""); e != nil {
		t.Fatal(e)
	}
}

func testStorageRemoteRoundtrip(t *testing.T, remote databaseOptions, remoteDir string) {
	t.Helper()
	ctx := context.Background()
	src, back := t.TempDir(), t.TempDir()
	storageMigrationFixture(t, src, databaseOptions{provider: "sqlite"})
	goTo := StorageMigrationOptions{SourceDir: src, TargetDir: remoteDir, SourceProvider: "sqlite", TargetProvider: remote.provider, TargetURI: remote.uri, TargetSchema: remote.schema}
	plan, e := MigrateStorage(ctx, goTo)
	if e != nil {
		t.Fatal(e)
	}
	goTo.ExpectedPlan = plan.PlanSHA256
	if result, e := MigrateStorage(ctx, goTo); e != nil || !result.Applied {
		t.Fatal("remote apply", e)
	}
	if e = ActivateStorageMigration(ctx, remoteDir, remote.provider, remote.uri, remote.schema, plan.PlanSHA256); e != nil {
		t.Fatal("remote activation", e)
	}
	// New writes must not collide with IDs imported into native sequences.
	s, e := openStoreWithOptions(remoteDir, remote)
	if e != nil {
		t.Fatal(e)
	}
	history, e := s.integrationRecord("fixture-instance", historicalBotSessionRecord, "history-id")
	if e != nil || str(asObject(history["context"]), "secret") != "fixture-history" {
		s.Close()
		t.Fatal("remote encrypted integration history mismatch")
	}
	if _, e = s.db.Exec("INSERT INTO messages(instance_id,id,remote_jid,ts,body) VALUES(?,?,?,?,?)", "fixture-instance", "new", "50000@s.whatsapp.net", int64(9007199254740993), "{}"); e != nil {
		s.Close()
		t.Fatal("remote sequence collision", e)
	}
	if _, e = s.db.Exec("INSERT INTO diagnostic_events(ts,level,category,code,trace,call,instance,body) VALUES(?,?,?,?,?,?,?,?)", int64(100), "info", "fixture", "after", "trace", "call", "fixture-instance", "{}"); e != nil {
		s.Close()
		t.Fatal("remote diagnostic sequence collision", e)
	}
	s.Close()
	from := StorageMigrationOptions{SourceDir: remoteDir, TargetDir: back, SourceProvider: remote.provider, SourceURI: remote.uri, SourceSchema: remote.schema, TargetProvider: "sqlite"}
	reverse, e := MigrateStorage(ctx, from)
	if e != nil || reverse.Rows["messages"] != 3 {
		t.Fatal("remote read-only plan", e)
	}
	from.ExpectedPlan = reverse.PlanSHA256
	if result, e := MigrateStorage(ctx, from); e != nil || !result.Applied {
		t.Fatal("reverse apply", e)
	}
	if e = ActivateStorageMigration(ctx, back, "sqlite", "", "", reverse.PlanSHA256); e != nil {
		t.Fatal(e)
	}
	s, e = OpenStore(back)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if token, e := s.Token("fixture-instance"); e != nil || token != "synthetic-token-portability" {
		t.Fatal("remote roundtrip token mismatch")
	}
	history, e = s.integrationRecord("fixture-instance", historicalBotSessionRecord, "history-id")
	if e != nil || str(asObject(history["context"]), "secret") != "fixture-history" {
		t.Fatal("reverse encrypted integration history mismatch")
	}
	archived, e := s.integrationRecord("fixture-instance", historicalMediaRecord, "history-media")
	if e != nil || str(archived, "fileName") != "private-fixture.pdf" || archived["bytesRecovered"] != false {
		t.Fatal("historical media metadata lost or falsely recovered")
	}
	assertStorageSpeechHistory(t, s)
	var id string
	if e = s.db.QueryRow("SELECT id FROM messages ORDER BY ts DESC,rowid DESC LIMIT 1").Scan(&id); e != nil || id != "new" {
		t.Fatal("remote roundtrip ordering changed")
	}
}

func TestStorageMigrationPostgresRoundtrip(t *testing.T) {
	o, dir := pgFixture(t)
	testStorageRemoteRoundtrip(t, o, dir)
}
func TestStorageMigrationMySQLRoundtrip(t *testing.T) {
	o, dir := mysqlFixture(t)
	testStorageRemoteRoundtrip(t, o, dir)
}

func TestStorageMigrationActivationDetectsTamper(t *testing.T) {
	ctx := context.Background()
	src, dst := t.TempDir(), t.TempDir()
	storageMigrationFixture(t, src, databaseOptions{provider: "sqlite"})
	o := StorageMigrationOptions{SourceDir: src, TargetDir: dst, SourceProvider: "sqlite", TargetProvider: "sqlite"}
	plan, e := MigrateStorage(ctx, o)
	if e != nil {
		t.Fatal(e)
	}
	o.ExpectedPlan = plan.PlanSHA256
	if _, e = MigrateStorage(ctx, o); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(dst, "sessions", "fixture-instance", "auth.db")
	f, e := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	_, e = f.Write([]byte("synthetic changed bytes"))
	f.Close()
	if e != nil {
		t.Fatal(e)
	}
	if e = ActivateStorageMigration(ctx, dst, "sqlite", "", "", plan.PlanSHA256); e == nil {
		t.Fatal("altered session activated")
	}
	if _, e = NewServer(dst, "synthetic-admin-key", "", nil, nil); e == nil {
		t.Fatal("altered target permitted startup")
	}
}

func TestStorageMigrationLegacyWithoutGraphMedia(t *testing.T) {
	ctx := context.Background()
	src, dst := t.TempDir(), t.TempDir()
	storageMigrationFixture(t, src, databaseOptions{provider: "sqlite"})
	s, e := OpenStore(src)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("DROP TABLE graph_media"); e != nil {
		s.Close()
		t.Fatal(e)
	}
	if _, e = s.db.Exec("DROP TABLE integration_records"); e != nil {
		s.Close()
		t.Fatal(e)
	}
	s.Close()
	o := StorageMigrationOptions{SourceDir: src, TargetDir: dst, SourceProvider: "sqlite", TargetProvider: "sqlite"}
	plan, e := MigrateStorage(ctx, o)
	if e != nil || !plan.SourceLegacyWithoutIntegrationRecords || !plan.SourceLegacyWithoutGraphMedia || plan.Rows["graph_media"] != 0 {
		t.Fatalf("legacy plan %+v %v", plan, e)
	}
	o.ExpectedPlan = plan.PlanSHA256
	if _, e = MigrateStorage(ctx, o); e != nil {
		t.Fatal(e)
	}
	if e = ActivateStorageMigration(ctx, dst, "sqlite", "", "", plan.PlanSHA256); e != nil {
		t.Fatal(e)
	}
	key, e := existingStorageKey(src)
	if e != nil {
		t.Fatal(e)
	}
	defer clear(key)
	db, e := storageMigrationOpenSource(src, databaseOptions{provider: "sqlite"}, key)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var count int
	if e = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='graph_media'").Scan(&count); e != nil || count != 0 {
		t.Fatal("legacy source modified")
	}
}

func TestStorageMigrationLegacyWithoutIntegrationRecords(t *testing.T) {
	ctx := context.Background()
	src, dst := t.TempDir(), t.TempDir()
	storageMigrationFixture(t, src, databaseOptions{provider: "sqlite"})
	s, e := OpenStore(src)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("DROP TABLE integration_records"); e != nil {
		s.Close()
		t.Fatal(e)
	}
	s.Close()
	o := StorageMigrationOptions{SourceDir: src, TargetDir: dst, SourceProvider: "sqlite", TargetProvider: "sqlite"}
	p, e := MigrateStorage(ctx, o)
	if e != nil || !p.SourceLegacyWithoutIntegrationRecords || p.SourceLegacyWithoutGraphMedia || p.Rows["integration_records"] != 0 || p.Rows["graph_media"] != 1 {
		t.Fatalf("legacy layout %v", e)
	}
	o.ExpectedPlan = p.PlanSHA256
	if _, e = MigrateStorage(ctx, o); e != nil {
		t.Fatal(e)
	}
	if e = ActivateStorageMigration(ctx, dst, "sqlite", "", "", p.PlanSHA256); e != nil {
		t.Fatal(e)
	}
}

func assertStorageSpeechHistory(t *testing.T, s *Store) {
	t.Helper()
	svc := newSpeech(&Server{store: s})
	j, e := svc.get("fixture-instance", "history-speech", "transcription")
	if e != nil || !j.Historical || !bytes.Contains(j.historyPublic, []byte("historico privado")) || !bytes.Contains(j.historyPublic, []byte("9007199254740997")) {
		t.Fatal("encrypted speech history lost across store migration")
	}
}
