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
CREATE TABLE "Chatwoot" ("id" text PRIMARY KEY,"instanceId" text UNIQUE,"enabled" boolean,"accountId" text,"token" text,"url" text,"nameInbox" text,"signMsg" boolean,"signDelimiter" text,"number" text,"reopenConversation" boolean,"conversationPending" boolean,"mergeBrazilContacts" boolean,"importContacts" boolean,"importMessages" boolean,"daysLimitImportMessages" integer,"organization" text,"logo" text,"ignoreJids" jsonb,"createdAt" timestamp,"updatedAt" timestamp);
CREATE TABLE "MetaCompatibility" ("id" text PRIMARY KEY,"instanceId" text UNIQUE,"enabled" boolean,"webhookUrl" text,"createdAt" timestamp,"updatedAt" timestamp);
CREATE TABLE "OpenaiCreds" ("id" text PRIMARY KEY,"name" text,"apiKey" text,"createdAt" timestamp,"updatedAt" timestamp,"instanceId" text);
CREATE TABLE "OpenaiBot" ("id" text PRIMARY KEY,"enabled" boolean,"description" text,"botType" text,"assistantId" text,"functionUrl" text,"model" text,"systemMessages" jsonb,"assistantMessages" jsonb,"userMessages" jsonb,"maxTokens" integer,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"splitMessages" boolean,"timePerChar" integer,"ignoreJids" jsonb,"triggerType" text,"triggerOperator" text,"triggerValue" text,"createdAt" timestamp,"updatedAt" timestamp,"openaiCredsId" text,"instanceId" text);
CREATE TABLE "Typebot" ("id" text PRIMARY KEY,"enabled" boolean,"description" text,"url" text,"typebot" text,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"createdAt" timestamp,"updatedAt" timestamp,"ignoreJids" jsonb,"triggerType" text,"triggerOperator" text,"triggerValue" text,"splitMessages" boolean,"timePerChar" integer,"instanceId" text);
CREATE TABLE "Dify" ("id" text PRIMARY KEY,"enabled" boolean,"description" text,"botType" text,"apiUrl" text,"apiKey" text,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"triggerType" text,"triggerOperator" text,"triggerValue" text,"createdAt" timestamp,"updatedAt" timestamp,"instanceId" text);
CREATE TABLE "ConnectBot" ("id" text PRIMARY KEY,"enabled" boolean,"description" text,"apiUrl" text,"apiKey" text,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"triggerType" text,"triggerOperator" text,"triggerValue" text,"createdAt" timestamp,"updatedAt" timestamp,"instanceId" text);
CREATE TABLE "Flowise" ("id" text PRIMARY KEY,"enabled" boolean,"description" text,"apiUrl" text,"apiKey" text,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"triggerType" text,"triggerOperator" text,"triggerValue" text,"createdAt" timestamp,"updatedAt" timestamp,"instanceId" text);
CREATE TABLE "N8n" ("id" text PRIMARY KEY,"enabled" boolean,"description" text,"webhookUrl" text,"basicAuthUser" text,"basicAuthPass" text,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"triggerType" text,"triggerOperator" text,"triggerValue" text,"createdAt" timestamp,"updatedAt" timestamp,"instanceId" text);
CREATE TABLE "ConnectAI" ("id" text PRIMARY KEY,"enabled" boolean,"description" text,"agentUrl" text,"apiKey" text,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"triggerType" text,"triggerOperator" text,"triggerValue" text,"createdAt" timestamp,"updatedAt" timestamp,"instanceId" text);
CREATE TABLE "OpenaiSetting" ("id" text PRIMARY KEY,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"speechToText" boolean,"createdAt" timestamp,"updatedAt" timestamp,"openaiCredsId" text,"openaiIdFallback" text,"instanceId" text);
CREATE TABLE "TypebotSetting" ("id" text PRIMARY KEY,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"typebotIdFallback" text,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"createdAt" timestamp,"updatedAt" timestamp,"instanceId" text);
CREATE TABLE "DifySetting" ("id" text PRIMARY KEY,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"createdAt" timestamp,"updatedAt" timestamp,"difyIdFallback" text,"instanceId" text);
CREATE TABLE "ConnectBotSetting" ("id" text PRIMARY KEY,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"createdAt" timestamp,"updatedAt" timestamp,"botIdFallback" text,"instanceId" text);
CREATE TABLE "FlowiseSetting" ("id" text PRIMARY KEY,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"createdAt" timestamp,"updatedAt" timestamp,"flowiseIdFallback" text,"instanceId" text);
CREATE TABLE "N8nSetting" ("id" text PRIMARY KEY,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"createdAt" timestamp,"updatedAt" timestamp,"n8nIdFallback" text,"instanceId" text);
CREATE TABLE "ConnectAISetting" ("id" text PRIMARY KEY,"expire" integer,"keywordFinish" text,"delayMessage" integer,"unknownMessage" text,"listeningFromMe" boolean,"stopBotFromMe" boolean,"keepOpen" boolean,"debounceTime" integer,"ignoreJids" jsonb,"splitMessages" boolean,"timePerChar" integer,"createdAt" timestamp,"updatedAt" timestamp,"connectAIIdFallback" text,"instanceId" text);
CREATE TABLE "Message" ("id" text PRIMARY KEY,"instanceId" text,"key" jsonb,"pushName" text,"participant" text,"messageType" text,"message" jsonb,"contextInfo" jsonb,"source" text,"messageTimestamp" integer,"status" text,"chatwootMessageId" integer,"chatwootInboxId" integer,"chatwootConversationId" integer,"chatwootContactInboxSourceId" text,"chatwootIsRead" boolean,"webhookUrl" text,"sessionId" text);
CREATE TABLE "TranscriptionJob" ("id" text PRIMARY KEY,"workerId" text,"messageId" text,"instanceId" text,"mode" text,"sourceType" text,"originalFilename" text,"sizeBytes" integer,"audioHash" text,"provider" text,"model" text,"requestedModel" text,"effectiveModel" text,"engine" text,"modelRevision" text,"language" text,"status" text,"stage" text,"progressPercent" integer DEFAULT 0,"processedDurationMs" integer DEFAULT 0,"heartbeatAt" timestamp,"controlHeartbeatAt" timestamp,"engineProgressAt" timestamp,"generation" integer DEFAULT 1,"leaseExpiresAt" timestamp,"deadlineAt" timestamp,"cancelRequestedAt" timestamp,"text" text,"detectedLanguage" text,"durationMs" integer,"segments" jsonb,"errorCode" text,"errorMessage" text,"attempts" integer DEFAULT 0,"createdAt" timestamp,"startedAt" timestamp,"completedAt" timestamp,"updatedAt" timestamp,"scopeKey" text,"sourceBucket" text,"sourceKey" text,"sourceMimeType" text,"sourceDeletedAt" timestamp,"sourceExpiresAt" timestamp,"protocolVersion" integer DEFAULT 2,"checkpoint" jsonb);
CREATE TABLE "Media" ("id" text PRIMARY KEY,"instanceId" text,"messageId" text UNIQUE,"fileName" text,"type" text,"mimetype" text,"createdAt" date);
CREATE TABLE "MessageUpdate" ("id" text PRIMARY KEY,"instanceId" text,"messageId" text,"keyId" text,"remoteJid" text,"fromMe" boolean,"participant" text,"pollUpdates" jsonb,"status" text);
CREATE TABLE "Label" ("id" text PRIMARY KEY,"instanceId" text,"labelId" text,"name" text,"color" text,"predefinedId" text,"createdAt" timestamp,"updatedAt" timestamp);
CREATE TABLE "LocalTemplate" ("id" text PRIMARY KEY,"instanceId" text,"name" text,"language" text,"components" jsonb,"enabled" boolean,"version" integer,"deletedAt" timestamp,"createdAt" timestamp,"updatedAt" timestamp);
CREATE TABLE "Template" ("id" text PRIMARY KEY,"instanceId" text,"templateId" text UNIQUE,"name" text UNIQUE,"template" jsonb,"webhookUrl" text,"createdAt" timestamp,"updatedAt" timestamp);
CREATE TABLE "IntegrationSession" ("id" text PRIMARY KEY,"instanceId" text,"sessionId" text,"remoteJid" text,"pushName" text,"status" text,"awaitUser" boolean,"context" jsonb,"type" text,"createdAt" timestamp,"updatedAt" timestamp,"parameters" jsonb,"botId" text);
CREATE TABLE "ManagerOptionalServiceSetting" ("service" text PRIMARY KEY,"enabled" boolean,"pendingDisable" boolean,"version" integer,"createdAt" timestamp,"updatedAt" timestamp);
CREATE TABLE "ManagerEmbeddingSetting" ("id" integer PRIMARY KEY,"configured" boolean,"enabled" boolean,"allowedOrigins" jsonb,"version" integer,"createdAt" timestamp,"updatedAt" timestamp);
CREATE TABLE "StorageCleanupPolicy" ("id" integer PRIMARY KEY,"enabled" boolean,"statusRetentionHours" integer,"runEveryHours" integer,"orphanCleanupEnabled" boolean,"orphanRetentionHours" integer,"rules" jsonb,"version" integer,"lastRunAt" timestamp,"nextRunAt" timestamp,"leaseUntil" timestamp,"createdAt" timestamp,"updatedAt" timestamp);
CREATE TABLE "StorageCleanupExecution" ("id" text PRIMARY KEY,"scope" text,"instanceId" text,"resource" text,"mode" text,"status" text,"requested" integer,"removed" integer,"skipped" integer,"failed" integer,"freedBytes" bigint,"createdAt" timestamp,"finishedAt" timestamp);
CREATE TABLE "Session" ("id" text PRIMARY KEY,"sessionId" text,"creds" text);
CREATE TABLE "Chat" ("id" text PRIMARY KEY,"instanceId" text,"remoteJid" text,"name" text,"labels" jsonb,"createdAt" timestamp,"updatedAt" timestamp,"unreadMessages" integer);
CREATE TABLE "Contact" ("id" text PRIMARY KEY,"instanceId" text,"remoteJid" text,"pushName" text,"profilePicUrl" text,"createdAt" timestamp,"updatedAt" timestamp);
INSERT INTO "Instance" ("id","name","integration","number","token","ownerJid","profileName","createdAt","connectionStatus") VALUES
('ci_node_one','node-one','WHATSAPP-ZAPO','5571999999999','synthetic-node-token-one','5571999999999@s.whatsapp.net','Fixture Å','2026-01-02 03:04:05.123','open'),
('ci_node_two','node-two','WHATSAPP-BAILEYS',NULL,'synthetic-node-token-two',NULL,NULL,'2026-01-03 00:00:00','close'),('ci_cloud','node-cloud','WHATSAPP-BUSINESS',NULL,'unmapped-provider-secret',NULL,NULL,'2026-01-03 00:00:00','close');
INSERT INTO "Instance" ("id","name","integration","number","businessId","token","ownerJid","profileName","createdAt","connectionStatus") VALUES('ci_cloud_valid','node-cloud-valid','WHATSAPP-BUSINESS','123456789012345','987654321012345','synthetic-meta-access-token','5511999998888@s.whatsapp.net','Cloud Fixture','2026-01-03','open');
INSERT INTO "Setting" VALUES('setting-one','ci_node_one',false,'Olá',false,true,false,true,true,7),('setting-two','ci_node_two',true,'',true,false,false,false,false,NULL);
INSERT INTO "Webhook" VALUES('hook-one','ci_node_one','https://fixture.invalid/webhook','{"x-private":"synthetic"}',true,'["MESSAGES_UPSERT"]',true,false,'["5571999999999"]','[{"name":"outro","enabled":true,"url":"https://alt.invalid","webhookByEvents":true,"events":["SEND_MESSAGE"],"phoneNumbers":["5571999999999"]}]');
INSERT INTO "Proxy" VALUES('proxy-one','ci_node_one',true,'proxy.fixture.invalid','1080','socks5','fixture-user','synthetic-proxy-password');
INSERT INTO "Rabbitmq" VALUES('rabbit-one','ci_node_one',true,'["MESSAGES_UPSERT"]');
INSERT INTO "Websocket" VALUES('socket-one','ci_node_one',false,'[]');
INSERT INTO "Pusher" VALUES('pusher-one','ci_node_one',true,'["MESSAGES_UPSERT"]','fixture-app','fixture-key','synthetic-pusher-secret','us2',true);
INSERT INTO "Chatwoot" VALUES('cw-one','ci_node_one',true,'42','synthetic-chatwoot-token','https://cw.fixture.invalid','Caixa de entrada',true,' - ','5571999999999',true,false,true,true,false,30,'Fixture','https://fixture.invalid/logo','["50000@s.whatsapp.net"]','2026-01-01','2026-01-02');
INSERT INTO "MetaCompatibility" VALUES('meta-one','ci_node_one',true,'https://graph.fixture.invalid/hook','2026-01-01','2026-01-02'),('meta-two','ci_node_two',false,'https://graph.fixture.invalid/disabled','2026-01-01','2026-01-02');
INSERT INTO "OpenaiCreds" ("id","instanceId","name","apiKey","createdAt","updatedAt") VALUES('openai-cred-one','ci_node_one','Synthetic OpenAI','synthetic-openai-api-key','2026-01-01','2026-01-02');
INSERT INTO "OpenaiBot" ("id","instanceId","enabled","description","botType","model","openaiCredsId","triggerType","systemMessages","maxTokens","createdAt","updatedAt") VALUES('openai-one','ci_node_one',true,'Fixture OpenAI','chatCompletion','fixture-model','openai-cred-one','all','["synthetic instructions"]',1000,'2026-01-01','2026-01-02');
INSERT INTO "N8n" ("id","instanceId","enabled","description","webhookUrl","basicAuthUser","basicAuthPass","triggerType","ignoreJids","createdAt","updatedAt") VALUES('n8n-one','ci_node_one',true,'Fixture n8n','https://fixture.invalid/worker','fixture-user','synthetic-n8n-password','keyword','["50000@s.whatsapp.net"]','2026-01-01','2026-01-02');
INSERT INTO "N8nSetting" ("id","instanceId","n8nIdFallback","expire","createdAt","updatedAt") VALUES('n8n-setting-one','ci_node_one','n8n-one',0,'2026-01-01','2026-01-02'),('n8n-setting-two','ci_node_two','n8n-one',0,'2026-01-01','2026-01-02');
INSERT INTO "OpenaiSetting" ("id","instanceId","openaiCredsId","openaiIdFallback","speechToText","createdAt","updatedAt") VALUES('openai-setting-one','ci_node_one','openai-cred-one','openai-one',true,'2026-01-01','2026-01-02');
INSERT INTO "Message" ("id","instanceId","key","pushName","participant","messageType","message","contextInfo","source","messageTimestamp","status") VALUES
('node-db-msg-1','ci_node_one','{"id":"MSG-ONE","remoteJid":"5571999999999@s.whatsapp.net","fromMe":true}','Fixture',NULL,'conversation','{"conversation":"Olá","big":9007199254740997}','{"context":"yes"}','web',1700000001,'SERVER_ACK'),
('node-db-msg-2','ci_node_two','{"id":"MSG-ONE","remoteJid":"5571999999999@s.whatsapp.net","fromMe":false}','Other',NULL,'conversation','{"conversation":"tenant2"}',NULL,'android',1700000002,NULL);
INSERT INTO "Message" ("id","instanceId","key","pushName","participant","messageType","message","contextInfo","source","messageTimestamp","status") VALUES('node-db-cloud-msg','ci_cloud_valid','{"id":"wamid.fixture","remoteJid":"5511999997777@s.whatsapp.net","fromMe":false}','Cloud',NULL,'conversation','{"conversation":"synthetic cloud history"}',NULL,'web',1700000003,NULL);
INSERT INTO "MessageUpdate" VALUES('receipt-one','ci_node_one','node-db-msg-1','MSG-ONE','5571999999999@s.whatsapp.net',true,NULL,NULL,'DELIVERY_ACK'),('receipt-duplicate','ci_node_one','node-db-msg-1','MSG-ONE','5571999999999@s.whatsapp.net',true,NULL,NULL,'DELIVERY_ACK');
INSERT INTO "Label" VALUES('node-label-1','ci_node_one','label-one','Cliente','3',NULL,'2026-01-01','2026-01-02');
INSERT INTO "LocalTemplate" VALUES('lt-node-one','ci_node_one','ola','pt_BR','[{"type":"BODY","text":"Olá {{1}}"}]',true,2,NULL,'2026-01-01','2026-01-02');
INSERT INTO "Template" VALUES('source-template','ci_cloud_valid','123456789123','fixture_template','{"id":"123456789123","status":"PENDING"}','https://fixture.invalid/template?secret=synthetic-template-hook','2026-01-01','2026-01-02');
INSERT INTO "IntegrationSession" VALUES('source-session-one','ci_node_one','remote-session','5571999999999@s.whatsapp.net','Fixture','opened',true,'{"secret":"synthetic-session-context","big":9007199254740997}','n8n','2026-01-01','2026-01-02','{"field":"example"}','n8n-one'),('source-session-two','ci_node_one','remote-session','5571999999999@s.whatsapp.net',NULL,'paused',false,NULL,'n8n',NULL,'2026-01-02',NULL,'deleted-bot');
UPDATE "Message" SET "sessionId"='source-session-one' WHERE "id"='node-db-msg-1';
INSERT INTO "Media" VALUES('node-media-one','ci_node_one','node-db-msg-1','synthetic/private-fixture.pdf','document','application/pdf','2026-01-01');
INSERT INTO "TranscriptionJob" ("id","instanceId","messageId","mode","sourceType","provider","model","text","status","scopeKey","sourceKey","sourceMimeType","segments","createdAt","startedAt","completedAt","updatedAt","checkpoint") VALUES
('historic-speech-one','ci_node_one','node-db-msg-1','transcription','message','openai','whisper-1','transcricao historica ficticia','completed','instance:ci_node_one','private/source-fixture','audio/ogg','[{"start":0,"end":9007199254740997,"text":"fala"}]','2026-01-01','2026-01-01 00:00:01','2026-01-01 00:00:02','2026-01-01 00:00:02','{"durationKnown":true}'),
('historic-speech-global',NULL,NULL,'dictation','upload','google','latest_long','ditado administrativo ficticio','completed','admin:global','private/global-fixture','audio/wav',NULL,'2026-01-01',NULL,'2026-01-01 00:00:03','2026-01-01 00:00:03',NULL),
('historic-speech-failed','ci_node_two',NULL,'transcription','upload','openai','whisper-1',NULL,'failed','instance:ci_node_two','private/failed-fixture','audio/ogg',NULL,'2026-01-01',NULL,'2026-01-01 00:00:03','2026-01-01 00:00:03',NULL),
('active-speech-one','ci_node_one',NULL,'transcription','upload','openai','whisper-1','must-not-import-inflight','processing','instance:ci_node_one','private/active-fixture','audio/ogg',NULL,'2026-01-01',NULL,NULL,'2026-01-01',NULL),
('orphan-speech',NULL,NULL,'transcription','upload','openai','whisper-1','must-not-import-orphan','completed','instance:deleted-instance','private/orphan-fixture','audio/ogg',NULL,'2026-01-01',NULL,'2026-01-01','2026-01-01',NULL);
INSERT INTO "ManagerOptionalServiceSetting" VALUES('pusher',true,true,5,'2026-01-01','2026-01-02');
INSERT INTO "ManagerEmbeddingSetting" VALUES(1,true,true,'["https://embed.fixture.invalid"]',7,'2026-01-01','2026-01-02');
INSERT INTO "StorageCleanupPolicy" VALUES(1,true,48,2,true,72,'[{"resource":"media","enabled":true}]',3,'2026-01-01','2026-01-02','2026-01-03','2026-01-01','2026-01-02');
INSERT INTO "StorageCleanupExecution" VALUES('historical-global','global',NULL,'status-broadcast','manual','completed',5,3,2,0,9007199254740997,'2026-01-01','2026-01-02'),('historical-instance','instance','ci_node_one','media','automatic','running',2,0,0,0,0,'2026-01-02',NULL),('unsupported-exec','instance','ci_cloud','media','manual','completed',1,1,0,0,1,'2026-01-01','2026-01-02');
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
			if plan.Mapped[nodeSpeechTable] != 3 || plan.Adjustments["speechHistoryRequiresRecovery"] != 3 || plan.Unmapped[nodeSpeechTable+".nonterminalOrUnscoped"] != 2 || plan.Mapped["Media"] != 1 || plan.Adjustments["mediaBytesRequireRecovery"] != 1 || plan.Unmapped["Message.sessionId"] != 0 || plan.Mapped["Template"] != 1 || plan.Mapped["IntegrationSession"] != 2 || plan.Adjustments["integrationSnapshotRequiresVerification"] != 3 || plan.Mapped["ManagerOptionalServiceSetting"] != 1 || plan.Mapped["ManagerEmbeddingSetting"] != 1 || plan.Mapped["StorageCleanupPolicy"] != 1 || plan.Mapped["StorageCleanupExecution"] != 2 || plan.Unmapped["StorageCleanupExecution.unsupportedProvider"] != 1 || plan.Adjustments["managerSettingsRequireReview"] != 3 || plan.Adjustments["cleanupExecutionInterrupted"] != 1 || plan.Mapped["Instance"] != 3 || plan.Mapped["Message"] != 3 || plan.Adjustments["metaBusinessLocalTokenRotated"] != 1 || plan.Adjustments["metaBusinessRequiresVerification"] != 1 || plan.PairingRequired != 2 || plan.Unmapped["Session"] != 1 || plan.Unmapped["Instance.unsupportedProvider"] != 1 || plan.Mapped["Chat"] != 2 || plan.Mapped["Contact"] != 1 || plan.Mapped["Chatwoot"] != 1 || plan.Mapped["MetaCompatibility"] != 2 || plan.Mapped["OpenaiCreds"] != 1 || plan.Mapped["OpenaiBot"] != 1 || plan.Mapped["N8n"] != 1 || plan.Mapped["N8nSetting"] != 2 || plan.Adjustments["botRequiresActivation"] != 2 || plan.Adjustments["botFallbackNotMapped"] != 1 || plan.Adjustments["chatwootRequiresSecretAndInboxValidation"] != 1 || plan.Adjustments["chatwootBulkImportOrMergeNotSupported"] != 1 || plan.Adjustments["metaCompatibilityRequiresActivation"] != 1 || plan.Adjustments["duplicateReceiptStatusCoalesced"] != 1 || !plan.RequiresPartialApproval || plan.Applied {
				t.Fatalf("incorrect plan: %+v", plan)
			}
			encoded, _ := json.Marshal(plan)
			for _, secret := range []string{"synthetic-node-token", "synthetic-do-not-extract", "synthetic-proxy-password", "synthetic-pusher-secret", "synthetic-chatwoot-token", "synthetic-openai-api-key", "synthetic-n8n-password", "synthetic-meta-access-token", "unmapped-provider-secret", "synthetic-template-hook", "synthetic-session-context", "fixture.invalid", "Olá", "5571999999999"} {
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
			assertImportedManager(t, s)
			assertImportedIntegration(t, s, "2026-01-01")
			assertNodeSpeechHistory(t, s)
			assertImportedMessageSession(t, s)
			i, e := s.Get("node-one")
			if e != nil || i.ID != "ci_node_one" || i.Integration != "WHATSAPP-WHATSMEOW" || i.Status != "close" || i.ProfileName != "Fixture Å" {
				s.Close()
				t.Fatal("instance identity/status mismatch")
			}
			cloud, x := s.Get("node-cloud-valid")
			if x != nil || cloud.Integration != metaProvider || cloud.Status != "close" || cloud.ID != "ci_cloud_valid" {
				s.Close()
				t.Fatal("official Meta instance missing or active")
			}
			binding, x := s.metaGet(cloud.ID)
			if x != nil || binding.Active || binding.PhoneID != "123456789012345" || binding.BusinessID != "987654321012345" || binding.Token != "synthetic-meta-access-token" {
				s.Close()
				t.Fatal("official Meta binding mismatch")
			}
			cloudLocal, x := s.Token(cloud.ID)
			if x != nil || cloudLocal == binding.Token || cloudLocal == "" || cloud.TokenHash != digest(cloudLocal) {
				s.Close()
				t.Fatal("Meta access token reused as local API credential")
			}
			var metaCipher string
			if x = s.db.QueryRow("SELECT cipher FROM meta_bindings WHERE instance_id=?", cloud.ID).Scan(&metaCipher); x != nil || strings.Contains(metaCipher, binding.Token) {
				s.Close()
				t.Fatal("Meta token not protected")
			}
			if m, x := s.Message(cloud.ID, "wamid.fixture", "5511999997777@s.whatsapp.net"); x != nil || !bytes.Contains(m.Message, []byte("synthetic cloud history")) {
				s.Close()
				t.Fatal("Meta message history missing")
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
			var cwCipher string
			if x = s.db.QueryRow("SELECT cipher FROM chatwoot_config WHERE instance_id=?", i.ID).Scan(&cwCipher); x != nil || strings.Contains(cwCipher, "synthetic-chatwoot-token") {
				s.Close()
				t.Fatal("Chatwoot credential not encrypted")
			}
			cwRaw, x := s.openValue("cw:"+i.ID, cwCipher)
			var cw Object
			if x != nil || json.Unmarshal([]byte(cwRaw), &cw) != nil || cw["enabled"] != false || cw["sourceEnabled"] != true || cw["migrationRequiresWebhookSecret"] != true || str(cw, "token") != "synthetic-chatwoot-token" || str(cw, "nameInbox") != "Caixa de entrada" || cw["mergeBrazilContacts"] != true {
				s.Close()
				t.Fatal("Chatwoot configuration lost or activated")
			}
			pub := cwPublic(cw)
			if pub["token"] != nil || pub["tokenConfigured"] != true {
				s.Close()
				t.Fatal("Chatwoot credential exposed")
			}
			graph, x := s.config(graphConfigKey(i.ID), nil)
			var botCipher string
			var botEnabled bool
			if x = s.db.QueryRow("SELECT cipher,enabled FROM bot_configs WHERE id=? AND instance_id=?", "n8n-one", i.ID).Scan(&botCipher, &botEnabled); x != nil || botEnabled || strings.Contains(botCipher, "synthetic-n8n-password") {
				s.Close()
				t.Fatal("bot configuration activated or secret exposed")
			}
			botRaw, x := s.openValue("bot:n8n-one", botCipher)
			var bot Object
			if x != nil || json.Unmarshal([]byte(botRaw), &bot) != nil || bot["enabled"] != false || bot["sourceEnabled"] != true || str(bot, "basicAuthPass") != "synthetic-n8n-password" {
				s.Close()
				t.Fatal("bot config lost")
			}
			if publicBot(botConfig{data: bot})["basicAuthPass"] != nil {
				s.Close()
				t.Fatal("bot secret exposed")
			}
			if x = s.db.QueryRow("SELECT cipher FROM bot_credentials WHERE id=? AND instance_id=?", "openai-cred-one", i.ID).Scan(&botCipher); x != nil || strings.Contains(botCipher, "synthetic-openai-api-key") {
				s.Close()
				t.Fatal("OpenAI credential not encrypted")
			}
			botRaw, x = s.openValue("botcred:openai-cred-one", botCipher)
			if x != nil || !strings.Contains(botRaw, "synthetic-openai-api-key") {
				s.Close()
				t.Fatal("OpenAI credential lost")
			}
			if x = s.db.QueryRow("SELECT cipher FROM bot_settings WHERE instance_id=? AND provider=?", "ci_node_two", "n8n").Scan(&botCipher); x != nil {
				s.Close()
				t.Fatal("bot settings missing")
			}
			botRaw, x = s.openValue("botsettings:ci_node_two:n8n", botCipher)
			bot = Object{}
			if x != nil || json.Unmarshal([]byte(botRaw), &bot) != nil || bot["fallbackId"] != "" || bot["sourceFallbackId"] != "n8n-one" {
				s.Close()
				t.Fatal("cross-tenant bot fallback not safely isolated")
			}
			var graphURL string
			if x != nil || graph["enabled"] != false || graph["sourceEnabled"] != true || graph["migrationRequiresActivation"] != true {
				s.Close()
				t.Fatal("Meta facade migration activated or lost")
			}
			if x = s.db.QueryRow("SELECT url FROM meta_compat WHERE instance_id=?", i.ID).Scan(&graphURL); x != nil || graphURL != "https://graph.fixture.invalid/hook" {
				s.Close()
				t.Fatal("Meta webhook configuration lost")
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
			if e != nil || m.SourceID != "node-db-msg-1" || m.SessionID != "source-session-one" || !bytes.Contains(m.Message, []byte("9007199254740997")) || !bytes.Contains(m.ContextInfo, []byte("context")) {
				s.Close()
				t.Fatal("message content/precision lost")
			}
			m2, e := s.Message("ci_node_two", "MSG-ONE", "5571999999999@s.whatsapp.net")
			if e != nil || m2.SessionID != "" || !bytes.Contains(m2.Message, []byte("tenant2")) {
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
			want(t, server, "GET", "/instance/connectionState/node-cloud-valid", "synthetic-meta-access-token", "", 401)
			want(t, server, "GET", "/instance/connectionState/node-cloud-valid", cloudLocal, "", 200)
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
	for _, table := range []string{"instances", "messages", "node_migration_instances", "node_migration_runs", "manager_settings", "storage_executions", "integration_records"} {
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
	opts.ExpectedPlan = ""
	if _, e = db.Exec("UPDATE " + table + ` SET "sessionId"='source-session-one' WHERE "id"='node-db-msg-2'`); e != nil {
		t.Fatal(e)
	}
	if _, e = MigrateNode(ctx, opts); e == nil {
		t.Fatal("cross-tenant message session accepted")
	}
	if _, e = db.Exec("UPDATE " + table + ` SET "sessionId"=NULL WHERE "id"='node-db-msg-2'`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("UPDATE " + pq.QuoteIdentifier(o.schema) + `."Media" SET "instanceId"='ci_node_two' WHERE "id"='node-media-one'`); e != nil {
		t.Fatal(e)
	}
	if _, e = MigrateNode(ctx, opts); e == nil {
		t.Fatal("cross-tenant media accepted")
	}
	if _, e = db.Exec("UPDATE " + pq.QuoteIdentifier(o.schema) + `."Media" SET "instanceId"='ci_node_one' WHERE "id"='node-media-one'`); e != nil {
		t.Fatal(e)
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
	// Source Prisma Media is DATE in PostgreSQL, TIMESTAMP in MySQL.
	v = strings.ReplaceAll(v, "`createdAt` date)", "`createdAt` timestamp)")
	v = strings.ReplaceAll(v, "'application/pdf','2026-01-01')", "'application/pdf','2026-01-01 12:34:56')")
	return v
}
func TestNodeMigrationMySQLSource(t *testing.T) {
	src, _ := mysqlFixture(t)
	cfg, _, e := mysqlConnection(src)
	if e != nil {
		t.Fatal(e)
	}
	cfg.Params["time_zone"] = "'+00:00'"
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
	if plan.Mapped[nodeSpeechTable] != 3 || plan.Adjustments["speechHistoryRequiresRecovery"] != 3 || plan.Unmapped[nodeSpeechTable+".nonterminalOrUnscoped"] != 2 || plan.Mapped["Media"] != 1 || plan.Adjustments["mediaBytesRequireRecovery"] != 1 || plan.Unmapped["Message.sessionId"] != 0 || plan.Mapped["Template"] != 1 || plan.Mapped["IntegrationSession"] != 2 || plan.Adjustments["integrationSnapshotRequiresVerification"] != 3 || plan.Mapped["ManagerOptionalServiceSetting"] != 1 || plan.Mapped["ManagerEmbeddingSetting"] != 1 || plan.Mapped["StorageCleanupPolicy"] != 1 || plan.Mapped["StorageCleanupExecution"] != 2 || plan.Unmapped["StorageCleanupExecution.unsupportedProvider"] != 1 || plan.Adjustments["managerSettingsRequireReview"] != 3 || plan.Adjustments["cleanupExecutionInterrupted"] != 1 || plan.SourceProvider != "mysql" || plan.Mapped["OpenaiCreds"] != 1 || plan.Mapped["N8n"] != 1 || plan.Adjustments["botFallbackNotMapped"] != 1 || plan.Mapped["Chatwoot"] != 1 || plan.Mapped["MetaCompatibility"] != 2 || plan.Adjustments["chatwootRequiresSecretAndInboxValidation"] != 1 || plan.Adjustments["metaCompatibilityRequiresActivation"] != 1 || plan.Mapped["Instance"] != 3 || plan.Mapped["Message"] != 3 || plan.Adjustments["metaBusinessLocalTokenRotated"] != 1 || plan.Adjustments["metaBusinessRequiresVerification"] != 1 || plan.Unmapped["Instance.unsupportedProvider"] != 1 || plan.Adjustments["duplicateReceiptStatusCoalesced"] != 1 {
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
	assertImportedManager(t, s)
	assertImportedIntegration(t, s, "2026-01-01T12:34:56Z")
	assertNodeSpeechHistory(t, s)
	assertImportedMessageSession(t, s)
	m, e := s.Message("ci_node_one", "MSG-ONE", "5571999999999@s.whatsapp.net")
	if e != nil || m.SessionID != "source-session-one" || !bytes.Contains(m.Message, []byte("9007199254740997")) {
		t.Fatal("MySQL source JSON precision or session link lost")
	}
	token, e := s.Token("ci_node_one")
	if e != nil || token != "synthetic-node-token-one" {
		t.Fatal("MySQL source token mismatch")
	}
	meta, x := s.metaGet("ci_cloud_valid")
	local, x2 := s.Token("ci_cloud_valid")
	if x != nil || x2 != nil || meta.Active || meta.Token != "synthetic-meta-access-token" || local == meta.Token || local == "" {
		t.Fatal("MySQL official Meta credential separation mismatch")
	}
	var cipher string
	if e = s.db.QueryRow("SELECT cipher FROM chatwoot_config WHERE instance_id=?", "ci_node_one").Scan(&cipher); e != nil || strings.Contains(cipher, "synthetic-chatwoot-token") {
		t.Fatal("MySQL source Chatwoot credential not protected")
	}
	raw, e := s.openValue("cw:ci_node_one", cipher)
	var cw Object
	if e != nil || json.Unmarshal([]byte(raw), &cw) != nil || cw["enabled"] != false || cw["sourceEnabled"] != true || cw["signMsg"] != true || str(cw, "token") != "synthetic-chatwoot-token" {
		t.Fatal("MySQL source Chatwoot config mismatch")
	}
}

func assertImportedMessageSession(t *testing.T, s *Store) {
	t.Helper()
	link, e := s.integrationRecord("ci_node_one", historicalMessageSessionRecord, "node-db-msg-1")
	if e != nil || str(link, "sourceSessionId") != "source-session-one" || str(asObject(link["key"]), "id") != "MSG-ONE" || !boolv(link, "historical") {
		t.Fatal("immutable source message/session link lost")
	}
	if _, e = s.integrationRecord("ci_node_two", historicalMessageSessionRecord, "node-db-msg-1"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("cross instance session link exposed")
	}
}
