package connect

import (
	"encoding/json"
	"testing"
)

func TestWebhookPhoneFilters(t *testing.T) {
	vals, err := normalizeWebhookNumbers([]string{"+55 11 99999-0000", "5511999990000@s.whatsapp.net"})
	if err != nil || len(vals) != 1 || vals[0] != "5511999990000" {
		t.Fatal(vals, err)
	}
	p := Object{"event": "messages.upsert", "data": Object{"messages": []Object{{"key": Object{"remoteJid": "5511999990000@s.whatsapp.net"}, "message": "allowed"}, {"key": Object{"remoteJid": "1234567890@lid"}, "message": "blocked"}, {"key": Object{"remoteJid": "group@g.us", "participant": "5511999990000@s.whatsapp.net"}, "message": "blocked"}}, "metadata": "private"}, "unrelated": "private"}
	b, _ := json.Marshal(filterWebhookPayload(p, "MESSAGES_UPSERT", vals))
	var x Object
	_ = json.Unmarshal(b, &x)
	d := x["data"].(map[string]any)
	if len(d["messages"].([]any)) != 1 || d["metadata"] != nil || x["unrelated"] != nil {
		t.Fatal(string(b))
	}
	if filterWebhookPayload(p, "CONNECTION_UPDATE", vals) != nil {
		t.Fatal("non message event leaked")
	}
	old := Webhook{PhoneNumbers: vals, Additional: []Target{{Name: "a", URL: "https://example.com", PhoneNumbers: vals}}}
	targets := []Target{{Name: "a", URL: "https://example.com"}}
	v, e := webhookConfig(old, WebhookInput{Additional: &targets})
	if e != nil || len(v.PhoneNumbers) != 1 || len(v.Additional[0].PhoneNumbers) != 1 {
		t.Fatal(v, e)
	}
	targets[0].Name = "b"
	if _, e = webhookConfig(old, WebhookInput{Additional: &targets}); e == nil {
		t.Fatal("filter silently lost")
	}
	targets[0].PhoneNumbers = []string{}
	v, e = webhookConfig(old, WebhookInput{PhoneNumbers: []string{}, Additional: &targets})
	if e != nil || len(v.PhoneNumbers) != 0 || len(v.Additional[0].PhoneNumbers) != 0 {
		t.Fatal(v, e)
	}
}
