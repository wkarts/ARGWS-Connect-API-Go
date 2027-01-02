package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTemplateVersioningAndRenderedSend(t *testing.T) {
	s, f := setup(t)
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	b := want(t, s, "GET", "/localTemplate/find/one", "one-token", "", 200)
	if !bytes.Contains(b, []byte("hello")) {
		t.Fatal("default template missing")
	}
	createBody := `{"name":"invoice","language":"pt_BR","components":[{"type":"BODY","text":"Olá {{1}}, documento {{2}}"}]}`
	want(t, s, "POST", "/localTemplate/create/one", "one-token", createBody, 201)
	want(t, s, "POST", "/localTemplate/create/one", "one-token", createBody, 409)
	want(t, s, "POST", "/localTemplate/create/one", "one-token", `{"name":"invalid","language":"pt_BR","components":[{"type":"BODY","text":"{{2}}"}]}`, 400)
	want(t, s, "POST", "/localTemplate/edit/one", "one-token", `{"name":"invoice","language":"pt_BR","version":1,"enabled":true}`, 200)
	want(t, s, "POST", "/localTemplate/edit/one", "one-token", `{"name":"invoice","language":"pt_BR","version":1,"enabled":true}`, 409)
	f["one"].mu.Lock()
	f["one"].state = "open"
	f["one"].mu.Unlock()
	payload := `{"number":"123456789","name":"invoice","language":"pt_BR","version":2,"components":[{"type":"body","parameters":[{"type":"text","text":"{{2}}"},{"type":"text","text":"fixture"}]}]}`
	b = want(t, s, "POST", "/message/sendTemplate/one", "one-token", payload, 201)
	if !bytes.Contains(b, []byte("rendered_text")) || f["one"].sent[len(f["one"].sent)-1].Text != "Olá {{2}}, documento fixture" {
		t.Fatal("render must substitute exactly once")
	}
	want(t, s, "POST", "/message/sendTemplate/two", "two-token", payload, 404)
	want(t, s, "DELETE", "/localTemplate/delete/one", "one-token", `{"name":"invoice","language":"pt_BR","version":2}`, 200)
	want(t, s, "POST", "/message/sendTemplate/one", "one-token", payload, 409)
}
func TestInteractiveRealProtobufConstruction(t *testing.T) {
	ctx := context.Background()
	r := Request{Title: "Fixture", Buttons: []Object{{"type": "reply", "displayText": "Yes", "id": "id-one"}}}
	m, e := buildInteractive(ctx, nil, r, nil)
	if e != nil {
		t.Fatal(e)
	}
	flow := m.GetViewOnceMessage().GetMessage().GetInteractiveMessage().GetNativeFlowMessage()
	if len(flow.Buttons) != 1 || flow.Buttons[0].GetName() != "quick_reply" {
		t.Fatal("wrong native flow")
	}
	r.Buttons = append(r.Buttons, Object{"type": "url", "displayText": "URL", "url": "https://example.invalid"})
	if _, e = buildInteractive(ctx, nil, r, nil); e == nil {
		t.Fatal("mixed reply and CTA permitted")
	}
	r = Request{Buttons: []Object{{"type": "pix", "currency": "BRL", "keyType": "random", "key": "synthetic-not-a-real-key", "name": "Fixture"}}}
	m, e = buildInteractive(ctx, nil, r, nil)
	if e != nil {
		t.Fatal(e)
	}
	flow = m.GetViewOnceMessage().GetMessage().GetInteractiveMessage().GetNativeFlowMessage()
	if flow.Buttons[0].GetName() != "payment_info" {
		t.Fatal("PIX should be static display")
	}
	var p Object
	if json.Unmarshal([]byte(flow.Buttons[0].GetButtonParamsJSON()), &p) != nil {
		t.Fatal("invalid native payload")
	}
	list := Request{Title: "Fixture", ButtonText: "Choose", Sections: []Object{{"title": "Group", "rows": []any{Object{"rowId": "one", "title": "One"}}}}}
	m, e = buildList(list, nil)
	if e != nil || m.GetListMessage().GetListType() != waE2E.ListMessage_SINGLE_SELECT {
		t.Fatalf("list invalid: %v", e)
	}
	text := Request{StatusType: "text", Content: "synthetic", AllContacts: true, BackgroundColor: "#112233"}
	m, e = buildStatus(ctx, nil, text)
	if e != nil || m.GetExtendedTextMessage().GetBackgroundArgb() != 0xff112233 {
		t.Fatal("status text invalid")
	}
	text.StatusJIDs = []string{"123456789@s.whatsapp.net"}
	if _, e = buildStatus(ctx, nil, text); e == nil {
		t.Fatal("targeted status must never be broadcast to all")
	}
}
func TestProfileSettingsHistoryLabelsAndViews(t *testing.T) {
	s, f := setup(t)
	create(t, s, "one", "one-token")
	want(t, s, "POST", "/settings/set/one", "one-token", `{"groups_ignore":false,"read_messages":true,"always_online":true,"sync_full_history":true,"reject_call":true,"msg_call":"fixture"}`, 201)
	b := want(t, s, "GET", "/settings/find/one", "one-token", "", 200)
	if !bytes.Contains(b, []byte(`"readMessages":true`)) {
		t.Fatal("setting not stored")
	}
	f["one"].emit(Event{Name: "labels.edit", Data: Object{"id": "L1", "name": "Fixture", "color": 1, "deleted": false}})
	b = want(t, s, "GET", "/label/findLabels/one", "one-token", "", 200)
	if !bytes.Contains(b, []byte("L1")) {
		t.Fatal("label event not stored")
	}
	f["one"].emit(Event{Name: "labels.edit", Data: Object{"id": "L1", "deleted": true}})
	b = want(t, s, "GET", "/label/findLabels/one", "one-token", "", 200)
	if bytes.Contains(b, []byte("L1")) {
		t.Fatal("deleted label remained")
	}
	stat := Message{Key: Object{"id": "s1", "remoteJid": "status@broadcast", "fromMe": true}, Message: json.RawMessage(`{"conversation":"fixture"}`), Timestamp: 2, MessageType: "conversation"}
	f["one"].emit(Event{Name: "messages.set", Data: []Message{stat}})
	b = want(t, s, "GET", "/chat/findPublishedStatuses/one", "one-token", "", 200)
	if !bytes.Contains(b, []byte("s1")) {
		t.Fatal("status history missing")
	}
	f["one"].emit(Event{Name: "messages.update", Data: []Object{{"key": Object{"id": "s1", "remoteJid": "status@broadcast"}, "update": Object{"status": "READ", "participant": "123456789@s.whatsapp.net", "timestamp": int64(1760000000)}}}})
	b = want(t, s, "GET", "/chat/findPublishedStatusViews/one/s1", "one-token", "", 200)
	if !bytes.Contains(b, []byte("123456789")) || bytes.Contains(b, []byte("1970")) {
		t.Fatal("view not stored correctly")
	}
	want(t, s, "GET", "/chat/findPublishedStatusViews/one/missing", "one-token", "", 404)
	f["one"].mu.Lock()
	f["one"].state = "open"
	f["one"].mu.Unlock()
	want(t, s, "DELETE", "/chat/deleteStatus/one/s1", "one-token", "", 200)
	want(t, s, "GET", "/chat/findPublishedStatusViews/one/s1", "one-token", "", 404)
}
func TestWebhookBase64ExplicitAndNoToken(t *testing.T) {
	received := make(chan string, 1)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b Object
		_ = json.NewDecoder(r.Body).Decode(&b)
		raw, _ := json.Marshal(b)
		received <- string(raw)
		w.WriteHeader(204)
	}))
	defer remote.Close()
	f := map[string]*fakeEngine{}
	s, e := newContractTestServer(t, t.TempDir(), adminKey, "", func(i Instance, emit func(Event)) (Engine, error) {
		x := &fakeEngine{state: "open", emit: emit}
		f[i.Name] = x
		return x, nil
	}, NewNetwork([]string{"127.0.0.1"}))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	create(t, s, "one", "fixture-instance-token")
	want(t, s, "POST", "/webhook/set/one", "fixture-instance-token", `{"webhook":{"enabled":true,"url":"`+remote.URL+`","base64":true,"events":["MESSAGES_UPSERT"]}}`, 201)
	m := Message{Key: Object{"id": "media1", "remoteJid": "123456789@s.whatsapp.net", "fromMe": false}, Message: json.RawMessage(`{"imageMessage":{}}`), Timestamp: 2, MessageType: "imageMessage"}
	f["one"].emit(Event{Name: "messages.upsert", Data: m, Message: &m})
	select {
	case raw := <-received:
		if !strings.Contains(raw, "c3ludGhldGlj") || strings.Contains(raw, "fixture-instance-token") {
			t.Fatal("bad media payload")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("media webhook timed out")
	}
}
func TestRealWAExplicitNoVoIPCapability(t *testing.T) {
	t.Setenv("CONNECT_NATIVE_VOIP_ENABLED", "false")
	s, e := newContractTestServer(t, t.TempDir(), adminKey, "", nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	create(t, s, "one", "one-token")
	b := want(t, s, "GET", "/call/capabilities/one", "one-token", "", 200)
	if !bytes.Contains(b, []byte(`"audio":false`)) || !bytes.Contains(b, []byte(`"video":false`)) {
		t.Fatal("incorrect VoIP capability")
	}
	want(t, s, "POST", "/call/offer/one", "one-token", `{"number":"123456789"}`, 501)
}
