package connect

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConnectHubNativeBindingContract(t *testing.T) {
	t.Setenv("CONNECT_HUB_ENABLED", "false")
	s, _ := setup(t)
	want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"hub","token":"hub-instance-token","integration":"WHATSAPP-WHATSMEOW","number":"5511999991234","qrcode":false}`, 201)
	raw := want(t, s, "PUT", "/compat/meta/hub", "hub-instance-token", `{"enabled":true,"webhookUrl":"https://hub.example.invalid/webhooks/whatsapp/5511999991234"}`, 200)
	var data Object
	if err := json.Unmarshal(raw, &data); err != nil || str(data, "provider") != "WHATSAPP-WHATSMEOW" || str(data, "phoneNumberId") != "5511999991234" {
		t.Fatalf("binding metadata: %s %v", raw, err)
	}
	raw = want(t, s, "GET", "/connecthub/find/hub", "hub-instance-token", "", 200)
	if err := json.Unmarshal(raw, &data); err != nil || !boolv(data, "nativeWebhookConfigured") || boolv(data, "enabled") {
		t.Fatalf("native and bridge not separate: %s", raw)
	}
	want(t, s, "GET", "/compat/meta/hub", "other-token", "", 401)
}
func TestConnectHubRejectNativeInboxForLegacyBridge(t *testing.T) {
	t.Setenv("CONNECT_HUB_ENABLED", "true")
	t.Setenv("CHATBOT_ALLOWED_HOSTS", "127.0.0.1")
	t.Setenv("CHATBOT_ALLOW_HTTP", "true")
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/accounts/1/inboxes" {
			t.Error("unexpected request", r.URL.Path)
		}
		if r.Header.Get("api_access_token") != "fixture-hub-token" {
			t.Error("missing account token")
		}
		write(w, 200, Object{"payload": []Object{{"id": 2, "name": "Native", "channel_type": "Channel::Whatsapp"}}})
	}))
	defer up.Close()
	s.network = NewNetwork([]string{"127.0.0.1"})
	body := `{"enabled":true,"url":"` + up.URL + `","accountId":"1","token":"fixture-hub-token","inboxId":"2","webhookSecret":"synthetic-webhook-secret"}`
	raw := want(t, s, "POST", "/connecthub/set/one", "one-token", body, 502)
	if strings.Contains(string(raw), "fixture-hub-token") {
		t.Fatal("credential leaked")
	}
}
func TestConnectHubExplicitOptOutWins(t *testing.T) {
	t.Setenv("CHATWOOT_ENABLED", "true")
	t.Setenv("CONNECT_HUB_ENABLED", "false")
	if connectHubEnabled() {
		t.Fatal("explicit false ignored")
	}
	t.Setenv("CONNECT_HUB_ENABLED", "true")
	if !connectHubEnabled() {
		t.Fatal("canonical true ignored")
	}
}
