package connect

import (
	"encoding/json"
	"fmt"
	"testing"

	"go.mau.fi/whatsmeow/types"
)

func TestContactQueryNative(t *testing.T) {
	j1 := types.NewJID("123456789", types.DefaultUserServer)
	j2 := types.NewJID("123456790", types.GroupServer)
	j3 := types.NewJID("123456791", types.DefaultUserServer)
	all := map[types.JID]types.ContactInfo{j1: {PushName: "Ana"}, j2: {FullName: "Grupo"}, j3: {}}
	q, e := parseContactQuery(Object{})
	if e != nil {
		t.Fatal(e)
	}
	r := nativeContactRows("inst", all, q)
	if len(r) != 3 || r[0]["isSaved"] != true || r[0]["type"] != "contact" || r[1]["type"] != "group" || r[1]["isGroup"] != true || r[2]["type"] != "group_member" || r[2]["isSaved"] != false || r[2]["pushName"] != nil || r[0]["instanceId"] != "inst" || r[0]["createdAt"] != nil {
		t.Fatalf("native projection mismatch: %#v", r)
	}
	q, e = parseContactQuery(Object{"where": Object{"remoteJid": "123456789", "pushName": "Ana"}})
	if e != nil || len(nativeContactRows("inst", all, q)) != 1 {
		t.Fatal("native filter failed", e)
	}
	q, e = parseContactQuery(Object{"offset": 1, "page": 2})
	if e != nil || len(nativeContactRows("inst", all, q)) != 1 || nativeContactRows("inst", all, q)[0]["type"] != "group" {
		t.Fatal("native paging", e)
	}
	for _, b := range []Object{
		{"where": Object{"unknown": "a"}}, {"where": "x"}, {"where": Object{"id": 1}},
		{"offset": -1}, {"offset": 1.5}, {"offset": 1000001}, {"page": 2}, {"offset": 1000000, "page": 1000000},
	} {
		if _, e := parseContactQuery(b); e == nil {
			t.Fatalf("invalid query accepted: %#v", b)
		}
	}
}

func TestContactQuerySQLite(t *testing.T) {
	s, _ := setup(t)
	assertContactQueryContract(t, s)
}
func TestContactQueryPostgres(t *testing.T) {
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
	assertContactQueryContract(t, s)
}
func TestContactQueryMySQL(t *testing.T) {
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
	assertContactQueryContract(t, s)
}
func assertContactQueryContract(t *testing.T, s *Server) {
	t.Helper()
	create(t, s, "contact-one", "contact-one-token")
	create(t, s, "contact-two", "contact-two-token")
	a, e := s.store.Get("contact-one")
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.store.Get("contact-two")
	if e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{a.ID, b.ID} {
		if _, e := s.store.db.Exec("INSERT INTO node_migration_instances(instance_id,source_provider,source_state) VALUES(?,?,?)", id, "node", "close"); e != nil {
			t.Fatal(e)
		}
	}
	put := func(inst, jid, id string, name, pic any) {
		t.Helper()
		row := Object{"id": id, "instanceId": inst, "remoteJid": jid, "pushName": name, "profilePicUrl": pic, "createdAt": "2025-01-01T00:00:00Z", "metadataSource": "node-migration-snapshot", "isGroup": false, "type": "contact"}
		raw, _ := json.Marshal(row)
		n, _ := name.(string)
		if _, e := s.store.db.Exec("INSERT INTO node_contact_metadata(instance_id,remote_jid,source_id,push_name,body) VALUES(?,?,?,?,?)", inst, jid, id, n, string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	put(a.ID, "123456789@s.whatsapp.net", "source-A", "Ana", nil)
	put(a.ID, "123456790@g.us", "source-G", nil, nil)
	put(a.ID, "123456791@s.whatsapp.net", "source-M", nil, nil)
	put(a.ID, "123456792@s.whatsapp.net", "source-P", nil, "fixture-profile")
	put(a.ID, "123456793@s.whatsapp.net", "source-a", "ana", nil)
	put(b.ID, "123456789@s.whatsapp.net", "foreign", "OTHER-TENANT", nil)
	find := func(body string) []Object {
		t.Helper()
		raw := want(t, s, "POST", "/chat/findContacts/contact-one", "contact-one-token", body, 200)
		var rows []Object
		if e := json.Unmarshal(raw, &rows); e != nil {
			t.Fatal(e)
		}
		for _, r := range rows {
			if r["instanceId"] != a.ID || str(r, "pushName") == "OTHER-TENANT" {
				t.Fatal("tenant leak")
			}
		}
		return rows
	}
	r := find("{}")
	if len(r) != 5 || r[0]["type"] != "contact" || r[0]["isSaved"] != true || r[1]["type"] != "group" || r[1]["isGroup"] != true || r[2]["type"] != "group_member" || r[2]["isSaved"] != false || r[3]["isSaved"] != true || r[3]["type"] != "contact" || r[0]["metadataSource"] != "node-migration-snapshot" {
		t.Fatalf("historical projection mismatch %#v", r)
	}
	for _, q := range []string{`{"where":{"remoteJid":"123456789"}}`, `{"where":{"id":"source-A"}}`, `{"where":{"pushName":"Ana"}}`} {
		r = find(q)
		if len(r) != 1 || r[0]["id"] != "source-A" {
			t.Fatalf("filter %s returned %#v", q, r)
		}
	}
	if len(find(`{"where":{"id":"123456789@s.whatsapp.net"}}`)) != 0 {
		t.Fatal("JID confused with source database ID")
	}
	for n := 0; n < 210; n++ {
		put(a.ID, fmt.Sprintf("555%09d@s.whatsapp.net", n), fmt.Sprintf("contact-%03d", n), "Bulk", nil)
	}
	if len(find(`{"offset":200,"page":1}`)) != 200 || len(find(`{"offset":200,"page":2}`)) != 15 || len(find("{}")) != 215 {
		t.Fatal("pagination truncated")
	}
	if len(find(`{"where":{"pushName":"Bulk"},"offset":200,"page":2}`)) != 10 {
		t.Fatal("filter must precede paging")
	}
	want(t, s, "POST", "/chat/findContacts/contact-one", "contact-two-token", `{}`, 401)
	want(t, s, "POST", "/chat/findContacts/contact-one", "contact-one-token", `{"offset":-1}`, 400)
	want(t, s, "POST", "/chat/findContacts/contact-one", "contact-one-token", `{"page":2}`, 400)
}
