package connect

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed routes.json
var routesJSON []byte

func upstreamRoutes() []string { var v []string; _ = json.Unmarshal(routesJSON, &v); return v }

var supportedRoutes = func() map[string]bool {
	v := map[string]bool{"GET /": true, "GET /health": true, "POST /verify-creds": true, "POST /instance/create": true, "GET /instance/fetchInstances": true}
	add := func(method, group string, ops string) {
		for _, o := range strings.Fields(ops) {
			v[method+" /"+group+"/"+o+"/{instanceName}"] = true
		}
	}
	add("GET", "instance", "connect connectionState")
	add("POST", "instance", "restart setPresence")
	add("DELETE", "instance", "logout delete")
	add("POST", "message", "sendText sendMedia sendWhatsAppAudio sendReaction sendLocation sendPoll sendContact sendSticker sendPtv sendButtons sendList sendStatus sendTemplate")
	add("POST", "chat", "whatsappNumbers fetchProfilePictureUrl fetchProfile findStatusMessage findChats findContacts updateMessage updateBlockStatus sendPresence markMessageAsRead markMessageAsPlayed getBase64FromMediaMessage findMessages archiveChat markChatUnread updateProfileName updateProfileStatus updatePrivacySettings fetchBusinessProfile updateProfilePicture")
	add("DELETE", "chat", "deleteMessageForEveryone removeProfilePicture")
	v["DELETE /chat/deleteStatus/{instanceName}/{statusId}"] = true
	v["GET /chat/findPublishedStatusViews/{instanceName}/{statusId}"] = true
	add("GET", "chat", "fetchPrivacySettings findChatByRemoteJid findPublishedStatuses")
	add("GET", "group", "fetchAllGroups findGroupInfos participants inviteCode inviteInfo acceptInviteCode")
	add("POST", "group", "create updateGroupSubject updateGroupDescription updateGroupPicture sendInvite revokeInviteCode updateSetting updateParticipant toggleEphemeral")
	add("DELETE", "group", "leaveGroup")
	add("GET", "webhook", "find")
	add("POST", "webhook", "set")
	add("GET", "settings", "find")
	add("POST", "settings", "set")
	add("GET", "label", "findLabels")
	add("POST", "label", "handleLabel")
	add("GET", "call", "capabilities list")
	add("POST", "call", "reject offer accept end mute mediaTicket videoMediaTicket")
	add("GET", "localTemplate", "find")
	add("POST", "localTemplate", "create edit")
	add("DELETE", "localTemplate", "delete")
	v["GET /manager-api/v1/embedding"] = true
	v["PUT /manager-api/v1/embedding"] = true
	for _, op := range strings.Fields("snapshot statistics history archives export") {
		v["GET /operations/"+op] = true
	}
	for _, route := range upstreamRoutes() {
		if strings.HasPrefix(strings.SplitN(route, " ", 2)[1], "/v1/speech") || strings.HasPrefix(strings.SplitN(route, " ", 2)[1], "/v1/transcriptions") {
			v[route] = true
		}
	}
	for _, route := range upstreamRoutes() {
		if strings.HasPrefix(strings.SplitN(route, " ", 2)[1], "/diagnostics/") {
			v[route] = true
		}
	}
	for _, route := range upstreamRoutes() {
		if strings.HasPrefix(strings.SplitN(route, " ", 2)[1], "/manager-api/v1/storage/") {
			v[route] = true
		}
	}
	add("POST", "baileys", "onWhatsapp profilePictureUrl getUSyncDevices generateMessageTag getAuthState assertSessions")
	add("GET", "proxy", "find")
	add("POST", "proxy", "set")
	v["GET /metrics"] = true
	for _, route := range upstreamRoutes() {
		if strings.HasPrefix(strings.SplitN(route, " ", 2)[1], "/findhub/") {
			v[route] = true
		}
	}
	for _, route := range upstreamRoutes() {
		if isBotProvider(strings.Split(strings.SplitN(route, " ", 2)[1], "/")[1]) {
			v[route] = true
		}
	}
	add("GET", "chatwoot", "find")
	add("POST", "chatwoot", "set webhook")
	for _, p := range []string{"pusher", "rabbitmq", "sqs"} {
		add("GET", p, "find")
		add("POST", p, "set")
	}
	add("POST", "s3", "getMedia getMediaUrl")
	add("GET", "websocket", "find")
	add("POST", "websocket", "set")
	add("GET", "template", "find")
	add("POST", "template", "create edit")
	add("DELETE", "template", "delete")
	add("POST", "business", "getCatalog getCollections")
	v["GET /webhook/meta"] = true
	v["POST /webhook/meta"] = true
	v["GET /compat/meta/{instanceName}"] = true
	v["PUT /compat/meta/{instanceName}"] = true
	return v
}()
