package connect

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Preserve only audited scalar fields. All credentials and chatbot
// configuration are encrypted in the target, regardless of source format.
// Imported bots start disabled; activation is subject to existing validation,
// allowlists and trigger/credential checks, never automatic.
func nodeBotData(spec nodeBotModel, row Object) (Object, error) {
	cfg := Object{}
	for _, entry := range strings.Split(spec.fields, ",") {
		name, kind, _ := strings.Cut(entry, ":")
		if name == "id" || name == "instanceId" {
			continue
		}
		value := row[name]
		if value != nil {
			switch kind {
			case "s", "t":
				s, ok := value.(string)
				if !ok {
					return nil, errors.New("invalid source chatbot text")
				}
				if kind == "t" {
					if _, ok = nodeDate(s); !ok {
						return nil, errors.New("invalid source chatbot date")
					}
				}
			case "b":
				if _, ok := value.(bool); !ok {
					return nil, errors.New("invalid source chatbot flag")
				}
			case "i":
				n, ok := value.(json.Number)
				if !ok {
					return nil, errors.New("invalid source chatbot integer")
				}
				if _, e := n.Int64(); e != nil {
					return nil, errors.New("invalid source chatbot integer")
				}
			case "j": // already decoded exact JSON with UseNumber
			default:
				return nil, errors.New("unknown source chatbot field type")
			}
		}
		// Preserve explicit nullable values and the audited source timestamps.
		if name == "createdAt" || name == "updatedAt" {
			cfg["source_"+name] = value
		} else {
			cfg[name] = value
		}
	}
	cfg["sourceId"] = nodeValue(row, "id")
	if spec.kind == "bot" {
		cfg["sourceEnabled"] = nodeBool(row, "enabled", true)
		cfg["enabled"] = false
		cfg["migrationRequiresActivation"] = true
	}
	if spec.kind == "settings" && spec.fallback != "" {
		cfg["fallbackId"] = nodeValue(row, spec.fallback)
	}
	return cfg, nil
}
func (v *nodeMigrationValidator) validateNodeBot(spec nodeBotModel, row Object) error {
	cfg, e := nodeBotData(spec, row)
	if e != nil {
		return e
	}
	id, instance := nodeValue(row, "id"), nodeValue(row, "instanceId")
	switch spec.kind {
	case "credential":
		if v.botCreds[id] != "" {
			return errors.New("duplicate source OpenAI credential identity")
		}
		v.botCreds[id] = instance
		if str(cfg, "apiKey") == "" || str(cfg, "name") == "" {
			v.adjust("botCredentialNeedsReview")
		}
	case "bot":
		if v.botIDs[id] != "" {
			return errors.New("duplicate chatbot identity across source providers")
		}
		v.botIDs[id] = instance + "\x00" + spec.provider
		if spec.provider == "openai" && v.botCreds[nodeValue(row, "openaiCredsId")] != instance {
			return errors.New("OpenAI credential outside source instance")
		}
		if nodeBool(row, "enabled", true) {
			v.adjust("botRequiresActivation")
		}
		// Source options are preserved rather than silently changed. Existing Go
		// validation must accept them before the operator can activate the bot.
		if nodeBool(row, "listeningFromMe", false) || nodeBool(row, "stopBotFromMe", false) || nodeValue(row, "triggerType") == "advanced" || nodeValue(row, "functionUrl") != "" || (spec.provider == "openai" && nodeValue(row, "botType") != "chatCompletion") || nodeNonzeroInt(row, "debounceTime") {
			v.adjust("botSourceOptionsRequireReview")
		}
	case "settings":
		key := instance + "\x00" + spec.provider
		if v.botSetting[key] {
			return errors.New("duplicate source chatbot settings")
		}
		v.botSetting[key] = true
		if spec.provider == "openai" && v.botCreds[nodeValue(row, "openaiCredsId")] != instance {
			return errors.New("OpenAI settings credential outside source instance")
		}
		fallback := nodeValue(row, spec.fallback)
		if fallback != "" && v.botIDs[fallback] != key {
			v.adjust("botFallbackNotMapped")
		}
		if nodeBool(row, "speechToText", false) || nodeBool(row, "listeningFromMe", false) || nodeBool(row, "stopBotFromMe", false) || nodeNonzeroInt(row, "debounceTime") {
			v.adjust("botSourceOptionsRequireReview")
		}
	}
	return nil
}
func nodeNonzeroInt(row Object, k string) bool {
	if n, ok := row[k].(json.Number); ok {
		v, e := n.Int64()
		return e == nil && v != 0
	}
	return false
}
func writeNodeBot(s *Store, tx *portableTx, spec nodeBotModel, row Object) error {
	cfg, e := nodeBotData(spec, row)
	if e != nil {
		return e
	}
	id, instance := nodeValue(row, "id"), nodeValue(row, "instanceId")
	var aad, query string
	var args []any
	switch spec.kind {
	case "credential":
		aad = "botcred:" + id
		query = "INSERT INTO bot_credentials(id,instance_id,cipher) VALUES(?,?,?)"
		args = []any{id, instance}
	case "bot":
		aad = "bot:" + id
		query = "INSERT INTO bot_configs(id,instance_id,provider,enabled,cipher,created) VALUES(?,?,?,?,?,?)"
		args = []any{id, instance, spec.provider, false}
	case "settings":
		aad = "botsettings:" + instance + ":" + spec.provider
		query = "INSERT INTO bot_settings(instance_id,provider,cipher) VALUES(?,?,?)"
		args = []any{instance, spec.provider}
		if fallback := str(cfg, "fallbackId"); fallback != "" {
			var found string
			e = tx.QueryRow("SELECT id FROM bot_configs WHERE id=? AND instance_id=? AND provider=?", fallback, instance, spec.provider).Scan(&found)
			if errors.Is(e, sql.ErrNoRows) {
				cfg["sourceFallbackId"] = fallback
				cfg["fallbackId"] = ""
			} else if e != nil {
				return errors.New("cannot verify migrated chatbot fallback")
			}
		}
	}
	raw, e := json.Marshal(cfg)
	if e != nil {
		return errors.New("cannot encode chatbot configuration")
	}
	cipher, e := s.seal(aad, string(raw))
	if e != nil {
		return errors.New("cannot encrypt chatbot configuration")
	}
	args = append(args, cipher)
	if spec.kind == "bot" {
		// Nullable Prisma creation dates are preserved in the encrypted metadata.
		// Zero is an unknown timestamp, not a fabricated activation date.
		var created int64
		if v, ok := nodeDate(nodeValue(row, "createdAt")); ok {
			t, _ := time.Parse(time.RFC3339Nano, v)
			created = t.Unix()
		}
		args = append(args, created)
	}
	if _, e = tx.Exec(query, args...); e != nil {
		return errors.New("target chatbot insert failed; transaction rolled back")
	}
	return nil
}
