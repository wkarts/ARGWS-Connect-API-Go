package connect

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
)

func TestChatQueryContractSQLite(t *testing.T) {
	s, _ := setup(t)
	assertChatQueryContract(t, s)
}
func TestChatQueryContractPostgres(t *testing.T) {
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
	assertChatQueryContract(t, s)
}
func TestChatQueryContractMySQL(t *testing.T) {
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
	assertChatQueryContract(t, s)
}

func assertChatQueryContract(t *testing.T, s *Server) {
	t.Helper()
	create(t, s, "cq-one", "cq-one-token")
	create(t, s, "cq-two", "cq-two-token")
	one, e := s.store.Get("cq-one")
	if e != nil {
		t.Fatal(e)
	}
	two, e := s.store.Get("cq-two")
	if e != nil {
		t.Fatal(e)
	}
	const j1 = "123456789@s.whatsapp.net"
	const j2 = "987654321@g.us"
	const j3 = "111111111@s.whatsapp.net"
	const media = `{"base64":"private-encoded-fixture","large":9007199254740997,"mediaUrl":"opaque-local-fixture","imageMessage":{"caption":"foto","mediaKey":"private-media-detail"},"videoMessage":{"caption":"video","url":"private-video"},"audioMessage":{"seconds":5,"mediaKey":"private-audio"},"stickerMessage":{"fileSha256":"private-sticker"},"documentMessage":{"caption":"arquivo","name":"fixture.pdf","mimetype":"application/pdf"},"documentWithCaptionMessage":{"caption":"documento","name":"fixture2.pdf","directPath":"private-doc"}}`
	put := func(instance, sourceID, key, jid, name, content string, fromMe bool, ts int64) {
		t.Helper()
		m := Message{SourceID: sourceID, Key: Object{"id": key, "remoteJid": jid, "fromMe": fromMe}, Message: json.RawMessage(content), Timestamp: ts, PushName: name, MessageType: "conversation", SessionID: "session-fixture"}
		if e := s.store.SaveMessage(instance, m); e != nil {
			t.Fatal(e)
		}
	}
	put(one.ID, "db-old", "old", j1, "Mensagem anterior", media, true, 1735689601)
	put(one.ID, "db-new", "new", j1, "Mensagem recente", `{"conversation":"recent"}`, false, 1735689610)
	put(one.ID, "", "gkey", j2, "Membro do grupo", `{"conversation":"group"}`, false, 1735689602)
	put(two.ID, "foreign", "old", j1, "OUTRO-TENANT", `{"conversation":"OUTRO-TENANT"}`, true, 1735689700)
	meta := func(instance, jid, id, name string, ts int64) {
		t.Helper()
		b, _ := json.Marshal(Object{"id": id, "instanceId": instance, "remoteJid": jid, "name": name, "createdAt": "2025-01-01T00:00:00Z", "updatedAt": "2025-01-01T00:00:30.123Z", "metadataSource": "node-migration-snapshot", "unreadMessages": 3})
		if _, e := s.store.db.Exec("INSERT INTO node_chat_metadata(instance_id,remote_jid,updated_ts,body) VALUES(?,?,?,?)", instance, jid, ts, string(b)); e != nil {
			t.Fatal(e)
		}
	}
	person := func(instance, jid, id, name string) {
		t.Helper()
		b, _ := json.Marshal(Object{"id": id, "instanceId": instance, "remoteJid": jid, "pushName": name, "profilePicUrl": "fixture-avatar"})
		if _, e := s.store.db.Exec("INSERT INTO node_contact_metadata(instance_id,remote_jid,source_id,push_name,body) VALUES(?,?,?,?,?)", instance, jid, id, name, string(b)); e != nil {
			t.Fatal(e)
		}
	}
	meta(one.ID, j1, "chat-1", "Chat 1", 1735689630)
	meta(one.ID, j2, "chat-2", "Nome do grupo", 1735689630)
	meta(one.ID, j3, "chat-3", "Sem mensagens", 1735689630)
	person(one.ID, j1, "contact-1", "Contato histórico")
	person(two.ID, j1, "foreign-contact", "OUTRO-TENANT")
	find := func(body string) []any {
		t.Helper()
		var input Object
		if e := json.Unmarshal([]byte(body), &input); e != nil {
			t.Fatal(e)
		}
		q, e := parseChatQuery(input)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = s.store.findChats(one.ID, q); e != nil {
			t.Fatalf("backend %s fixture query %s: %v", s.store.db.provider(), body, e)
		}
		raw := want(t, s, "POST", "/chat/findChats/cq-one", "cq-one-token", body, 200)
		if bytes.Contains(raw, []byte("OUTRO-TENANT")) || bytes.Contains(raw, []byte("private-encoded-fixture")) || bytes.Contains(raw, []byte("private-media-detail")) || bytes.Contains(raw, []byte("9007199254740996")) {
			t.Fatal("tenant isolation, precision or compact projection failed")
		}
		var out []any
		if e = json.Unmarshal(raw, &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
	rows := find(`{}`)
	if len(rows) != 3 || str(asObject(rows[0]), "remoteJid") != j3 || asObject(rows[0])["lastMessage"] != nil {
		t.Fatal("undated historical chat missing")
	}
	row := asObject(rows[1])
	if str(row, "id") != "contact-1" || row["isSaved"] != true || str(row, "pushName") != "Contato histórico" || row["unreadCount"] != float64(3) || str(row, "chatId") != "chat-1" || str(asObject(row["lastMessage"]), "id") != "db-new" {
		t.Fatal("source chat/contact fields lost")
	}
	rows = find(`{"where":{"messageTimestamp":{"gte":"2025-01-01T00:00:01Z","lte":"2025-01-01T00:00:02Z"}}}`)
	if len(rows) != 2 || str(asObject(rows[0]), "remoteJid") != j2 || str(asObject(rows[0]), "pushName") != "Nome do grupo" {
		t.Fatal("date before ranking or group title failed")
	}
	row = asObject(rows[1])
	m := asObject(row["lastMessage"])
	b := asObject(m["message"])
	if str(row, "remoteJid") != j1 || str(m, "id") != "db-old" || str(m, "pushName") != "Você" || str(m, "sessionId") != "session-fixture" || str(b, "mediaUrl") != "opaque-local-fixture" || b["base64"] != nil {
		t.Fatal("dated last message mismatch")
	}
	if str(asObject(b["imageMessage"]), "caption") != "foto" || len(asObject(b["imageMessage"])) != 1 || len(asObject(b["stickerMessage"])) != 0 || len(asObject(b["audioMessage"])) != 1 || str(asObject(b["documentMessage"]), "name") != "fixture.pdf" || len(asObject(b["documentWithCaptionMessage"])) != 2 {
		t.Fatal("compact message semantics mismatch")
	}
	stored, e := s.store.Message(one.ID, "old", j1)
	if e != nil || !bytes.Contains(stored.Message, []byte("private-encoded-fixture")) || !bytes.Contains(stored.Message, []byte("9007199254740997")) {
		t.Fatal("chat query mutated stored media")
	}
	// Exact number, GET, and distinct tenant auth.
	rows = find(`{"where":{"remoteJid":"123456789"}}`)
	if len(rows) != 1 || str(asObject(rows[0]), "remoteJid") != j1 {
		t.Fatal("number normalization failed")
	}
	want(t, s, "GET", "/chat/findChatByRemoteJid/cq-one?remoteJid=123456789", "cq-one-token", "", 200)
	want(t, s, "POST", "/chat/findChats/cq-one", "cq-two-token", `{}`, 401)
	want(t, s, "POST", "/chat/findChats/cq-one", "cq-one-token", `{"where":{"messageTimestamp":{"gte":"2025-01-01"}}}`, 400)
	want(t, s, "POST", "/chat/findChats/cq-one", "cq-one-token", `{"take":1,"offset":1}`, 400)
	want(t, s, "POST", "/chat/findChats/cq-one", "cq-one-token", `{"skip":-1}`, 400)
	// Source and Manager pagination must not silently truncate at 100.
	for n := 0; n < 210; n++ {
		j := fmt.Sprintf("555%09d@s.whatsapp.net", n)
		put(one.ID, "", fmt.Sprintf("page-%03d", n), j, "bulk", `{"conversation":"bulk"}`, false, 1735690000+int64(n))
	}
	rows = find(`{"take":200,"skip":0}`)
	if len(rows) != 200 || str(asObject(asObject(rows[0])["lastMessage"])["key"].(map[string]any), "id") != "page-209" {
		t.Fatal("take truncated")
	}
	rows = find(`{"page":2,"offset":200}`)
	if len(rows) != 13 || str(asObject(asObject(rows[0])["lastMessage"])["key"].(map[string]any), "id") != "page-009" {
		t.Fatal("Manager second page truncated")
	}
	rows = find(`{"skip":200}`)
	if len(rows) != 13 {
		t.Fatal("skip without take failed")
	}
	rows = find(`{}`)
	if len(rows) != 213 {
		t.Fatal("default query silently truncated")
	}
}
