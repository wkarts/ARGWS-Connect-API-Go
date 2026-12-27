package connect

import (
	"encoding/json"
	"strings"
)

func knownJSON(v any) any {
	if s, ok := v.(string); ok {
		t := strings.TrimSpace(s)
		if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
			var x any
			if json.Unmarshal([]byte(t), &x) == nil {
				return x
			}
		}
	}
	return v
}
func normalizePayload(raw Object) Object {
	copyMissing := func(target, source Object) {
		for k, v := range source {
			if _, exists := target[k]; !exists {
				target[k] = v
			}
		}
	}
	out := Object{}
	copyMissing(out, raw)
	opts, _ := knownJSON(raw["options"]).(map[string]any)
	for _, k := range []string{"delay", "presence", "quoted", "linkPreview", "encoding", "intent", "ptt", "recordedByMicrophone", "mimetype", "webhookUrl", "notConvertSticker", "mentioned", "mentionsEveryOne"} {
		if _, ok := out[k]; !ok {
			if v, ok := opts[k]; ok {
				out[k] = knownJSON(v)
			}
		}
	}
	for _, source := range []Object{opts, raw} {
		switch v := knownJSON(source["mentions"]).(type) {
		case []any:
			if _, ok := out["mentioned"]; !ok {
				out["mentioned"] = v
			}
		case map[string]any:
			if _, ok := out["mentioned"]; !ok {
				if a, ok := v["mentioned"]; ok {
					out["mentioned"] = a
				}
			}
			if _, ok := out["mentionsEveryOne"]; !ok {
				if a, ok := v["everyOne"]; ok {
					out["mentionsEveryOne"] = a
				} else if a, ok := v["mentionsEveryOne"]; ok {
					out["mentionsEveryOne"] = a
				}
			}
		}
		if _, ok := out["mentionsEveryOne"]; !ok {
			if v, ok := source["everyOne"]; ok {
				out["mentionsEveryOne"] = v
			}
		}
	}
	for _, key := range []string{"textMessage", "mediaMessage", "audioMessage", "stickerMessage", "locationMessage", "contactMessage", "pollMessage", "listMessage", "buttonMessage", "buttonsMessage", "statusMessage", "templateMessage", "ptvMessage", "reactionMessage"} {
		switch v := knownJSON(raw[key]).(type) {
		case map[string]any:
			copyMissing(out, v)
			if key == "contactMessage" {
				if _, ok := out["contact"]; !ok {
					if a, ok := v["contacts"]; ok {
						out["contact"] = knownJSON(a)
					}
				}
			}
		case []any:
			if key == "contactMessage" {
				if _, ok := out["contact"]; !ok {
					out["contact"] = v
				}
			}
		case string:
			if key == "textMessage" {
				if _, ok := out["text"]; !ok {
					out["text"] = v
				}
			}
		}
		delete(out, key)
	}
	if _, ok := out["fileName"]; !ok {
		if v, ok := out["filename"]; ok {
			out["fileName"] = v
		}
	}
	if _, ok := out["mediatype"]; !ok {
		if v, ok := out["mediaType"]; ok {
			out["mediatype"] = v
		}
	}
	delete(out, "options")
	delete(out, "mentions")
	return out
}
