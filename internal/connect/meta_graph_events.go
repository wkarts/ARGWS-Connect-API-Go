package connect

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/types"
)

func graphPhoneJID(raw string) string {
	j, e := types.ParseJID(raw)
	if e != nil || j.Server != types.DefaultUserServer {
		return ""
	}
	return normalizePhone(j.ToNonAD().User)
}
func graphJIDKind(raw string) string {
	j, e := types.ParseJID(raw)
	if e != nil || j.User == "" {
		return ""
	}
	return j.Server
}
func graphOwnPhone(i Instance, id graphIdentity) string {
	if i.Integration != metaProvider {
		return normalizePhone(id.Display)
	}
	if p := graphPhoneJID(i.OwnerJID); p != "" {
		return p
	}
	if id.Display != "" && id.Display != id.Phone {
		return normalizePhone(id.Display)
	}
	return ""
}

type graphPeer struct {
	phone        string
	group, valid bool
}

func graphPeerOf(key Object) graphPeer {
	remote := str(key, "remoteJid")
	switch graphJIDKind(remote) {
	case types.GroupServer:
		p := graphPhoneJID(str(key, "participant"))
		if p == "" {
			p = graphPhoneJID(str(key, "participantAlt"))
		}
		if p == "" {
			p = graphPhoneJID(str(key, "senderPn"))
		}
		return graphPeer{phone: p, group: true, valid: true}
	case types.DefaultUserServer:
		return graphPeer{phone: graphPhoneJID(remote), valid: true}
	case types.HiddenUserServer:
		// Do not turn LID digits into an invented phone or use an unrelated
		// participant as the direct peer. Native verified alias fields only.
		return graphPeer{phone: graphPhoneJID(str(key, "remoteJidAlt")), valid: true}
	}
	return graphPeer{}
}
func graphWebhookContent(id string, v Object, declared string) Object {
	if t, ok := v["conversation"].(string); ok {
		return Object{"type": "text", "text": Object{"body": t}}
	}
	if t, ok := asObject(v["extendedTextMessage"])["text"].(string); ok {
		return Object{"type": "text", "text": Object{"body": t}}
	}
	for _, typ := range []string{"image", "video", "document", "audio", "sticker"} {
		m := asObject(v[typ+"Message"])
		if m == nil {
			continue
		}
		mime := str(m, "mimetype")
		if mime == "" {
			mime = str(m, "mimeType")
		}
		if mime == "" {
			mime = "application/octet-stream"
		}
		data := Object{"id": id, "mime_type": mime}
		if t := str(m, "caption"); t != "" {
			data["caption"] = t
		}
		if t := str(m, "fileName"); t != "" {
			data["filename"] = t
		}
		if typ == "audio" && boolv(m, "ptt") {
			data["voice"] = true
		}
		return Object{"type": typ, typ: data}
	}
	if m := asObject(v["locationMessage"]); m != nil {
		lat, lon := m["degreesLatitude"], m["degreesLongitude"]
		if lat == nil {
			lat = m["latitude"]
		}
		if lon == nil {
			lon = m["longitude"]
		}
		if lat != nil && lon != nil {
			return Object{"type": "location", "location": Object{"latitude": lat, "longitude": lon, "name": m["name"], "address": m["address"]}}
		}
	}
	// Official inbound contact payload may already contain the actual Graph
	// array; native WhatsMeow returns a contact or contacts-array vCard.
	if arr := objectArray(v["contactMessage"]); len(arr) > 0 {
		return Object{"type": "contacts", "contacts": arr}
	}
	if m := asObject(v["contactMessage"]); m != nil {
		return Object{"type": "contacts", "contacts": []Object{{"name": Object{"formatted_name": str(m, "displayName")}}}}
	}
	if m := asObject(v["contactsArrayMessage"]); m != nil {
		out := []Object{}
		for _, c := range objectArray(m["contacts"]) {
			out = append(out, Object{"name": Object{"formatted_name": str(asObject(c), "displayName")}})
		}
		if len(out) > 0 {
			return Object{"type": "contacts", "contacts": out}
		}
	}
	if m := asObject(v["reactionMessage"]); m != nil {
		mid := str(m, "message_id")
		if mid == "" {
			mid = str(asObject(m["key"]), "id")
		}
		emoji, ok := m["emoji"].(string)
		if !ok {
			emoji, ok = m["text"].(string)
		}
		if mid != "" && ok {
			return Object{"type": "reaction", "reaction": Object{"message_id": mid, "emoji": emoji}}
		}
	}
	// The paired provider emits actual NativeFlow quick_reply responses,
	// not the legacy ButtonsResponseMessage. Forward the selected ID and
	// display text only; never treat unknown native actions as official Forms.
	if m := asObject(v["interactiveResponseMessage"]); m != nil {
		n := asObject(m["nativeFlowResponseMessage"])
		if str(n, "name") == "quick_reply" {
			raw := str(n, "paramsJSON")
			if len(raw) > 0 && len(raw) <= 8192 {
				var params Object
				if json.Unmarshal([]byte(raw), &params) == nil {
					selected := str(params, "id")
					title := str(asObject(m["body"]), "text")
					if title == "" {
						title = str(params, "display_text")
					}
					if strings.TrimSpace(selected) != "" && len(selected) <= 1024 && len(title) <= 4096 && !strings.ContainsRune(selected, 0) && !strings.ContainsRune(title, 0) {
						out := Object{"type": "interactive", "interactive": Object{"type": "button_reply", "button_reply": Object{"id": selected, "title": title}}}
						if stanza := str(asObject(m["contextInfo"]), "stanzaID"); stanza != "" && len(stanza) <= 1024 && !strings.ContainsRune(stanza, 0) {
							out["context"] = Object{"id": stanza}
						}
						return out
					}
				}
			}
		}
		return nil
	}
	if m := asObject(v["buttonsResponseMessage"]); m != nil {
		if id := str(m, "selectedButtonId"); id != "" {
			return Object{"type": "interactive", "interactive": Object{"type": "button_reply", "button_reply": Object{"id": id, "title": str(m, "selectedDisplayText")}}}
		}
	}
	if m := asObject(v["listResponseMessage"]); m != nil {
		if id := str(asObject(m["singleSelectReply"]), "selectedRowId"); id != "" {
			return Object{"type": "interactive", "interactive": Object{"type": "list_reply", "list_reply": Object{"id": id, "title": str(m, "title"), "description": str(m, "description")}}}
		}
	}
	if m := asObject(v["interactiveMessage"]); m != nil && (str(m, "type") == "button_reply" || str(m, "type") == "list_reply" || str(m, "type") == "nfm_reply") {
		return Object{"type": "interactive", "interactive": m}
	}
	if declared == "text" {
		if t, ok := v["text"].(string); ok {
			return Object{"type": "text", "text": Object{"body": t}}
		}
	}
	return nil
}
func graphIncoming(i Instance, identity graphIdentity, m Message) Object {
	id := str(m.Key, "id")
	if id == "" {
		return nil
	}
	peer := graphPeerOf(m.Key)
	if !peer.valid {
		return nil
	}
	var raw Object
	if json.Unmarshal(m.Message, &raw) != nil {
		return nil
	}
	mapped := graphWebhookContent(id, raw, m.MessageType)
	if mapped == nil {
		return nil
	}
	fromMe := boolv(m.Key, "fromMe")
	from := peer.phone
	if fromMe {
		from = graphOwnPhone(i, identity)
	}
	contact := Object{"profile": Object{"name": peer.phone}}
	if !fromMe && m.PushName != "" {
		contact["profile"] = Object{"name": m.PushName}
	}
	if peer.phone != "" {
		contact["wa_id"] = peer.phone
	}
	contacts := []Object{}
	if !(fromMe && peer.group) {
		contacts = append(contacts, contact)
	}
	ts := m.Timestamp
	tsSource := "provider"
	if ts <= 0 {
		ts = time.Now().Unix()
		tsSource = "received"
	}
	msg := Object{"id": id, "timestamp": fmtTimestamp(ts), "connect_api": Object{"from_me": fromMe, "remote_jid": str(m.Key, "remoteJid"), "remote_jid_alt": str(m.Key, "remoteJidAlt"), "participant": str(m.Key, "participant"), "participant_alt": str(m.Key, "participantAlt"), "phone_resolved": peer.phone != "" && !(fromMe && peer.group), "timestamp_source": tsSource}}
	if from != "" {
		msg["from"] = from
	}
	if m.Source != "" {
		msg["connect_api"].(Object)["source"] = m.Source
	}
	for k, v := range mapped {
		msg[k] = v
	}
	return Object{"contacts": contacts, "messages": []Object{msg}}
}
func graphStatus(raw any) []Object {
	var rows []Object
	switch v := raw.(type) {
	case []Object:
		rows = v
	case []any:
		for _, r := range v {
			if m := asObject(r); m != nil {
				rows = append(rows, m)
			}
		}
	case Object:
		rows = []Object{v}
	}
	out := []Object{}
	for _, row := range rows {
		key := asObject(row["key"])
		update := asObject(row["update"])
		if update == nil {
			update = row
		}
		status := strings.ToUpper(str(update, "status"))
		if status == "" {
			switch v := update["status"].(type) {
			case float64:
				status = strconv.FormatFloat(v, 'f', -1, 64)
			case int:
				status = strconv.Itoa(v)
			case int64:
				status = strconv.FormatInt(v, 10)
			case json.Number:
				status = string(v)
			}
		}
		mapped := map[string]string{"2": "sent", "SERVER_ACK": "sent", "3": "delivered", "DELIVERY_ACK": "delivered", "4": "read", "READ": "read", "5": "read", "PLAYED": "read", "0": "failed", "ERROR": "failed", "DELETED": "deleted"}[status]
		id := str(key, "id")
		if id == "" {
			id = str(row, "keyId")
		}
		if id == "" || mapped == "" {
			continue
		}
		peer := graphPeerOf(key)
		remote := str(key, "remoteJid")
		if strings.HasSuffix(remote, "@broadcast") || strings.HasSuffix(remote, "@newsletter") {
			continue
		}
		ts := int64(0)
		switch v := update["timestamp"].(type) {
		case int64:
			ts = v
		case int:
			ts = int64(v)
		case float64:
			ts = int64(v)
		case string:
			ts, _ = strconv.ParseInt(v, 10, 64)
		}
		source := "provider"
		if ts <= 0 {
			ts = time.Now().Unix()
			source = "received"
		}
		recipient := peer.phone
		if peer.group {
			recipient = ""
		}
		out = append(out, Object{"id": id, "status": mapped, "timestamp": fmtTimestamp(ts), "recipient_id": recipient, "connect_api": Object{"remote_jid": remote, "remote_jid_alt": str(key, "remoteJidAlt"), "timestamp_source": source}})
	}
	return out
}
func graphEnvelope(identity graphIdentity, data Object) Object {
	change := Object{"messaging_product": "whatsapp", "metadata": Object{"display_phone_number": identity.Display, "phone_number_id": identity.Phone}}
	for k, v := range data {
		change[k] = v
	}
	return Object{"object": "whatsapp_business_account", "entry": []Object{{"id": identity.Business, "changes": []Object{{"field": "messages", "value": change}}}}}
}
