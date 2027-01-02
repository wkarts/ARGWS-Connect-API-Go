package connect

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func graphFixture(t *testing.T) (*Server, *fakeEngine, Instance) {
	t.Helper()
	t.Setenv("META_COMPAT_ENABLED", "true")
	s, f := setup(t)
	// No network delivery from synthetic test webhooks.
	s.cancel()
	s.wg.Wait()
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	i, e := s.store.Get("one")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.store.db.Exec("UPDATE instances SET number=? WHERE id=?", "5511999991234", i.ID); e != nil {
		t.Fatal(e)
	}
	i, e = s.store.Get("one")
	if e != nil {
		t.Fatal(e)
	}
	want(t, s, "GET", "/instance/connect/one", "one-token", "", 200)
	f["one"].mu.Lock()
	f["one"].state = "open"
	f["one"].mu.Unlock()
	return s, f["one"], i
}
func graphPOST(t *testing.T, s *Server, token, body string, status int) Object {
	t.Helper()
	req := httptest.NewRequest("POST", "/graph/v20.0/5511999991234/messages", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("Graph status %d, expected %d: %s", w.Code, status, w.Body.String())
	}
	var v Object
	if json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatal("invalid JSON response")
	}
	return v
}
func TestGraphContactsInteractivesMarkReadAndReaction(t *testing.T) {
	s, f, i := graphFixture(t)
	graphPOST(t, s, "one-token", `{"to":"5511999997777","type":"contacts","contacts":[{"name":{"first_name":"Fixture","last_name":"Contact"},"phones":[{"phone":"+55 11 99999-5555"}],"org":{"company":"Fixture Company"},"emails":[{"email":"fixture@example.invalid"}]}]}`, 200)
	graphPOST(t, s, "one-token", `{"to":"5511999997777","type":"interactive","interactive":{"type":"button","body":{"text":"Choose"},"action":{"buttons":[{"type":"reply","reply":{"id":"yes","title":"Yes"}}]}}}`, 200)
	graphPOST(t, s, "one-token", `{"to":"5511999997777","type":"interactive","interactive":{"type":"list","body":{"text":"Choose"},"action":{"button":"Options","sections":[{"title":"First","rows":[{"id":"one","title":"One"}]}]}}}`, 200)
	graphPOST(t, s, "one-token", `{"to":"5511999997777","type":"location","location":{"latitude":0,"longitude":0}}`, 200)
	graphPOST(t, s, "one-token", `{"to":"5511999997777","type":"location","location":{"latitude":0}}`, 400)
	graphPOST(t, s, "one-token", `{"to":"5511999997777","type":"interactive","interactive":{"type":"button","action":{"buttons":[{"type":"url","reply":{"id":"none","title":"No"}}]}}}`, 501)
	if len(f.ops) != 4 || f.ops[0] != "sendContact" || f.ops[1] != "sendButtons" || f.ops[2] != "sendList" || f.ops[3] != "sendLocation" {
		t.Fatalf("wrong operation mapping %v", f.ops)
	}
	if str(f.sent[0].Contact[0], "fullName") != "Fixture Contact" || str(f.sent[0].Contact[0], "organization") != "Fixture Company" {
		t.Fatal("contact mapping")
	}
	old := Message{Key: Object{"id": "incoming-fixture", "remoteJid": "5511999997777@s.whatsapp.net", "fromMe": false}, Timestamp: 1730000000, Message: json.RawMessage(`{"conversation":"fixture"}`), MessageType: "conversation"}
	if e := s.store.SaveMessage(i.ID, old); e != nil {
		t.Fatal(e)
	}
	if resp := graphPOST(t, s, "one-token", `{"status":"read","message_id":"incoming-fixture"}`, 200); resp["success"] != true {
		t.Fatal("read acknowledgment")
	}
	graphPOST(t, s, "two-token", `{"status":"read","message_id":"incoming-fixture"}`, 401)
	graphPOST(t, s, "one-token", `{"status":"read","message_id":"unknown"}`, 404)
	graphPOST(t, s, "one-token", `{"to":"5511999997777","type":"reaction","reaction":{"message_id":"incoming-fixture","emoji":""}}`, 200)
	if f.ops[4] != "sendReaction" || boolv(f.sent[4].Key, "fromMe") || str(f.sent[4].Key, "id") != "incoming-fixture" {
		t.Fatal("reaction must use stored direction")
	}
	// Duplicate message IDs across chats inside one tenant are not guessed.
	old.Key["remoteJid"] = "5511999998888@s.whatsapp.net"
	if e := s.store.SaveMessage(i.ID, old); e != nil {
		t.Fatal(e)
	}
	graphPOST(t, s, "one-token", `{"status":"read","message_id":"incoming-fixture"}`, 409)
}

