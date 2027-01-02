package connect

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func assertImportedIntegration(t *testing.T, s *Store, expectedMediaDate string) {
	t.Helper()
	template, e := s.integrationRecord("ci_cloud_valid", officialTemplateRecord, "123456789123")
	if e != nil || str(template, "id") != "source-template" || str(template, "webhookUrl") != "https://fixture.invalid/template?secret=synthetic-template-hook" || str(asObject(template["template"]), "status") != "PENDING" || !boolv(template, "activationRequired") {
		t.Fatal("official template history lost")
	}
	session, e := s.integrationRecord("ci_node_one", historicalBotSessionRecord, "source-session-one")
	b, _ := json.Marshal(session)
	if e != nil || !boolv(session, "historical") || str(session, "status") != "opened" || !bytes.Contains(b, []byte("9007199254740997")) || str(asObject(session["context"]), "secret") != "synthetic-session-context" {
		t.Fatal("session history not preserved")
	}
	session2, e := s.integrationRecord("ci_node_one", historicalBotSessionRecord, "source-session-two")
	if e != nil || str(session2, "status") != "paused" || str(session2, "botId") != "deleted-bot" {
		t.Fatal("multiple historical sessions coalesced")
	}
	if _, e = s.integrationRecord("ci_node_two", historicalBotSessionRecord, "source-session-one"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("cross instance history exposed")
	}
	media, e := s.integrationRecord("ci_node_one", historicalMediaRecord, "node-media-one")
	if e != nil || str(media, "fileName") != "synthetic/private-fixture.pdf" || str(media, "createdAt") != expectedMediaDate || str(media, "messageId") != "node-db-msg-1" || media["bytesRecovered"] != false || !boolv(media, "historical") {
		t.Fatal("media metadata not retained or bytes fabricated")
	}
	if _, e = s.integrationRecord("ci_node_two", historicalMediaRecord, "node-media-one"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("cross tenant media exposed")
	}
	var active int
	if e = s.db.QueryRow("SELECT count(*) FROM media_objects").Scan(&active); e != nil || active != 0 {
		t.Fatal("metadata treated as restored media bytes")
	}
	var n int
	if e = s.db.QueryRow("SELECT count(*) FROM bot_sessions").Scan(&n); e != nil || n != 0 {
		t.Fatal("historical bot resumed")
	}
	var c string
	if e = s.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?", "ci_node_one", historicalBotSessionRecord, "source-session-one").Scan(&c); e != nil || strings.Contains(c, "synthetic-session-context") {
		t.Fatal("context not encrypted")
	}
}
func TestNodeIntegrationRecordsSafeHistory(t *testing.T) {
	t.Setenv("DATABASE_PROVIDER", "sqlite")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	t.Setenv("DATABASE_SCHEMA", "")
	s, e := OpenStore(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, i := range []string{"ci_cloud_valid", "ci_node_one", "ci_node_two"} {
		if e = s.Insert(Instance{ID: i, Name: i, Created: nowISO(), Integration: "WHATSAPP-WHATSMEOW", TokenHash: digest("token" + i)}, "token"+i, Object{}, Webhook{}); e != nil {
			t.Fatal(e)
		}
	}
	report := &NodeMigrationReport{Adjustments: map[string]int64{}}
	v := newNodeValidator(report)
	v.instances["ci_cloud_valid"] = true
	v.instances["ci_node_one"] = true
	rows := []struct{ table, raw string }{
		{"Template", `{"id":"source-template","instanceId":"ci_cloud_valid","templateId":"123456789123","name":"fixture_template","template":{"id":"123456789123","status":"PENDING"},"webhookUrl":"https://fixture.invalid/template?secret=synthetic-template-hook","createdAt":"2026-01-01T00:00:00","updatedAt":"2026-01-02T00:00:00"}`},
		{"IntegrationSession", `{"id":"source-session-one","instanceId":"ci_node_one","sessionId":"remote-session","remoteJid":"5571999999999@s.whatsapp.net","pushName":"Fixture","status":"opened","awaitUser":true,"context":{"secret":"synthetic-session-context","big":9007199254740997},"type":"n8n","createdAt":"2026-01-01T00:00:00","updatedAt":"2026-01-02T00:00:00","parameters":{"field":"example"},"botId":"n8n-one"}`},
		{"IntegrationSession", `{"id":"source-session-two","instanceId":"ci_node_one","sessionId":"remote-session","remoteJid":"5571999999999@s.whatsapp.net","status":"paused","awaitUser":false,"context":null,"type":"n8n","createdAt":null,"updatedAt":"2026-01-02T00:00:00","parameters":null,"botId":"deleted-bot"}`},
		{"Message", `{"id":"node-db-msg-1","instanceId":"ci_node_one","key":{"id":"MSG-ONE","remoteJid":"5571999999999@s.whatsapp.net","fromMe":true},"messageType":"conversation","message":{"conversation":"fixture"},"messageTimestamp":1700000000,"sessionId":"source-session-one","sessionInstance":"ci_node_one"}`},
		{"Media", `{"id":"node-media-one","instanceId":"ci_node_one","messageId":"node-db-msg-1","fileName":"synthetic/private-fixture.pdf","type":"document","mimetype":"application/pdf","createdAt":"2026-01-01","parentInstance":"ci_node_one","parentKeyId":"MSG-ONE","parentRemoteJid":"5571999999999@s.whatsapp.net"}`},
	}
	tx, e := s.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	for _, r := range rows {
		o := managerFixtureRow(t, r.raw)
		if e = v.validate(r.table, o); e != nil {
			t.Fatal(e)
		}
		if e = writeNodeRow(s, tx, r.table, o); e != nil {
			t.Fatal(e)
		}
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	if report.Adjustments["integrationSnapshotRequiresVerification"] != 3 || report.Adjustments["mediaBytesRequireRecovery"] != 1 {
		t.Fatal("partial approval not counted")
	}
	assertImportedIntegration(t, s, "2026-01-01")
	assertImportedMessageSession(t, s)
	// History-sync replacement cannot erase the independently retained link.
	if e = s.SaveMessage("ci_node_one", Message{Key: Object{"id": "MSG-ONE", "remoteJid": "5571999999999@s.whatsapp.net", "fromMe": true}, Message: json.RawMessage(`{"conversation":"later payload"}`), MessageType: "conversation", Timestamp: 1700000000}); e != nil {
		t.Fatal(e)
	}
	assertImportedMessageSession(t, s)

	if e = v.validate(rows[0].table, managerFixtureRow(t, rows[0].raw)); e == nil {
		t.Fatal("duplicate template accepted")
	}
}

func TestNodeMediaAndMessageSessionScope(t *testing.T) {
	row := managerFixtureRow(t, `{"id":"node-media-one","instanceId":"ci_node_one","messageId":"node-db-msg-1","fileName":"doc.pdf","type":"document","mimetype":"application/pdf","createdAt":"2026-01-01T12:34:56Z","parentInstance":"ci_node_one","parentKeyId":"MSG-ONE","parentRemoteJid":"5571999999999@s.whatsapp.net"}`)
	_, _, _, _, date, _, _, e := nodeMediaSnapshot(row)
	if e != nil || date != "2026-01-01T12:34:56Z" {
		t.Fatal("SQL timestamp preservation failed")
	}
	row["parentInstance"] = "ci_node_two"
	if _, _, _, _, _, _, _, e = nodeMediaSnapshot(row); e == nil {
		t.Fatal("cross-tenant media parent")
	}
	message := Object{"sessionId": "source-session-one", "instanceId": "ci_node_one", "sessionInstance": "ci_node_one"}
	if e = validateNodeMessageSession(message); e != nil {
		t.Fatal(e)
	}
	message["sessionInstance"] = "ci_node_two"
	if e = validateNodeMessageSession(message); e == nil {
		t.Fatal("cross-tenant session")
	}
	delete(message, "sessionInstance")
	if e = validateNodeMessageSession(message); e == nil {
		t.Fatal("dangling session")
	}
}
