package main

import (
	"bytes"
	"connect-api-go/internal/connect"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
)

const maxServiceConfig = 1 << 20

// Explicit allowlist: never accept PATH, DLL search settings, arbitrary
// environment names. Database options use the same validation as runtime.
var serviceKeys = map[string]bool{
	"AUTHENTICATION_API_KEY": true, "WHATSAPP_DEVICE_NAME": true, "LISTEN_ADDR": true, "DATA_DIR": true, "SERVER_URL": true, "AUTO_CONNECT": true, "DATABASE_PROVIDER": true, "DATABASE_CONNECTION_URI": true, "DATABASE_SCHEMA": true,
	"ALLOW_LEGACY_BAILEYS_ALIAS": true, "CONNECT_NATIVE_VOIP_ENABLED": true, "ZAPO_VOIP_ENABLED": true, "ZAPO_VOIP_MAX_CONCURRENT_CALLS": true, "ALLOWED_PRIVATE_HOSTS": true, "ALLOWED_PROXY_HOSTS": true,
	"SPEECH_ENABLED": true, "DICTATION_ENABLED": true, "SPEECH_PROVIDER": true, "SPEECH_MODEL": true, "SPEECH_OPENAI_API_KEY": true, "SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON": true, "SPEECH_LANGUAGE": true, "TRANSCRIPTION_MAX_AUDIO_BYTES": true, "TRANSCRIPTION_MAX_DECODED_BYTES": true, "TRANSCRIPTION_MAX_DURATION_SECONDS": true, "TRANSCRIPTION_NORMALIZE_TIMEOUT_SECONDS": true, "SPEECH_MAX_CONCURRENT_JOBS": true, "SPEECH_MAX_PENDING_AUDIO_BYTES": true, "SPEECH_MAX_STORED_AUDIO_BYTES": true, "SPEECH_MAX_ACTIVE_AUDIO_BYTES": true,
	"OPERATIONS_AGENT_URL": true, "OPERATIONS_AGENT_TOKEN": true, "CONNECT_BACKUP_TRUSTED_PROXY_IPS": true, "MANAGER_IFRAME_ENABLED": true, "MANAGER_FRAME_ANCESTORS": true,
	"FINDHUB_NATIVE_ENABLED": true, "FINDHUB_UPSTREAM_URL": true, "FINDHUB_UPSTREAM_INSTANCES_JSON": true, "TRACCAR_ENABLED": true, "TRACCAR_ALLOWED_ORIGINS": true, "TRACCAR_URL": true, "TRACCAR_RECEIVER_URL": true, "TRACCAR_TOKEN": true,
	"CHATBOT_ENABLED": true, "CHATBOT_ALLOWED_HOSTS": true, "CHATBOT_ALLOW_HTTP": true, "CHATWOOT_ENABLED": true, "CONNECT_HUB_ENABLED": true,
	"PUSHER_ENABLED": true, "RABBITMQ_ENABLED": true, "RABBITMQ_URI": true, "RABBITMQ_AUTO_DECLARE": true,
	"SQS_ENABLED": true, "SQS_ACCESS_KEY_ID": true, "SQS_SECRET_ACCESS_KEY": true, "SQS_SESSION_TOKEN": true, "SQS_ACCOUNT_ID": true, "SQS_REGION": true, "SQS_ENDPOINT": true,
	"S3_ENABLED": true, "S3_ACCESS_KEY": true, "S3_SECRET_KEY": true, "S3_SESSION_TOKEN": true, "S3_BUCKET": true, "S3_ENDPOINT": true, "S3_PUBLIC_ENDPOINT": true, "S3_REGION": true, "S3_USE_SSL": true, "S3_PORT": true, "S3_SAVE_VIDEO": true,
	"WEBSOCKET_ENABLED": true, "WEBSOCKET_GLOBAL_EVENTS": true, "WEBSOCKET_ALLOWED_ORIGINS": true, "META_BUSINESS_ENABLED": true, "META_INSTANCES_JSON": true, "WA_BUSINESS_VERSION": true, "WA_BUSINESS_TOKEN_WEBHOOK": true, "META_WEBHOOK_APP_SECRET": true, "META_COMPAT_ENABLED": true,
}

func decodeServiceConfig(r io.Reader) (map[string]string, error) {
	values, err := decodeServiceFields(r)
	if err != nil {
		return nil, err
	}
	if err := validateServiceConfig(values); err != nil {
		return nil, err
	}
	return values, nil
}

