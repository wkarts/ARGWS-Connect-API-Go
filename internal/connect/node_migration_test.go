package connect

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lib/pq"
)

const nodeFixtureDDL = `
CREATE TABLE "Instance" ("id" text PRIMARY KEY,"name" text UNIQUE NOT NULL,"integration" text,"number" text,"token" text,"ownerJid" text,"profileName" text,"createdAt" timestamp,"connectionStatus" text,"businessId" text,"profilePicUrl" text,"clientName" text,"disconnectionReasonCode" integer,"disconnectionObject" jsonb,"disconnectionAt" timestamp,"updatedAt" timestamp);
CREATE TABLE "Setting" ("id" text PRIMARY KEY,"instanceId" text UNIQUE,"rejectCall" boolean,"msgCall" text,"groupsIgnore" boolean,"alwaysOnline" boolean,"readMessages" boolean,"readStatus" boolean,"syncFullHistory" boolean,"voipMaxConcurrentCalls" integer);
CREATE TABLE "Webhook" ("id" text PRIMARY KEY,"instanceId" text UNIQUE,"url" text,"headers" jsonb,"enabled" boolean,"events" jsonb,"webhookByEvents" boolean,"webhookBase64" boolean,"phoneNumbers" jsonb,"additionalTargets" jsonb);
CREATE TABLE "Proxy" ("id" text PRIMARY KEY,"instanceId" text UNIQUE,"enabled" boolean,"host" text,"port" text,"protocol" text,"username" text,"password" text);
CREATE TABLE "Rabbitmq" ("id" text PRIMARY KEY,"instanceId" text UNIQUE,"enabled" boolean,"events" jsonb);
CREATE TABLE "Sqs" ("id" text PRIMARY KEY,"instanceId" text UNIQUE,"enabled" boolean,"events" jsonb);
CREATE TABLE "Websocket" ("id" text PRIMARY KEY,"instanceId" text UNIQUE,"enabled" boolean,"events" jsonb);
CREATE TABLE "Pusher" ("id" text PRIMARY KEY,"instanceId" text UNIQUE,"enabled" boolean,"events" jsonb,"appId" text,"key" text,"secret" text,"cluster" text,"useTLS" boolean);
CREATE TABLE "Message" ("id" text PRIMARY KEY,"instanceId" text,"key" jsonb,"pushName" text,"participant" text,"messageType" text,"message" jsonb,"contextInfo" jsonb,"source" text,"messageTimestamp" integer,"status" text,"chatwootMessageId" integer,"chatwootInboxId" integer,"chatwootConversationId" integer,"chatwootContactInboxSourceId" text,"chatwootIsRead" boolean,"webhookUrl" text,"sessionId" text);
CREATE TABLE "MessageUpdate" ("id" text PRIMARY KEY,"instanceId" text,"messageId" text,"keyId" text,"remoteJid" text,"fromMe" boolean,"participant" text,"pollUpdates" jsonb,"status" text);
CREATE TABLE "Label" ("id" text PRIMARY KEY,"instanceId" text,"labelId" text,"name" text,"color" text,"predefinedId" text,"createdAt" timestamp,"updatedAt" timestamp);
CREATE TABLE "LocalTemplate" ("id" text PRIMARY KEY,"instanceId" text,"name" text,"language" text,"components" jsonb,"enabled" boolean,"version" integer,"deletedAt" timestamp,"createdAt" timestamp,"updatedAt" timestamp);
CREATE TABLE "Session" ("id" text PRIMARY KEY,"sessionId" text,"creds" text);
CREATE TABLE "Chat" ("id" text PRIMARY KEY,"instanceId" text,"remoteJid" text,"name" text,"labels" jsonb,"createdAt" timestamp,"updatedAt" timestamp,"unreadMessages" integer);
CREATE TABLE "Contact" ("id" text PRIMARY KEY,"instanceId" text,"remoteJid" text,"pushName" text,"profilePicUrl" text,"createdAt" timestamp,"updatedAt" timestamp);
INSERT INTO "Instance" ("id","name","integration","number","token","ownerJid","profileName","createdAt","connectionStatus") VALUES
('ci_node_one','node-one','WHATSAPP-ZAPO','5571999999999','synthetic-node-token-one','5571999999999@s.whatsapp.net','Fixture Å','2026-01-02 03:04:05.123','open'),
('ci_node_two','node-two','WHATSAPP-BAILEYS',NULL,'synthetic-node-token-two',NULL,NULL,'2026-01-03 00:00:00','close'),('ci_cloud','node-cloud','WHATSAPP-BUSINESS',NULL,'unmapped-provider-secret',NULL,NULL,'2026-01-03 00:00:00','close');
INSERT INTO "Setting" VALUES('setting-one','ci_node_one',false,'Olá',false,true,false,true,true,7),('setting-two','ci_node_two',true,'',true,false,false,false,false,NULL);
INSERT INTO "Webhook" VALUES('hook-one','ci_node_one','https://fixture.invalid/webhook','{"x-private":"synthetic"}',true,'["MESSAGES_UPSERT"]',true,false,'["5571999999999"]','[{"name":"outro","enabled":true,"url":"https://alt.invalid","webhookByEvents":true,"events":["SEND_MESSAGE"],"phoneNumbers":["5571999999999"]}]');
INSERT INTO "Proxy" VALUES('proxy-one','ci_node_one',true,'proxy.fixture.invalid','1080','socks5','fixture-user','synthetic-proxy-password');
INSERT INTO "Rabbitmq" VALUES('rabbit-one','ci_node_one',true,'["MESSAGES_UPSERT"]');
INSERT INTO "Websocket" VALUES('socket-one','ci_node_one',false,'[]');
INSERT INTO "Pusher" VALUES('pusher-one','ci_node_one',true,'["MESSAGES_UPSERT"]','fixture-app','fixture-key','synthetic-pusher-secret','us2',true);
INSERT INTO "Message" ("id","instanceId","key","pushName","participant","messageType","message","contextInfo","source","messageTimestamp","status") VALUES
('node-db-msg-1','ci_node_one','{"id":"MSG-ONE","remoteJid":"5571999999999@s.whatsapp.net","fromMe":true}','Fixture',NULL,'conversation','{"conversation":"Olá","big":9007199254740997}','{"context":"yes"}','web',1700000001,'SERVER_ACK'),
('node-db-msg-2','ci_node_two','{"id":"MSG-ONE","remoteJid":"5571999999999@s.whatsapp.net","fromMe":false}','Other',NULL,'conversation','{"conversation":"tenant2"}',NULL,'android',1700000002,NULL);
INSERT INTO "MessageUpdate" VALUES('receipt-one','ci_node_one','node-db-msg-1','MSG-ONE','5571999999999@s.whatsapp.net',true,NULL,NULL,'DELIVERY_ACK'),('receipt-duplicate','ci_node_one','node-db-msg-1','MSG-ONE','5571999999999@s.whatsapp.net',true,NULL,NULL,'DELIVERY_ACK');
INSERT INTO "Label" VALUES('node-label-1','ci_node_one','label-one','Cliente','3',NULL,'2026-01-01','2026-01-02');
INSERT INTO "LocalTemplate" VALUES('lt-node-one','ci_node_one','ola','pt_BR','[{"type":"BODY","text":"Olá {{1}}"}]',true,2,NULL,'2026-01-01','2026-01-02');
INSERT INTO "Session" VALUES('session-fixture','ci_node_one','synthetic-do-not-extract');
INSERT INTO "Chat" VALUES('chat-fixture','ci_node_two','5571999999999@s.whatsapp.net','Histórico','["label-one"]','2026-01-01','2026-01-02',3),('chat-empty','ci_node_one','5571111111111@s.whatsapp.net','Sem mensagens','[]','2026-01-01','2026-01-04',0);
INSERT INTO "Contact" VALUES('contact-fixture','ci_node_one','5571111111111@s.whatsapp.net','Cliente histórico','https://fixture.invalid/avatar','2026-01-01','2026-01-04');
`

