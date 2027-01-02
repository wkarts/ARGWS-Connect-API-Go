package connect

import (
	"encoding/json"
	"errors"
)

// Node stores the Chatwoot token directly and does not include the dedicated
// webhook verification secret required by Go. Import everything in the
// audited model into the encrypted config, with integration disabled until
// the operator validates the inbox and supplies that secret.
func nodeChatwootConfig(row Object) (Object, error) {
	cfg := Object{"enabled": false, "sourceEnabled": nodeBool(row, "enabled", true), "migrationRequiresWebhookSecret": true, "sourceId": nodeValue(row, "id")}
	for _, k := range []string{"accountId", "token", "url", "nameInbox", "signDelimiter", "number", "organization", "logo"} {
		if row[k] != nil {
			if _, ok := row[k].(string); !ok {
				return nil, errors.New("invalid source Chatwoot text field")
			}
			cfg[k] = row[k]
		}
	}
	for _, k := range []string{"signMsg", "reopenConversation", "conversationPending", "mergeBrazilContacts", "importContacts", "importMessages"} {
		if row[k] != nil {
			if _, ok := row[k].(bool); !ok {
				return nil, errors.New("invalid source Chatwoot flag")
			}
		}
		cfg[k] = nodeBool(row, k, false)
	}
	if row["enabled"] != nil {
		if _, ok := row["enabled"].(bool); !ok {
			return nil, errors.New("invalid source Chatwoot enabled flag")
		}
	}
	if row["daysLimitImportMessages"] != nil {
		n, ok := row["daysLimitImportMessages"].(json.Number)
		if !ok {
			return nil, errors.New("invalid source Chatwoot import days")
		}
		if _, e := n.Int64(); e != nil {
			return nil, errors.New("invalid source Chatwoot import days")
		}
		cfg["daysLimitImportMessages"] = n
	}
	if row["ignoreJids"] != nil {
		cfg["ignoreJids"] = row["ignoreJids"]
	}
	for _, k := range []string{"createdAt", "updatedAt"} {
		if row[k] != nil {
			if _, ok := nodeDate(nodeValue(row, k)); !ok {
				return nil, errors.New("invalid source Chatwoot timestamp")
			}
			cfg["source_"+k] = row[k]
		}
	}
	return cfg, nil
}

func graphConfigKey(instance string) string { return "meta-compat:" + instance }

// Preserve the source URL separately in meta_compat; the instance-specific
// disabled flag prevents outbound webhook deliveries until explicitly approved.
// Local Graph requests retain the source instance’s authorization state.
func nodeMetaCompat(row Object) (Object, error) {
	if _, ok := row["enabled"].(bool); !ok {
		return nil, errors.New("invalid source Meta compatibility flag")
	}
	if row["webhookUrl"] != nil {
		if u, ok := row["webhookUrl"].(string); !ok || (u != "" && validURL(u) != nil) {
			return nil, errors.New("invalid source Meta compatibility webhook URL")
		}
	}
	cfg := Object{"enabled": false, "sourceEnabled": nodeBool(row, "enabled", true), "migrationRequiresActivation": true, "sourceId": nodeValue(row, "id")}
	for _, k := range []string{"createdAt", "updatedAt"} {
		if row[k] != nil {
			if _, ok := nodeDate(nodeValue(row, k)); !ok {
				return nil, errors.New("invalid source Meta compatibility timestamp")
			}
			cfg["source_"+k] = row[k]
		}
	}
	return cfg, nil
}