func decodeServiceFields(r io.Reader) (map[string]string, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxServiceConfig+1))
	if err != nil || len(raw) > maxServiceConfig {
		return nil, errors.New("service configuration exceeds maximum size or cannot be read")
	}
	defer clear(raw)
	d := json.NewDecoder(bytes.NewReader(raw))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return nil, errors.New("service configuration must be a JSON object")
	}
	values := map[string]string{}
	for d.More() {
		t, e := d.Token()
		key, ok := t.(string)
		if e != nil || !ok || !serviceKeys[key] {
			return nil, errors.New("unsupported service configuration field")
		}
		if _, ok = values[key]; ok {
			return nil, errors.New("duplicate service configuration field")
		}
		var value *string
		if e = d.Decode(&value); e != nil || value == nil || strings.ContainsRune(*value, 0) {
			return nil, errors.New("invalid service configuration field")
		}
		values[key] = *value
	}
	if t, err = d.Token(); err != nil || t != json.Delim('}') {
		return nil, errors.New("invalid configuration object")
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, errors.New("trailing service configuration content")
	}
	if d.InputOffset() > maxServiceConfig {
		return nil, errors.New("service configuration exceeds maximum size")
	}
	return values, nil
}

func validateServiceConfig(values map[string]string) error {
	for _, key := range []string{"AUTO_CONNECT", "CONNECT_NATIVE_VOIP_ENABLED", "ZAPO_VOIP_ENABLED", "SPEECH_ENABLED", "DICTATION_ENABLED", "WEBSOCKET_ENABLED", "META_COMPAT_ENABLED", "FINDHUB_NATIVE_ENABLED", "CONNECT_HUB_ENABLED", "CHATWOOT_ENABLED", "TRACCAR_ENABLED"} {
		if v := values[key]; v != "" && v != "true" && v != "false" {
			return errors.New("invalid feature enablement")
		}
	}
	for k, bounds := range map[string][2]int64{
		"TRANSCRIPTION_MAX_AUDIO_BYTES": {1, 250 << 20}, "TRANSCRIPTION_MAX_DECODED_BYTES": {32000, 16 << 30},
		"TRANSCRIPTION_MAX_DURATION_SECONDS": {0, 7 * 24 * 3600}, "TRANSCRIPTION_NORMALIZE_TIMEOUT_SECONDS": {10, 3600},
		"SPEECH_MAX_CONCURRENT_JOBS": {1, 32}, "SPEECH_MAX_PENDING_AUDIO_BYTES": {1, 16 << 30}, "SPEECH_MAX_STORED_AUDIO_BYTES": {1, 16 << 30}, "SPEECH_MAX_ACTIVE_AUDIO_BYTES": {1, 16 << 30},
	} {
		if value := values[k]; value != "" {
			n, e := strconv.ParseInt(value, 10, 64)
			if e != nil || n < bounds[0] || n > bounds[1] {
				return errors.New("invalid transcription resource budget: " + k)
			}
		}
	}
	if !connect.ValidDeviceName(values["WHATSAPP_DEVICE_NAME"]) {
		return errors.New("invalid WhatsApp device name")
	}
	if len(values["AUTHENTICATION_API_KEY"]) < 16 {
		return errors.New("administrative API key must contain at least 16 characters")
	}
	if addr := values["LISTEN_ADDR"]; addr != "" {
		_, port, e := net.SplitHostPort(addr)
		n, e2 := strconv.Atoi(port)
		if e != nil || e2 != nil || n < 1 || n > 65535 {
			return errors.New("invalid listener address")
		}
	}
	if dir := values["DATA_DIR"]; dir != "" && !filepath.IsAbs(dir) {
		return errors.New("data directory must be absolute")
	}
	return connect.ValidateDatabaseConfiguration(values["DATABASE_PROVIDER"], values["DATABASE_CONNECTION_URI"], values["DATABASE_SCHEMA"])
}