func nodeFixture(t *testing.T) (databaseOptions, *sql.DB) {
	t.Helper()
	o, _ := pgFixture(t)
	db, e := sql.Open("postgres", o.uri)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	tx, e := db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	if _, e = tx.Exec("CREATE SCHEMA " + pq.QuoteIdentifier(o.schema) + "; SET LOCAL search_path=" + pq.QuoteIdentifier(o.schema)); e != nil {
		t.Fatal(e)
	}
	// Exact audited Prisma column spellings/types, synthetic records only.
	if _, e = tx.Exec(nodeFixtureDDL); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	return o, db
}

func TestNodeMigrationReadOnlyPlanAndImport(t *testing.T) {
	source, db := nodeFixture(t)
	ctx := context.Background()
	backends := []string{"sqlite", "postgresql"}
	if os.Getenv("CONNECT_TEST_MYSQL_URI") != "" {
		backends = append(backends, "mysql")
	}
	for _, backend := range backends {
		t.Run(backend, func(t *testing.T) {
			if backend == "sqlite" {
				t.Setenv("DATABASE_PROVIDER", "sqlite")
				t.Setenv("DATABASE_CONNECTION_URI", "")
				t.Setenv("DATABASE_SCHEMA", "")
			} else if backend == "mysql" {
				dest, _ := mysqlFixture(t)
				t.Setenv("DATABASE_PROVIDER", "mysql")
				t.Setenv("DATABASE_CONNECTION_URI", dest.uri)
				t.Setenv("DATABASE_SCHEMA", dest.schema)
			} else {
				dest, _ := pgFixture(t)
				t.Setenv("DATABASE_PROVIDER", "postgresql")
				t.Setenv("DATABASE_CONNECTION_URI", dest.uri)
				t.Setenv("DATABASE_SCHEMA", dest.schema)
			}
			dir := filepath.Join(t.TempDir(), "not-created")
			opts := NodeMigrationOptions{SourceURI: source.uri, SourceSchema: source.schema, DataDir: dir}
			plan, e := MigrateNode(ctx, opts)
			if e != nil {
				t.Fatal(e)
			}
			if plan.Mapped["Instance"] != 2 || plan.Mapped["Message"] != 2 || plan.PairingRequired != 2 || plan.Unmapped["Session"] != 1 || plan.Unmapped["Instance.unsupportedProvider"] != 1 || plan.Mapped["Chat"] != 2 || plan.Mapped["Contact"] != 1 || plan.Adjustments["duplicateReceiptStatusCoalesced"] != 1 || !plan.RequiresPartialApproval || plan.Applied {
				t.Fatalf("incorrect plan: %+v", plan)
			}
			encoded, _ := json.Marshal(plan)
			for _, secret := range []string{"synthetic-node-token", "synthetic-do-not-extract", "synthetic-proxy-password", "synthetic-pusher-secret", "unmapped-provider-secret", "fixture.invalid", "Olá", "5571999999999"} {
				if bytes.Contains(encoded, []byte(secret)) {
					t.Fatal("plan disclosed source data")
				}
			}
			if _, e = os.Stat(dir); !os.IsNotExist(e) {
				t.Fatal("dry-run created target")
			}
			opts.ExpectedPlan = strings.Repeat("a", 64)
			if _, e = MigrateNode(ctx, opts); e == nil {
				t.Fatal("unmatched plan accepted")
			}
			opts.ExpectedPlan = plan.PlanSHA256
			if _, e = MigrateNode(ctx, opts); e == nil {
				t.Fatal("partial import accepted without explicit consent")
			}
			if _, e = os.Stat(dir); !os.IsNotExist(e) {
				t.Fatal("refused import created target")
			}
			opts.AllowPartial = true
			report, e := MigrateNode(ctx, opts)
			if e != nil || !report.Applied {
				t.Fatalf("apply failed: %v", e)
			}
			if _, e = os.Stat(filepath.Join(dir, "sessions")); !os.IsNotExist(e) {
				t.Fatal("import touched session credentials")
			}
			s, e := openStoreConfigured(dir)
			if e != nil {
				t.Fatal(e)
			}
			i, e := s.Get("node-one")
			if e != nil || i.ID != "ci_node_one" || i.Integration != "WHATSAPP-WHATSMEOW" || i.Status != "close" || i.ProfileName != "Fixture Å" {
				s.Close()
				t.Fatal("instance identity/status mismatch")
			}
			token, e := s.Token(i.ID)
			if e != nil || token != "synthetic-node-token-one" {
				s.Close()
				t.Fatal("token did not roundtrip")
			}
			t.Setenv("ALLOWED_PROXY_HOSTS", "proxy.fixture.invalid")
			_, proxyURL, x := s.proxyConfig(i.ID)
			if x != nil || !strings.Contains(proxyURL, "synthetic-proxy-password") {
				s.Close()
				t.Fatal("proxy configuration did not roundtrip")
			}
			var eventCipher string
			if x = s.db.QueryRow("SELECT cipher FROM external_event_config WHERE instance_id=? AND provider=?", i.ID, "pusher").Scan(&eventCipher); x != nil || strings.Contains(eventCipher, "synthetic-pusher-secret") {
				s.Close()
				t.Fatal("event secret not encrypted")
			}
			plain, x := s.openValue("event:"+i.ID+":pusher", eventCipher)
			if x != nil || !strings.Contains(plain, "synthetic-pusher-secret") {
				s.Close()
				t.Fatal("event credential did not roundtrip")
			}
			var cipher string
			if e = s.db.QueryRow("SELECT token_cipher FROM instances WHERE id=?", i.ID).Scan(&cipher); e != nil || strings.Contains(cipher, token) {
				s.Close()
				t.Fatal("token not protected")
			}
			v, e := s.Settings(i.ID)
			if e != nil || v["groupsIgnore"] != false || v["voipMaxConcurrentCalls"] != float64(7) {
				s.Close()
				t.Fatal("settings not preserved")
			}
			h, e := s.Webhook(i.ID)
			if e != nil || !h.Enabled || len(h.Additional) != 1 || !h.Additional[0].ByEvents || len(h.Additional[0].PhoneNumbers) != 1 || h.Headers["x-private"] != "synthetic" {
				s.Close()
				t.Fatal("webhook configuration mismatch")
			}
			m, e := s.Message(i.ID, "MSG-ONE", "5571999999999@s.whatsapp.net")
			if e != nil || m.SourceID != "node-db-msg-1" || !bytes.Contains(m.Message, []byte("9007199254740997")) || !bytes.Contains(m.ContextInfo, []byte("context")) {
				s.Close()
				t.Fatal("message content/precision lost")
			}
			m2, e := s.Message("ci_node_two", "MSG-ONE", "5571999999999@s.whatsapp.net")
			if e != nil || !bytes.Contains(m2.Message, []byte("tenant2")) {
				s.Close()
				t.Fatal("tenant isolation lost")
			}
			u, e := s.Updates(i.ID, "MSG-ONE", "", 20, 0)
			if e != nil || len(u) != 1 || u[0]["status"] != "DELIVERY_ACK" || u[0]["createdAt"] != nil {
				s.Close()
				t.Fatal("receipt duplicated or fake timestamp")
			}
			var n int
			if e = s.db.QueryRow("SELECT count(*) FROM local_templates WHERE instance_id=?", i.ID).Scan(&n); e != nil || n != 1 {
				s.Close()
				t.Fatal("template missing or invented")
			}
			if e = s.db.QueryRow("SELECT count(*) FROM labels WHERE instance_id=?", i.ID).Scan(&n); e != nil || n != 1 {
				s.Close()
				t.Fatal("label missing")
			}
			chats, x := s.Chats(i.ID, "", 100, 0)
			if x != nil || len(chats) != 2 || str(chats[0], "remoteJid") != "5571111111111@s.whatsapp.net" || chats[0]["lastMessage"] != nil || str(chats[0], "name") != "Sem mensagens" {
				s.Close()
				t.Fatalf("chat snapshot missing: %v", x)
			}
			contacts, migrated, x := s.importedContacts(i.ID, Object{"where": Object{"remoteJid": "5571111111111"}})
			if x != nil || !migrated || len(contacts) != 1 || str(contacts[0], "pushName") != "Cliente histórico" {
				s.Close()
				t.Fatalf("contact snapshot missing: %v", x)
			}
			contacts, _, x = s.importedContacts("ci_node_two", Object{})
			if x != nil || len(contacts) != 0 {
				s.Close()
				t.Fatal("contact tenant leak")
			}
			if e = s.db.QueryRow("SELECT count(*) FROM outbox").Scan(&n); e != nil || n != 0 {
				s.Close()
				t.Fatal("import produced external jobs")
			}
			s.Close()
			// Use the actual API scope, without constructing any WhatsApp engine
			// for offline imported contacts/chats.
			server, x := NewServer(dir, adminKey, "", func(Instance, func(Event)) (Engine, error) {
				return nil, errors.New("unexpected engine construction during offline history lookup")
			}, nil)
			if x != nil {
				t.Fatal(x)
			}
			body := want(t, server, "POST", "/chat/findContacts/node-one", "synthetic-node-token-one", `{}`, 200)
			if !bytes.Contains(body, []byte("Cliente histórico")) {
				server.Close()
				t.Fatal("offline contact route missing")
			}
			want(t, server, "POST", "/chat/findContacts/node-one", "synthetic-node-token-two", `{}`, 401)
			want(t, server, "POST", "/chat/findChats/node-one", "synthetic-node-token-one", `{}`, 200)
			server.Close()
			again, e := MigrateNode(ctx, opts)
			if e != nil || !again.AlreadyApplied || again.Applied {
				t.Fatal("same plan was not idempotent")
			}
		})
	}
	// The original source was never modified.
	var n int
	if e := db.QueryRow("SELECT count(*) FROM " + pq.QuoteIdentifier(source.schema) + `."Session" WHERE "sessionId"='ci_node_one'`).Scan(&n); e != nil || n != 1 {
		t.Fatal("source session modified")
	}
}

