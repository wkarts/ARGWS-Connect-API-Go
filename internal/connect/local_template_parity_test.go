package connect

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestLocalCatalogStrictVersionAndScope(t *testing.T) {
	s, f, i := graphFixture(t)
	page := graphFixtureRequest(t, s, "GET", "/graph/v27.0/5511999991234/message_templates", "one-token", "", 200)
	row := asObject(objectArray(page["data"])[0])
	if str(row, "approval_scope") != "local" || row["official_approval"] != false || str(row, "status") != "APPROVED" {
		t.Fatal("local compatibility status not distinguished from official approval")
	}
	for _, suffix := range []string{"?limit=1&limit=2", "?after=", "?limit="} {
		graphFixtureRequest(t, s, "GET", "/graph/v27.0/5511999991234/message_templates"+suffix, "one-token", "", 400)
	}
	want(t, s, "POST", "/localTemplate/create/one", "one-token", `{"name":"bad_fields","language":"pt_BR","components":[{"type":"BODY","text":"x"}]}{}`, 400)
	base := `{"to":"5511999997777","type":"template","template":{"name":"hello","language":{"code":"pt_BR"}`
	for _, x := range []string{`,"version":0`, `,"version":-1`, `,"version":1.5`, `,"version":"1"`, `,"version":null`, `,"version":1,"connect_api_version":2`} {
		graphPOST(t, s, "one-token", base+x+"}}", 400)
	}
	graphPOST(t, s, "one-token", base+`,"version":2}}`, 409)
	if len(f.ops) != 0 {
		t.Fatal("invalid template reached transport")
	}
	for _, v := range []string{"0", "-1", "1.5", "null", `"1"`} {
		want(t, s, "POST", "/message/sendTemplate/one", "one-token", `{"number":"5511999997777","name":"hello","language":"pt_BR","version":`+v+"}", 400)
	}
	want(t, s, "POST", "/message/sendTemplate/one", "one-token", `{"number":"5511999997777","name":"hello","language":"pt_BR","version":1}`, 201)
	var n int
	if e := s.store.db.QueryRow("SELECT count(*) FROM message_updates WHERE instance_id=? AND status='SERVER_ACK'", i.ID).Scan(&n); e != nil || n != 0 {
		t.Fatal("template invented an ACK")
	}
	if len(f.ops) != 1 {
		t.Fatal("valid template did not reach transport exactly once")
	}
}

func TestNativeQuickReplyGraphWebhook(t *testing.T) {
	s, _, i := graphFixture(t)
	want(t, s, "PUT", "/compat/meta/one", "one-token", `{"webhookUrl":"https://fixture.invalid/graph-events"}`, 200)
	native := &waE2E.InteractiveResponseMessage{Body: &waE2E.InteractiveResponseMessage_Body{Text: proto.String("Sim")}, ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("menu-fixture")}, InteractiveResponseMessage: &waE2E.InteractiveResponseMessage_NativeFlowResponseMessage_{NativeFlowResponseMessage: &waE2E.InteractiveResponseMessage_NativeFlowResponseMessage{Name: proto.String("quick_reply"), ParamsJSON: proto.String(`{"id":"answer-yes","display_text":"Ignored","unrelated":"not forwarded"}`)}}}
	m, e := messageObject("reply-fixture", "5511999997777@s.whatsapp.net", false, "", time.Unix(1730000000, 0), &waE2E.Message{InteractiveResponseMessage: native})
	if e != nil {
		t.Fatal(e)
	}
	s.graphEvent(i, Event{Name: "messages.upsert", Message: &m})
	var raw string
	if e = s.store.db.QueryRow("SELECT payload FROM outbox ORDER BY id DESC LIMIT 1").Scan(&raw); e != nil {
		t.Fatal("actual graph event missing", e)
	}
	var payload Object
	if e = json.Unmarshal([]byte(raw), &payload); e != nil {
		t.Fatal(e)
	}
	contents := asObject(asObject(objectArray(asObject(objectArray(payload["entry"])[0])["changes"])[0])["value"])
	msg := asObject(objectArray(contents["messages"])[0])
	reply := asObject(asObject(msg["interactive"])["button_reply"])
	if str(msg, "type") != "interactive" || str(reply, "id") != "answer-yes" || str(reply, "title") != "Sim" || str(asObject(msg["context"]), "id") != "menu-fixture" || strings.Contains(raw, "not forwarded") {
		t.Fatal("native quick reply lost, fabricated, or exposed arbitrary response fields")
	}
	// Unknown native flow is not silently passed as an official nfm_reply.
	native.GetNativeFlowResponseMessage().Name = proto.String("other_flow")
	m, e = messageObject("reply-other", "5511999997777@s.whatsapp.net", false, "", time.Unix(1730000000, 0), &waE2E.Message{InteractiveResponseMessage: native})
	if e != nil {
		t.Fatal(e)
	}
	var body Object
	_ = json.Unmarshal(m.Message, &body)
	if got := graphWebhookContent("reply-other", body, m.MessageType); got != nil {
		t.Fatal("unsupported flow was fabricated")
	}
}
