package connect

import (
	voipAudio "connect-api-go/internal/voip/audio"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// Legacy settings cannot re-enable an external provider, and the internal
// facade remains a single service over the paired WhatsMeow session.
func TestCloudInternalScope(t *testing.T) {
	t.Setenv("META_BUSINESS_ENABLED", "true")
	t.Setenv("WA_BUSINESS_VERSION", "v27.0")
	t.Setenv("META_INSTANCES_JSON", `{"legacy":{"accessToken":"fixture-only"}}`)
	t.Setenv("META_WEBHOOK_APP_SECRET", "synthetic")
	t.Setenv("WA_BUSINESS_TOKEN_WEBHOOK", "synthetic")
	s, f, _ := graphFixture(t)
	// Even an obsolete installer-generated false flag cannot disable the native API.
	t.Setenv("META_COMPAT_ENABLED", "false")
	if _, e := s.metaHTTPRequest(context.Background(), "GET", "/fixture", "fixture-only", "", nil); !errors.Is(e, ErrUnsupported) {
		t.Fatal("external HTTP transport still available")
	}
	s.metaRequest = func(context.Context, string, string, string, string, io.Reader) (Object, error) {
		t.Fatal("external provider requested")
		return nil, ErrUnsupported
	}
	want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"legacy","integration":"WHATSAPP-BUSINESS","token":"legacy-token","number":"12345678901","businessId":"98765432101","metaAccessToken":"fixture-only"}`, 501)
	want(t, s, "GET", "/webhook/meta?hub.mode=subscribe&hub.verify_token=synthetic&hub.challenge=123", "", "", 501)
	want(t, s, "POST", "/webhook/meta", "", "{}", 501)
	graphPOST(t, s, "one-token", `{"messaging_product":"whatsapp","to":"5511999997777","type":"text","text":{"body":"fixture"}}`, 200)
	want(t, s, "POST", "/localTemplate/create/one", "one-token", `{"name":"pedido","language":"pt_BR","components":[{"type":"BODY","text":"Pedido {{1}}"}]}`, 201)
	catalog := graphFixtureRequest(t, s, "GET", "/graph/v27.0/5511999991234/message_templates", "one-token", "", 200)
	if str(asObject(catalog["connect_api"]), "source") != "connectapi_local" {
		t.Fatal("local catalog contract lost")
	}
	request := `{"to":"5511999997777","type":"template","template":{"name":"pedido","language":{"code":"pt_BR"},"connect_api_version":1,"components":[{"type":"body","parameters":[{"type":"text","text":"123"}]}]}}`
	result := graphPOST(t, s, "one-token", request, 200)
	if str(asObject(asObject(result["connect_api"])["template"]), "source") != "connectapi_local" || len(f.ops) != 2 || f.ops[1] != "sendText" || f.sent[1].Text != "Pedido 123" {
		t.Fatal("template did not use local renderer/transport")
	}
	graphPOST(t, s, "one-token", strings.Replace(request, `"connect_api_version":1`, `"connect_api_version":2`, 1), 409)
}
func TestNativeVoIPDefault(t *testing.T) {
	t.Setenv("CONNECT_NATIVE_VOIP_ENABLED", "")
	t.Setenv("ZAPO_VOIP_ENABLED", "")
	if nativeVoIPConfigured() != voipAudio.Available() {
		t.Fatal("default must reflect actual bundled codec")
	}
	t.Setenv("CONNECT_NATIVE_VOIP_ENABLED", "false")
	if nativeVoIPConfigured() {
		t.Fatal("explicit opt-out ignored")
	}
}

func TestDeviceNameDefaultAndCustom(t *testing.T) {
	for input, want := range map[string]string{"": "Connect|API", "  ERP Local  ": "ERP Local", "wrong\nname": "Connect|API", strings.Repeat("a", 65): "Connect|API"} {
		if got := DeviceName(input); got != want {
			t.Fatalf("name %q != %q", got, want)
		}
	}
}

func TestNativeDefaultsAndExternalIsolation(t *testing.T) {
	for _, key := range []string{"WEBSOCKET_ENABLED", "FINDHUB_NATIVE_ENABLED", "SPEECH_ENABLED", "TRANSCRIPTION_ENABLED", "DICTATION_ENABLED", "SPEECH_OPENAI_API_KEY", "SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON", "PUSHER_ENABLED", "RABBITMQ_ENABLED", "SQS_ENABLED", "S3_ENABLED"} {
		t.Setenv(key, "")
	}
	t.Setenv("SPEECH_PROVIDER", "openai")
	if !externalEnabled("websocket") || !nativeFindHubEnabled() {
		t.Fatal("native resources require opt-in")
	}
	enabled, _, _, ready := speechConfig()
	if !enabled || ready {
		t.Fatal("speech capability must be present without pretending credentials configured")
	}
	for _, p := range []string{"pusher", "rabbitmq", "sqs"} {
		if externalEnabled(p) {
			t.Fatal("external provider enabled by default", p)
		}
	}
	if s3Enabled() {
		t.Fatal("external storage enabled by default")
	}
	t.Setenv("WEBSOCKET_ENABLED", "false")
	t.Setenv("FINDHUB_NATIVE_ENABLED", "false")
	t.Setenv("SPEECH_ENABLED", "false")
	enabled, _, _, _ = speechConfig()
	if externalEnabled("websocket") || !nativeFindHubEnabled() || enabled {
		t.Fatal("optional feature opt-out or mandatory native Find Hub invariant violated")
	}
}