func TestNodeMigrationTargetRollback(t *testing.T) {
	source, _ := nodeFixture(t)
	ctx := context.Background()
	t.Setenv("DATABASE_PROVIDER", "sqlite")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	t.Setenv("DATABASE_SCHEMA", "")
	dir := t.TempDir()
	s, e := OpenStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("CREATE TRIGGER fixture_fail_insert BEFORE INSERT ON messages BEGIN SELECT RAISE(ABORT,'synthetic'); END"); e != nil {
		s.Close()
		t.Fatal(e)
	}
	s.Close()
	opts := NodeMigrationOptions{SourceURI: source.uri, SourceSchema: source.schema, DataDir: dir, AllowPartial: true}
	plan, e := MigrateNode(ctx, opts)
	if e != nil {
		t.Fatal(e)
	}
	opts.ExpectedPlan = plan.PlanSHA256
	if _, e = MigrateNode(ctx, opts); e == nil {
		t.Fatal("invalid target import reported success")
	}
	s, e = OpenStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, table := range []string{"instances", "messages", "node_migration_instances", "node_migration_runs"} {
		var n int
		if e = s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); e != nil || n != 0 {
			t.Fatal("partial migration committed")
		}
	}
}

func TestNodeMigrationChangedSnapshotAndCrossTenantReceipt(t *testing.T) {
	o, db := nodeFixture(t)
	ctx := context.Background()
	t.Setenv("DATABASE_PROVIDER", "sqlite")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	t.Setenv("DATABASE_SCHEMA", "")
	dir := filepath.Join(t.TempDir(), "not-created")
	opts := NodeMigrationOptions{SourceURI: o.uri, SourceSchema: o.schema, DataDir: dir, AllowPartial: true}
	plan, e := MigrateNode(ctx, opts)
	if e != nil {
		t.Fatal(e)
	}
	table := pq.QuoteIdentifier(o.schema) + `."Message"`
	if _, e = db.Exec("UPDATE " + table + ` SET "pushName"='changed' WHERE "id"='node-db-msg-1'`); e != nil {
		t.Fatal(e)
	}
	opts.ExpectedPlan = plan.PlanSHA256
	if _, e = MigrateNode(ctx, opts); e == nil {
		t.Fatal("changed source accepted under old digest")
	}
	if _, e = os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal("changed source created target")
	}
	if _, e = db.Exec("UPDATE " + pq.QuoteIdentifier(o.schema) + `."MessageUpdate" SET "instanceId"='ci_node_two' WHERE "id"='receipt-one'`); e != nil {
		t.Fatal(e)
	}
	opts.ExpectedPlan = ""
	if _, e = MigrateNode(ctx, opts); e == nil {
		t.Fatal("cross-tenant receipt accepted")
	}
}