func TestGraphEventContentAndReceiptIdentity(t *testing.T) {
	s, _, i := graphFixture(t)
	want(t, s, "PUT", "/compat/meta/one", "one-token", `{"webhookUrl":"https://fixture.invalid/graph-events"}`, 200)
	m := Message{Key: Object{"id": "media-fixture", "remoteJid": "123456789@lid", "fromMe": false}, Timestamp: 1730000001, Message: json.RawMessage(`{"imageMessage":{"mimetype":"image/png","caption":"fixture image"}}`), MessageType: "imageMessage"}
	s.graphEvent(i, Event{Name: "messages.upsert", Message: &m})
	var raw string
	if e := s.store.db.QueryRow("SELECT payload FROM outbox ORDER BY id DESC LIMIT 1").Scan(&raw); e != nil {
		t.Fatal(e)
	}
	var payload Object
	if json.Unmarshal([]byte(raw), &payload) != nil {
		t.Fatal("webhook invalid")
	}
	contents := asObject(asObject(objectArray(asObject(objectArray(payload["entry"])[0])["changes"])[0])["value"])
	message := asObject(objectArray(contents["messages"])[0])
	if message["from"] != nil || boolv(asObject(message["connect_api"]), "phone_resolved") || str(asObject(message["image"]), "id") != "media-fixture" {
		t.Fatal("unknown LID invented phone or media identity lost")
	}
	m.Key["remoteJidAlt"] = "5511999997777@s.whatsapp.net"
	m.Message = json.RawMessage(`{"locationMessage":{"degreesLatitude":0,"degreesLongitude":1}}`)
	m.MessageType = "locationMessage"
	s.graphEvent(i, Event{Name: "messages.upsert", Message: &m})
	if e := s.store.db.QueryRow("SELECT payload FROM outbox ORDER BY id DESC LIMIT 1").Scan(&raw); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(raw, `"from":"5511999997777"`) || !strings.Contains(raw, `"type":"location"`) {
		t.Fatal("verified alternate address or location lost")
	}
	s.graphEvent(i, Event{Name: "messages.update", Data: []Object{{"key": Object{"id": "receipt-fixture", "remoteJid": "5511999997777@s.whatsapp.net"}, "update": Object{"status": "DELIVERY_ACK", "timestamp": int64(1730000002)}}}})
	if e := s.store.db.QueryRow("SELECT payload FROM outbox ORDER BY id DESC LIMIT 1").Scan(&raw); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(raw, `"status":"delivered"`) || !strings.Contains(raw, `"timestamp":"1730000002"`) || !strings.Contains(raw, `"recipient_id":"5511999997777"`) {
		t.Fatal("provider receipt missing")
	}
	s.graphEvent(i, Event{Name: "messages.update", Data: []Object{{"key": Object{"id": "ignored", "remoteJid": "status@broadcast"}, "update": Object{"status": "READ"}}}})
	var n int
	if e := s.store.db.QueryRow("SELECT count(*) FROM outbox").Scan(&n); e != nil || n != 3 {
		t.Fatalf("unexpected event count %d", n)
	}
}

func TestGraphStatusPrivacyHistoryViewsDelete(t *testing.T) {
	s, f, i := graphFixture(t)
	call := func(method, path, token, body string, expected int) Object {
		t.Helper()
		req := httptest.NewRequest(method, "/graph/v20.0/5511999991234/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != expected {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, expected, w.Body.String())
		}
		var v Object
		if json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal("invalid Graph status JSON")
		}
		return v
	}
	call("POST", "status", "one-token", `{"type":"text","text":{"body":"fixture"},"all_contacts":true,"status_jid_list":["5511999997777"]}`, 501)
	if len(f.sent) != 0 {
		t.Fatal("targeted audience broadened")
	}
	call("POST", "status", "one-token", `{"type":"text","text":{"body":"fixture"}}`, 400)
	if v := call("POST", "status", "one-token", `{"type":"text","text":{"body":"fixture"},"all_contacts":true}`, 200); v["status"] != "published" {
		t.Fatal("publish receipt missing")
	}
	if len(f.ops) != 1 || f.ops[0] != "sendStatus" || !f.sent[0].AllContacts || f.sent[0].Content != "fixture" {
		t.Fatal("status request mapping")
	}
	if e := s.store.StatusView(i.ID, "fixture-status-id", "5511999997777@s.whatsapp.net", 1730000001); e != nil {
		t.Fatal(e)
	}
	if e := s.store.SaveMessage(i.ID, Message{Key: Object{"id": "deleted-status", "remoteJid": "status@broadcast", "fromMe": true}, Message: json.RawMessage(`{"conversation":"old deleted"}`), MessageType: "conversation", Status: "DELETED", Timestamp: 1730000002}); e != nil {
		t.Fatal(e)
	}
	call("GET", "statuses/deleted-status/views", "one-token", "", 404)
	v := call("GET", "statuses?limit=1", "one-token", "", 200)
	if intv(asObject(v["paging"]), "total") != 1 || str(asObject(objectArray(v["data"])[0]), "text") != "fixture" {
		t.Fatal("published history mismatch")
	}
	v = call("GET", "statuses/fixture-status-id/views", "one-token", "", 200)
	if intv(v, "count") != 1 {
		t.Fatal("status views missing")
	}
	call("GET", "statuses/fixture-status-id/views", "two-token", "", 401)
	if v = call("DELETE", "statuses/fixture-status-id", "one-token", "", 200); v["deleted"] != true {
		t.Fatal("status deletion missing")
	}
	call("GET", "statuses/fixture-status-id/views", "one-token", "", 404)
}