// The configurator may change a subset of fields; absent values are retained.
// Data directory changes are not an implicit data migration. A separate
// explicit migration must be performed before an existing installation moves.
func mergeServiceConfig(old, patch map[string]string) (map[string]string, error) {
	values := make(map[string]string, len(old)+len(patch))
	for key, value := range old {
		values[key] = value
	}
	for key, value := range patch {
		// Legacy configurators may still send this setting. The internal facade is native.
		if key == "META_COMPAT_ENABLED" {
			continue
		}
		switch key {
		case "META_BUSINESS_ENABLED", "META_INSTANCES_JSON", "WA_BUSINESS_VERSION", "WA_BUSINESS_TOKEN_WEBHOOK", "META_WEBHOOK_APP_SECRET":
			return nil, errors.New("external Meta provider is not supported; use internal Cloud API compatibility")
		}
		if !serviceKeys[key] {
			return nil, errors.New("unsupported service configuration field")
		}
		if key == "DATA_DIR" && old != nil && value != old[key] {
			return nil, errors.New("data directory cannot be changed through settings; migrate and back up separately")
		}
		if old != nil && (key == "DATABASE_PROVIDER" || key == "DATABASE_SCHEMA") {
			prior := old[key]
			if key == "DATABASE_PROVIDER" {
				if prior == "" || prior == "sqlite3" {
					prior = "sqlite"
				}
				if value == "sqlite3" {
					value = "sqlite"
				}
				if prior == "postgres" {
					prior = "postgresql"
				}
				if value == "postgres" {
					value = "postgresql"
				}
			}
			if key == "DATABASE_SCHEMA" && (old["DATABASE_PROVIDER"] == "postgresql" || old["DATABASE_PROVIDER"] == "postgres") && prior == "" {
				prior = "connect_api_go"
			}
			if value != prior {
				return nil, errors.New("database backend or schema cannot be changed through settings; migrate and back up separately")
			}
		}
		values[key] = value
	}
	if err := validateServiceConfig(values); err != nil {
		return nil, err
	}
	return values, nil
}

// Explicit non-secret allowlist rather than a denylist. URI fields can contain credentials.
func serviceConfigInfo(cfg map[string]string) map[string]any {
	fields := map[string]string{}
	for _, key := range []string{"LISTEN_ADDR", "DATA_DIR", "SERVER_URL", "AUTO_CONNECT", "WHATSAPP_DEVICE_NAME", "CONNECT_NATIVE_VOIP_ENABLED", "ZAPO_VOIP_ENABLED", "DATABASE_PROVIDER", "DATABASE_SCHEMA", "ALLOWED_PRIVATE_HOSTS", "S3_ENABLED", "S3_BUCKET", "S3_ENDPOINT", "S3_REGION", "S3_USE_SSL", "S3_PORT", "RABBITMQ_ENABLED", "RABBITMQ_AUTO_DECLARE", "SPEECH_ENABLED", "DICTATION_ENABLED", "SPEECH_PROVIDER", "SPEECH_MODEL", "SPEECH_LANGUAGE", "TRANSCRIPTION_MAX_AUDIO_BYTES", "TRANSCRIPTION_MAX_DECODED_BYTES", "TRANSCRIPTION_MAX_DURATION_SECONDS", "TRANSCRIPTION_NORMALIZE_TIMEOUT_SECONDS", "SPEECH_MAX_CONCURRENT_JOBS", "SPEECH_MAX_PENDING_AUDIO_BYTES", "SPEECH_MAX_STORED_AUDIO_BYTES", "SPEECH_MAX_ACTIVE_AUDIO_BYTES", "WEBSOCKET_ENABLED", "META_COMPAT_ENABLED", "FINDHUB_NATIVE_ENABLED"} {
		if value, ok := cfg[key]; ok {
			// URLs may include userinfo, signed paths or query; do not echo those.
			switch key {
			case "SERVER_URL", "S3_ENDPOINT":
				continue
			}
			fields[key] = value
		}
	}
	for _, key := range []string{"AUTO_CONNECT", "CONNECT_NATIVE_VOIP_ENABLED", "ZAPO_VOIP_ENABLED", "SPEECH_ENABLED", "DICTATION_ENABLED", "WEBSOCKET_ENABLED", "FINDHUB_NATIVE_ENABLED"} {
		if strings.TrimSpace(fields[key]) == "" {
			fields[key] = "true"
		}
	}
	fields["META_COMPAT_ENABLED"] = "true"
	fields["FINDHUB_NATIVE_ENABLED"] = "true"
	fields["WHATSAPP_DEVICE_NAME"] = connect.DeviceName(cfg["WHATSAPP_DEVICE_NAME"])
	return map[string]any{"configured": cfg != nil, "fields": fields, "api_key_configured": len(cfg["AUTHENTICATION_API_KEY"]) >= 16, "speech_openai_key_configured": strings.TrimSpace(cfg["SPEECH_OPENAI_API_KEY"]) != "", "speech_google_json_configured": strings.TrimSpace(cfg["SPEECH_GOOGLE_SERVICE_ACCOUNT_JSON"]) != ""}
}