func mysqlNodeFixtureDDL(raw string) string {
	var b strings.Builder
	var literal bool
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch == '\'' {
			literal = !literal
			b.WriteByte(ch)
			continue
		}
		if ch == '"' && !literal {
			b.WriteByte('`')
		} else {
			b.WriteByte(ch)
		}
	}
	v := b.String()
	v = strings.ReplaceAll(v, "text PRIMARY KEY", "varchar(191) PRIMARY KEY")
	v = strings.ReplaceAll(v, "text UNIQUE", "varchar(191) UNIQUE")
	v = strings.ReplaceAll(v, "jsonb", "json")
	return v
}
func TestNodeMigrationMySQLSource(t *testing.T) {
	src, _ := mysqlFixture(t)
	cfg, _, e := mysqlConnection(src)
	if e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("mysql", cfg.FormatDSN())
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	for _, raw := range strings.Split(mysqlNodeFixtureDDL(nodeFixtureDDL), ";") {
		if q := strings.TrimSpace(raw); q != "" {
			if _, e = db.Exec(q); e != nil {
				t.Fatalf("source fixture setup failed: %v", e)
			}
		}
	}
	t.Setenv("DATABASE_PROVIDER", "sqlite")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	t.Setenv("DATABASE_SCHEMA", "")
	dir := filepath.Join(t.TempDir(), "not-created")
	opts := NodeMigrationOptions{SourceURI: src.uri, SourceSchema: src.schema, DataDir: dir}
	plan, e := MigrateNode(context.Background(), opts)
	if e != nil {
		t.Fatal(e)
	}
	if plan.SourceProvider != "mysql" || plan.Mapped["Instance"] != 2 || plan.Mapped["Message"] != 2 || plan.Unmapped["Instance.unsupportedProvider"] != 1 || plan.Adjustments["duplicateReceiptStatusCoalesced"] != 1 {
		t.Fatal("MySQL source plan mismatch")
	}
	opts.ExpectedPlan = plan.PlanSHA256
	opts.AllowPartial = true
	r, e := MigrateNode(context.Background(), opts)
	if e != nil || !r.Applied {
		t.Fatalf("MySQL source apply failed: %v", e)
	}
	s, e := OpenStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	m, e := s.Message("ci_node_one", "MSG-ONE", "5571999999999@s.whatsapp.net")
	if e != nil || !bytes.Contains(m.Message, []byte("9007199254740997")) {
		t.Fatal("MySQL source JSON precision lost")
	}
	token, e := s.Token("ci_node_one")
	if e != nil || token != "synthetic-node-token-one" {
		t.Fatal("MySQL source token mismatch")
	}
}
