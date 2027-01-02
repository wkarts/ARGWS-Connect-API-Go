package connect

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
)

func TestMessageQueryContractSQLite(t *testing.T) {
	s, _ := setup(t)
	assertMessageQueryContract(t, s)
}
func TestMessageQueryContractPostgres(t *testing.T) {
	o, dir := pgFixture(t)
	t.Setenv("DATABASE_PROVIDER", o.provider)
	t.Setenv("DATABASE_CONNECTION_URI", o.uri)
	t.Setenv("DATABASE_SCHEMA", o.schema)
	s, e := NewServer(dir, adminKey, "", func(i Instance, emit func(Event)) (Engine, error) {
		return &fakeEngine{state: "close", emit: emit}, nil
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	assertMessageQueryContract(t, s)
}
func TestMessageQueryContractMySQL(t *testing.T) {
	o, dir := mysqlFixture(t)
	t.Setenv("DATABASE_PROVIDER", o.provider)
	t.Setenv("DATABASE_CONNECTION_URI", o.uri)
	t.Setenv("DATABASE_SCHEMA", o.schema)
	s, e := NewServer(dir, adminKey, "", func(i Instance, emit func(Event)) (Engine, error) {
		return &fakeEngine{state: "close", emit: emit}, nil
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	assertMessageQueryContract(t, s)
}

// Contract fixture derived from source channel.service.ts fetchMessages,
// using only local synthetic data, no connection or WhatsApp traffic.
func assertMessageQueryContract(t *testing.T, s *Server) {
	t.Helper()
	create(t, s, "mq-one", "mq-one-token")
	create(t, s, "mq-two", "mq-two-token")
	one, e := s.store.Get("mq-one")
	if e != nil {
		t.Fatal(e)
	}
	two, e := s.store.Get("mq-two")
	if e != nil {
		t.Fatal(e)
	}
	const j1 = "123456789@s.whatsapp.net"
	const j2 = "987654321@s.whatsapp.net"
	put := func(instance, sourceID, key, jid, source, kind, status, participants string, fromMe bool, ts int64) {
		t.Helper()
		m := Message{SourceID: sourceID, Key: Object{"id": key, "remoteJid": jid, "fromMe": fromMe, "participants": participants}, Message: json.RawMessage(`{"large":9007199254740997,"conversation":"fixture"}`), Timestamp: ts, MessageType: kind, Source: source, Status: status}
		if e := s.store.SaveMessage(instance, m); e != nil {
			t.Fatal(e)
		}
	}
	put(one.ID, "db1", "same-key", j1, "android", "conversation", "READ", "group-a", false, 1735689600)
	put(one.ID, "db2", "same-key", j2, "web", "documentMessage", "SERVER_ACK", "group-b", true, 1735689601)
	put(one.ID, "db3", "last-key", j1, "android", "conversation", "DELIVERY_ACK", "group-a", false, 1735689602)
	put(one.ID, "", "go-key", j1, "web", "conversation", "SERVER_ACK", "group-c", true, 1735689603)
	put(two.ID, "db1", "same-key", j1, "android", "conversation", "READ", "group-a", false, 1735689600)
	// A legacy malformed/imported key with string "false" is not a
	// boolean false; verify type-safe matching on all three backends.
	for _, value := range []any{"false", nil} {
		m := Message{Key: Object{"id": fmt.Sprintf("malformed-%v", value), "remoteJid": j1, "fromMe": value, "participants": "group-a"}, Message: json.RawMessage(`{"conversation":"malformed fixture"}`), Timestamp: 1735689600, MessageType: "conversation", Source: "android", Status: "READ"}
		if e := s.store.SaveMessage(one.ID, m); e != nil {
			t.Fatal(e)
		}
	}
	for _, r := range []struct{ instance, key, jid, status string }{{one.ID, "same-key", j1, "READ"}, {one.ID, "same-key", j2, "SERVER_ACK"}, {two.ID, "same-key", j1, "PLAYED"}} {
		if e := s.store.SaveUpdate(r.instance, r.key, r.jid, r.status); e != nil {
			t.Fatal(e)
		}
	}
	media := Object{"instanceId": one.ID, "messageId": "db2", "parentKeyId": "same-key", "parentRemoteJid": j2, "fileName": "fixture.pdf", "mimetype": "application/pdf", "bytesRecovered": false}
	cipher, e := encodeIntegrationRecord(s.store, one.ID, historicalMediaRecord, "media-one", media)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.store.db.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) VALUES(?,?,?,?,?,?,?,?)", one.ID, historicalMediaRecord, "media-one", "db2", "", cipher, "2026-01-01", "2026-01-01"); e != nil {
		t.Fatal(e)
	}
	find := func(body string) (Object, []any) {
		t.Helper()
		// Report the exact repository error on the disposable synthetic
		// fixture without changing the intentionally sanitized HTTP error.
		var input Object
		if err := json.Unmarshal([]byte(body), &input); err != nil {
			t.Fatal(err)
		}
		query, err := parseMessageQuery(input)
		if err != nil {
			t.Fatalf("fixture query %s: %v", body, err)
		}
		if _, err = s.store.findMessagesPage(one.ID, query); err != nil {
			t.Fatalf("backend %s fixture query %s: %v", s.store.db.provider(), body, err)
		}
		raw := want(t, s, "POST", "/chat/findMessages/mq-one", "mq-one-token", body, 200)
		if bytes.Contains(raw, []byte("9007199254740996")) || bytes.Contains(raw, []byte("PLAYED")) || bytes.Contains(raw, []byte(cipher)) {
			t.Fatal("precision or tenant/privacy failure")
		}
		var b Object
		if json.Unmarshal(raw, &b) != nil {
			t.Fatal("invalid response")
		}
		m := asObject(b["messages"])
		return m, m["records"].([]any)
	}
	meta, rows := find(`{"where":{"key":{"id":"same-key"}},"offset":1,"page":2}`)
	if meta["total"] != float64(2) || meta["pages"] != float64(2) || meta["currentPage"] != float64(2) || len(rows) != 1 || asObject(rows[0])["id"] != "db1" {
		t.Fatalf("unstable key pagination: %v", meta)
	}
	receipt := asObject(rows[0])["MessageUpdate"].([]any)
	if len(receipt) != 1 || asObject(receipt[0])["status"] != "READ" {
		t.Fatal("receipt association lost")
	}
	meta, rows = find(`{"where":{"key":{"fromMe":false,"participants":"group-a"},"source":"android","messageType":"conversation","status":"READ","messageTimestamp":{"gte":"2025-01-01T00:00:00Z","lte":"2025-01-01T00:00:01Z"}}}`)
	if meta["total"] != float64(1) || len(rows) != 1 || asObject(rows[0])["id"] != "db1" {
		t.Fatal("mixed filters not applied")
	}
	_, rows = find(`{"where":{"id":"db2","key":{"remoteJid":"987654321@s.whatsapp.net"}}}`)
	if len(rows) != 1 || asObject(asObject(rows[0])["Media"])["fileName"] != "fixture.pdf" {
		t.Fatal("media association missing")
	}
	_, rows = find(`{"where":{"key":{"id":"go-key"}}}`)
	if len(rows) != 1 {
		t.Fatal("missing local message")
	}
	id := str(asObject(rows[0]), "id")
	req, _ := json.Marshal(Object{"where": Object{"id": id}})
	_, rows = find(string(req))
	if id == "" || len(rows) != 1 || str(asObject(rows[0]), "id") != id {
		t.Fatal("local record ID not roundtrippable")
	}
	meta, rows = find(`{"where":{"id":"db1","key":{"fromMe":true}}}`)
	if meta["total"] != float64(0) || meta["pages"] != float64(0) || len(rows) != 0 {
		t.Fatal("wrong fromMe match")
	}
	want(t, s, "POST", "/chat/findMessages/mq-one", "mq-two-token", `{}`, 401)
	want(t, s, "POST", "/chat/findMessages/mq-one", "mq-one-token", `{"where":{"key":{"fromMe":"false"}}}`, 400)
	want(t, s, "POST", "/chat/findMessages/mq-one", "mq-one-token", `{"where":{"messageTimestamp":{"gte":"2025-01-01"}}}`, 400)
	want(t, s, "POST", "/chat/findMessages/mq-one", "mq-one-token", `{"offset":1001}`, 400)
	meta, rows = find(`{"where":{"status":"READ' OR 1=1 --"}}`)
	if meta["total"] != float64(0) || len(rows) != 0 {
		t.Fatal("filter injection")
	}
	// The Manager requests 250 messages. Demonstrate that the query
	// neither clips at 100 nor produces an oversized SQLite OR tree.
	for n := 0; n < 260; n++ {
		put(one.ID, "", fmt.Sprintf("page-%03d", n), j1, "bulk", "conversation", "SERVER_ACK", "", true, 1735689700+int64(n))
	}
	meta, rows = find(`{"where":{"source":"bulk"},"offset":250,"page":1}`)
	if meta["total"] != float64(260) || meta["pages"] != float64(2) || len(rows) != 250 || str(asObject(asObject(rows[0])["key"]), "id") != "page-259" {
		t.Fatal("Manager page truncated")
	}
	meta, rows = find(`{"where":{"source":"bulk"},"offset":250,"page":2}`)
	if len(rows) != 10 || meta["currentPage"] != float64(2) || str(asObject(asObject(rows[0])["key"]), "id") != "page-009" {
		t.Fatal("second Manager page mismatch")
	}

}
