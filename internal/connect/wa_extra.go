package connect

import (
	"context"
	"encoding/base64"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
	"strings"
	"time"
)

func decodeImageObject(b Object) ([]byte, error) {
	v := str(b, "imageData")
	if v == "" {
		return nil, bad("image required")
	}
	data, e := base64.StdEncoding.DecodeString(v)
	if e != nil || len(data) < 4 || len(data) > maxMedia || data[0] != 0xff || data[1] != 0xd8 || data[2] != 0xff {
		return nil, bad("JPEG image required")
	}
	return data, nil
}
func validPrivacy(name, value string) bool {
	switch name {
	case "groupadd", "last", "status", "profile":
		return value == "all" || value == "contacts" || value == "contact_blacklist" || value == "none"
	case "readreceipts":
		return value == "all" || value == "none"
	case "online":
		return value == "all" || value == "match_last_seen"
	}
	return false
}
func privacyObject(v types.PrivacySettings) Object {
	return Object{"readreceipts": v.ReadReceipts, "profile": v.Profile, "status": v.Status, "online": v.Online, "last": v.LastSeen, "groupadd": v.GroupAdd}
}
func (w *WA) callExtra(ctx context.Context, c *whatsmeow.Client, op string, b Object) (any, error) {
	switch op {
	case "archiveChat", "markChatUnread":
		last, _ := b["lastMessage"].(map[string]any)
		key, _ := last["key"].(map[string]any)
		remote := str(b, "chat")
		if remote == "" {
			remote = str(key, "remoteJid")
		}
		j, e := jid(remote)
		if e != nil {
			return nil, e
		}
		var k *waCommon.MessageKey
		ts := time.Time{}
		if id := str(key, "id"); id != "" {
			k = &waCommon.MessageKey{ID: proto.String(id), RemoteJID: proto.String(j.String()), FromMe: proto.Bool(boolv(key, "fromMe"))}
			if p := str(key, "participant"); p != "" {
				k.Participant = proto.String(p)
			}
			n := intv(last, "messageTimestamp")
			if n > 0 {
				ts = time.Unix(int64(n), 0)
			}
		}
		if op == "archiveChat" {
			archive, ok := b["archive"].(bool)
			if !ok {
				return nil, bad("archive must be boolean")
			}
			e = c.SendAppState(ctx, appstate.BuildArchive(j, archive, ts, k))
			return Object{"chatId": j.String(), "archived": archive}, e
		}
		e = c.SendAppState(ctx, appstate.BuildMarkChatAsRead(j, false, ts, k))
		return Object{"chatId": j.String(), "unread": true}, e
	case "updateProfileName":
		name := strings.TrimSpace(str(b, "name"))
		if name == "" || len([]rune(name)) > 25 {
			return nil, bad("profile name must contain 1–25 characters")
		}
		e := c.SendAppState(ctx, appstate.BuildSettingPushName(name))
		return Object{"name": name}, e
	case "updateProfileStatus":
		status := str(b, "status")
		if len([]rune(status)) > 139 {
			return nil, bad("profile status exceeds 139 characters")
		}
		e := c.SetStatusMessage(ctx, types.SetStatusInput{Text: proto.String(status)})
		return Object{"status": status}, e
	case "updatePrivacySettings":
		keys := []string{"readreceipts", "profile", "status", "online", "last", "groupadd"}
		count := 0
		for k, v := range b {
			if k == "instanceName" {
				continue
			}
			sv, ok := v.(string)
			if !ok || !validPrivacy(k, sv) {
				return nil, bad("invalid privacy setting or value")
			}
			count++
		}
		if count == 0 {
			return nil, bad("privacy fields required")
		}
		updated := []string{}
		var v types.PrivacySettings
		for _, k := range keys {
			if x, ok := b[k].(string); ok {
				next, e := c.SetPrivacySetting(ctx, types.PrivacySettingType(k), types.PrivacySetting(x))
				if e != nil {
					if len(updated) > 0 {
						return Object{"partial": true, "updated": updated, "message": "Provider rejected or did not confirm the next field; verify before retrying"}, nil
					}
					return nil, e
				}
				v = next
				updated = append(updated, k)
			}
		}
		return privacyObject(v), nil
	case "fetchBusinessProfile":
		remote := str(b, "number")
		if remote == "" && c.Store.ID != nil {
			remote = c.Store.ID.String()
		}
		j, e := jid(remote)
		if e != nil {
			return nil, e
		}
		v, e := c.GetBusinessProfile(ctx, j)
		if e != nil {
			return nil, e
		}
		if v == nil {
			return Object{"jid": j.String(), "isBusiness": false}, nil
		}
		return Object{"jid": v.JID.String(), "isBusiness": true, "address": v.Address, "email": v.Email, "categories": v.Categories, "profileOptions": v.ProfileOptions, "businessHours": v.BusinessHours, "businessHoursTimeZone": v.BusinessHoursTimeZone, "description": v.ProfileOptions["description"], "website": v.ProfileOptions["website"]}, nil
	case "updateGroupPicture", "updateProfilePicture", "removeProfilePicture":
		var j types.JID
		var e error
		var image []byte
		if op == "updateGroupPicture" {
			j, e = groupJID(str(b, "groupJid"))
		} else {
			if c.Store.ID == nil {
				return nil, ErrDisconnected
			}
			j = c.Store.ID.ToNonAD()
			if n := str(b, "number"); n != "" {
				p, x := jid(n)
				if x != nil || p.ToNonAD() != j {
					return nil, bad("only the current profile picture can be changed")
				}
			}
		}
		if e != nil {
			return nil, e
		}
		if op != "removeProfilePicture" {
			image, e = decodeImageObject(b)
			if e != nil {
				return nil, e
			}
		}
		id, e := c.SetGroupPhoto(ctx, j, image)
		return Object{"pictureId": id, "status": "SUCCESS"}, e
	case "handleLabel":
		j, e := jid(str(b, "number"))
		if e != nil {
			return nil, e
		}
		labelID := str(b, "labelId")
		action := str(b, "action")
		if labelID == "" || (action != "add" && action != "remove") {
			return nil, bad("invalid labelId or action")
		}
		e = c.SendAppState(ctx, appstate.BuildLabelChat(j, labelID, action == "add"))
		return Object{"number": j.String(), "labelId": labelID, "action": action}, e
	case "sendInvite":
		g, e := groupJID(str(b, "groupJid"))
		if e != nil {
			return nil, e
		}
		numbers := list(b, "numbers")
		if len(numbers) < 1 || len(numbers) > 20 {
			return nil, bad("1–20 explicit recipients required")
		}
		to := []types.JID{}
		seen := map[string]bool{}
		for _, n := range numbers {
			j, e := jid(n)
			if e != nil || j.Server != types.DefaultUserServer {
				return nil, bad("individual WhatsApp recipient required")
			}
			if !seen[j.String()] {
				to = append(to, j)
				seen[j.String()] = true
			}
		}
		link, e := c.GetGroupInviteLink(ctx, g, false)
		if e != nil {
			return nil, e
		}
		text := strings.TrimSpace(str(b, "description") + "\n\n" + link)
		sent := []Object{}
		for _, j := range to {
			r, e := c.SendMessage(ctx, j, &waE2E.Message{Conversation: proto.String(text)})
			if e != nil {
				return Object{"send": false, "partial": len(sent) > 0, "inviteUrl": link, "sent": sent, "message": "A destination was not confirmed; do not retry all recipients automatically"}, nil
			}
			m, e := messageObject(r.ID, j.String(), true, r.Sender.String(), r.Timestamp, &waE2E.Message{Conversation: proto.String(text)})
			if e == nil {
				w.emit(Event{Name: "send.message", Data: m, Message: &m})
			}
			sent = append(sent, Object{"number": j.String(), "id": r.ID})
		}
		return Object{"send": true, "inviteUrl": link, "sent": sent}, nil
	case "reject":
		id := str(b, "callId")
		w.mu.RLock()
		offer, ok := w.calls[id]
		w.mu.RUnlock()
		if !ok {
			return nil, &ResponseError{404, "Incoming call not found"}
		}
		if e := c.RejectCall(ctx, offer.From, id); e != nil {
			return nil, e
		}
		w.mu.Lock()
		delete(w.calls, id)
		w.mu.Unlock()
		return Object{"callId": id, "status": "rejected"}, nil
	default:
		return nil, ErrUnsupported
	}
}
