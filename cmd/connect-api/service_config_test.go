package main

import (
	"strings"
	"testing"
)

func TestServiceConfig(t *testing.T) {
	good := `{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","LISTEN_ADDR":"127.0.0.1:8080","AUTO_CONNECT":"false"}`
	if _, e := decodeServiceConfig(strings.NewReader(good)); e != nil {
		t.Fatal(e)
	}
	for _, input := range []string{
		`{"AUTHENTICATION_API_KEY":"short"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","PATH":"unsafe"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","DATABASE_PROVIDER":"postgresql"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","DATA_DIR":"relative"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","LISTEN_ADDR":":0"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","LISTEN_ADDR":":70000"}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","AUTO_CONNECT":false}`,
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","AUTO_CONNECT":"false","AUTO_CONNECT":"true"}`,
		good + "{}",
		good + strings.Repeat(" ", maxServiceConfig),
		`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","AUTO_CONNECT":null}`,
	} {
		if _, e := decodeServiceConfig(strings.NewReader(input)); e == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
}

func TestServiceConfigPatchPreservesSecrets(t *testing.T) {
	old := map[string]string{"AUTHENTICATION_API_KEY": "synthetic-fixture-key", "RABBITMQ_URI": "amqp://secret:secret@host", "S3_SECRET_KEY": "private-synthetic-secret", "META_INSTANCES_JSON": "{\"token\":\"secret\"}", "LISTEN_ADDR": "127.0.0.1:8080"}
	patch, err := decodeServiceFields(strings.NewReader(`{"LISTEN_ADDR":"127.0.0.1:8081"}`))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := mergeServiceConfig(old, patch)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range old {
		if k != "LISTEN_ADDR" && cfg[k] != v {
			t.Fatalf("field %s was lost", k)
		}
	}
	if old["LISTEN_ADDR"] == cfg["LISTEN_ADDR"] {
		t.Fatal("patch not applied")
	}
	if _, err = mergeServiceConfig(old, map[string]string{"DATA_DIR": "new"}); err == nil {
		t.Fatal("implicit data migration allowed")
	}
	if _, err = mergeServiceConfig(old, map[string]string{"AUTHENTICATION_API_KEY": ""}); err == nil {
		t.Fatal("empty key accepted")
	}
	info := serviceConfigInfo(cfg)["fields"].(map[string]string)
	for _, k := range []string{"AUTHENTICATION_API_KEY", "RABBITMQ_URI", "S3_SECRET_KEY", "META_INSTANCES_JSON"} {
		if _, ok := info[k]; ok {
			t.Fatalf("secret %s exposed", k)
		}
	}
	if info["LISTEN_ADDR"] != "127.0.0.1:8081" {
		t.Fatal("safe field unavailable")
	}
}

func TestServiceDatabaseConfiguration(t *testing.T) {
	good := `{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","DATABASE_PROVIDER":"postgresql","DATABASE_CONNECTION_URI":"postgresql://fixture:secret@db/connect?sslmode=require","DATABASE_SCHEMA":"connect_api_go"}`
	cfg, e := decodeServiceConfig(strings.NewReader(good))
	if e != nil {
		t.Fatal(e)
	}
	info := serviceConfigInfo(cfg)["fields"].(map[string]string)
	if info["DATABASE_PROVIDER"] != "postgresql" || info["DATABASE_SCHEMA"] != "connect_api_go" || info["DATABASE_CONNECTION_URI"] != "" || strings.Contains(strings.Join([]string{info["DATABASE_PROVIDER"], info["DATABASE_SCHEMA"]}, " "), "secret") {
		t.Fatal("database configuration visibility")
	}
	if _, e = mergeServiceConfig(cfg, map[string]string{"DATABASE_PROVIDER": "sqlite", "DATABASE_CONNECTION_URI": "", "DATABASE_SCHEMA": ""}); e == nil {
		t.Fatal("implicit storage migration accepted")
	}
	if _, e = mergeServiceConfig(cfg, map[string]string{"DATABASE_SCHEMA": "other"}); e == nil {
		t.Fatal("schema change accepted")
	}
	if _, e = mergeServiceConfig(cfg, map[string]string{"DATABASE_CONNECTION_URI": "postgresql://fixture:new-secret@db/connect?sslmode=require"}); e != nil {
		t.Fatal("credential rotation blocked")
	}
}

func TestServiceMySQLConfiguration(t *testing.T) {
	cfg, e := decodeServiceConfig(strings.NewReader(`{"AUTHENTICATION_API_KEY":"synthetic-fixture-key","DATABASE_PROVIDER":"mysql","DATABASE_CONNECTION_URI":"mysql://fixture:secret@db/connect_go?tls=true","DATABASE_SCHEMA":"connect_go"}`))
	if e != nil {
		t.Fatal(e)
	}
	fields := serviceConfigInfo(cfg)["fields"].(map[string]string)
	if fields["DATABASE_PROVIDER"] != "mysql" || fields["DATABASE_SCHEMA"] != "connect_go" || fields["DATABASE_CONNECTION_URI"] != "" {
		t.Fatal("MySQL metadata/configuration exposed")
	}
	if _, e = mergeServiceConfig(cfg, map[string]string{"DATABASE_PROVIDER": "sqlite", "DATABASE_SCHEMA": "", "DATABASE_CONNECTION_URI": ""}); e == nil {
		t.Fatal("implicit database migration accepted")
	}
}

func TestServiceNativeCallsConfiguration(t *testing.T) {
	old := map[string]string{"AUTHENTICATION_API_KEY": "fixture-key-only-1234", "DATA_DIR": "/", "CONNECT_NATIVE_VOIP_ENABLED": "false", "ZAPO_VOIP_ENABLED": "true"}
	// Use the platform's working directory path rather than relying on '/'.
	delete(old, "DATA_DIR")
	cfg, e := mergeServiceConfig(old, map[string]string{"CONNECT_NATIVE_VOIP_ENABLED": "true"})
	if e != nil {
		t.Fatal(e)
	}
	fields := serviceConfigInfo(cfg)["fields"].(map[string]string)
	if fields["CONNECT_NATIVE_VOIP_ENABLED"] != "true" || fields["ZAPO_VOIP_ENABLED"] != "true" {
		t.Fatal("safe feature flags not returned")
	}
	if _, e = mergeServiceConfig(cfg, map[string]string{"CONNECT_NATIVE_VOIP_ENABLED": "maybe"}); e == nil {
		t.Fatal("invalid flag accepted")
	}
}

func TestServiceNativeDefaultsAndDeviceReset(t *testing.T) {
	fields := serviceConfigInfo(nil)["fields"].(map[string]string)
	for _, key := range []string{"AUTO_CONNECT", "SPEECH_ENABLED", "DICTATION_ENABLED", "WEBSOCKET_ENABLED", "CONNECT_NATIVE_VOIP_ENABLED", "META_COMPAT_ENABLED"} {
		if fields[key] != "true" {
			t.Fatal("missing native default", key)
		}
	}
	if fields["WHATSAPP_DEVICE_NAME"] != "Connect|API" {
		t.Fatal("code default device name not surfaced")
	}
	old := map[string]string{"AUTHENTICATION_API_KEY": "fixture-key-only-1234", "WHATSAPP_DEVICE_NAME": "Custom ERP", "META_COMPAT_ENABLED": "false", "SPEECH_ENABLED": "false", "AUTO_CONNECT": "false"}
	cfg, e := mergeServiceConfig(old, map[string]string{"WHATSAPP_DEVICE_NAME": "", "META_COMPAT_ENABLED": "false"})
	if e != nil {
		t.Fatal(e)
	}
	fields = serviceConfigInfo(cfg)["fields"].(map[string]string)
	if fields["WHATSAPP_DEVICE_NAME"] != "Connect|API" || fields["META_COMPAT_ENABLED"] != "true" || fields["SPEECH_ENABLED"] != "false" || fields["AUTO_CONNECT"] != "false" {
		t.Fatal("legacy Cloud flag or optional opt-out/device reset incorrect")
	}
}

func TestSessionRestoreDefault(t *testing.T) {
	for input, want := range map[string]bool{"": true, " TRUE ": true, "false": false, " FALSE ": false, "invalid": false} {
		if got := autoConnectEnabled(input); got != want {
			t.Fatalf("AUTO_CONNECT %q = %t", input, got)
		}
	}
}

func TestRetiredServiceFieldsRemainInert(t *testing.T) {
	cfg, err := decodeServiceConfig(strings.NewReader(`{"AUTHENTICATION_API_KEY":"fixture-key-only-1234","FINDHUB_NATIVE_ENABLED":"true","TRACCAR_ENABLED":"true","FINDHUB_UPSTREAM_INSTANCES_JSON":"legacy-fixture"}`))
	if err != nil {
		t.Fatal(err)
	}
	fields := serviceConfigInfo(cfg)["fields"].(map[string]string)
	for _, key := range []string{"FINDHUB_NATIVE_ENABLED", "TRACCAR_ENABLED", "FINDHUB_UPSTREAM_INSTANCES_JSON"} {
		if _, exists := fields[key]; exists {
			t.Fatal("retired feature surfaced")
		}
	}
}
