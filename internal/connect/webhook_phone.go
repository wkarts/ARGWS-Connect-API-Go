package connect

import (
	"encoding/json"
	"regexp"
	"strings"
)

var phoneFormat = regexp.MustCompile(`^\+?[1-9][0-9 ().-]{6,38}$`)
var phoneDigits = regexp.MustCompile(`^[1-9][0-9]{7,14}$`)
var phoneJID = regexp.MustCompile(`^[1-9][0-9]{7,14}@s\.whatsapp\.net$`)

func normalizeWebhookNumbers(values []string) ([]string, error) {
	if len(values) > 100 {
		return nil, bad("At most 100 international phone numbers")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range values {
		raw = strings.TrimSpace(raw)
		if phoneJID.MatchString(raw) {
			raw = strings.TrimSuffix(raw, "@s.whatsapp.net")
		} else if phoneFormat.MatchString(raw) {
			raw = strings.NewReplacer("+", "", " ", "", "(", "", ")", "", "-", "", ".", "").Replace(raw)
		} else {
			return nil, bad("Invalid international phone number")
		}
		if !phoneDigits.MatchString(raw) {
			return nil, bad("Invalid international phone number")
		}
		if !seen[raw] {
			out = append(out, raw)
			seen[raw] = true
		}
	}
	return out, nil
}
func filterWebhookPayload(payload Object, event string, phones []string) Object {
	if len(phones) == 0 {
		return payload
	}
	switch event {
	case "MESSAGES_UPSERT", "MESSAGES_UPDATE", "MESSAGES_DELETE", "SEND_MESSAGE":
	default:
		return nil
	}
	normalized, err := normalizeWebhookNumbers(phones)
	if err != nil {
		return nil
	}
	allowed := map[string]bool{}
	for _, p := range normalized {
		allowed[p] = true
	}
	raw, err := json.Marshal(payload["data"])
	if err != nil {
		return nil
	}
	var data any
	if json.Unmarshal(raw, &data) != nil {
		return nil
	}
	matches := func(v any) bool {
		row, ok := v.(map[string]any)
		if !ok {
			return false
		}
		remote := row["remoteJid"]
		if k, ok := row["key"].(map[string]any); ok && k["remoteJid"] != nil {
			remote = k["remoteJid"]
		}
		jid, ok := remote.(string)
		return ok && phoneJID.MatchString(jid) && allowed[strings.TrimSuffix(jid, "@s.whatsapp.net")]
	}
	rows := func(items []any) []any {
		out := []any{}
		for _, x := range items {
			if matches(x) {
				out = append(out, x)
			}
		}
		return out
	}
	var filtered any
	switch d := data.(type) {
	case []any:
		v := rows(d)
		if len(v) == 0 {
			return nil
		}
		filtered = v
	case map[string]any:
		if batch, ok := d["messages"].([]any); ok {
			v := rows(batch)
			if len(v) == 0 {
				return nil
			}
			filtered = Object{"messages": v}
		} else if matches(d) {
			filtered = d
		} else {
			return nil
		}
	default:
		return nil
	}
	out := Object{"data": filtered}
	for _, k := range []string{"event", "instance", "date_time", "sender", "server_url"} {
		if v, ok := payload[k]; ok {
			out[k] = v
		}
	}
	return out
}
