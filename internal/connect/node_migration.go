package connect

// Offline migration of the audited Node/Prisma application metadata. The
// source connection is a repeatable-read, read-only transaction; no WhatsApp
// runtime is constructed and no session credential is selected. All writes
// target an empty Go application store in one transaction.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

const NodeMigrationReference = "4610f24de9156cb551bff8f6fd6ec6c92ce47df4"
const nodeMigrationFormat = "node-metadata/v6"

type NodeMigrationOptions struct {
	SourceURI, SourceSchema, DataDir, ExpectedPlan string
	AllowPartial                                   bool
}
type NodeMigrationReport struct {
	Reference               string           `json:"reference"`
	SourceProvider          string           `json:"sourceProvider"`
	ImporterFormat          string           `json:"importerFormat"`
	PlanSHA256              string           `json:"planSha256"`
	Mapped                  map[string]int64 `json:"mapped"`
	Unmapped                map[string]int64 `json:"unmapped"`
	Adjustments             map[string]int64 `json:"adjustments"`
	PairingRequired         int64            `json:"pairingRequired"`
	RequiresPartialApproval bool             `json:"requiresPartialApproval"`
	Applied                 bool             `json:"applied"`
	AlreadyApplied          bool             `json:"alreadyApplied"`
}

type nodeTable struct{ name, columns string }

var nodeTables = append([]nodeTable{
	{"Instance", `"id","name","integration","number","businessId","token","ownerJid","profileName","createdAt","connectionStatus"`},
	{"Setting", `"id","instanceId","rejectCall","msgCall","groupsIgnore","alwaysOnline","readMessages","readStatus","syncFullHistory","voipMaxConcurrentCalls"`},
	{"Webhook", `"id","instanceId","url","headers","enabled","events","webhookByEvents","webhookBase64","phoneNumbers","additionalTargets"`},
	{"Proxy", `"id","instanceId","enabled","host","port","protocol","username","password"`},
	{"Rabbitmq", `"id","instanceId","enabled","events"`},
	{"Sqs", `"id","instanceId","enabled","events"`},
	{"Websocket", `"id","instanceId","enabled","events"`},
	{"Pusher", `"id","instanceId","enabled","events","appId","key","secret","cluster","useTLS"`},
	{"Chatwoot", `"id","instanceId","enabled","accountId","token","url","nameInbox","signMsg","signDelimiter","number","reopenConversation","conversationPending","mergeBrazilContacts","importContacts","importMessages","daysLimitImportMessages","organization","logo","ignoreJids","createdAt","updatedAt"`},
	{"MetaCompatibility", `"id","instanceId","enabled","webhookUrl","createdAt","updatedAt"`},
	{"Chat", `"id","instanceId","remoteJid","name","labels","createdAt","updatedAt","unreadMessages"`},
	{"Contact", `"id","instanceId","remoteJid","pushName","profilePicUrl","createdAt","updatedAt"`},
	{"Message", `"id","instanceId","key","pushName","participant","messageType","message","contextInfo","source","messageTimestamp","status","sessionId"`},
	{nodeSpeechTable, `"id","workerId","messageId","instanceId","mode","sourceType","originalFilename","sizeBytes","audioHash","provider","model","requestedModel","effectiveModel","engine","modelRevision","language","status","stage","progressPercent","processedDurationMs","heartbeatAt","controlHeartbeatAt","engineProgressAt","generation","leaseExpiresAt","deadlineAt","cancelRequestedAt","text","detectedLanguage","durationMs","segments","errorCode","errorMessage","attempts","createdAt","startedAt","completedAt","updatedAt","scopeKey","sourceBucket","sourceKey","sourceMimeType","sourceDeletedAt","sourceExpiresAt","protocolVersion"`},
	{"Media", `"id","instanceId","messageId","fileName","type","mimetype","createdAt"`},
	{"MessageUpdate", `"id","instanceId","messageId","keyId","remoteJid","fromMe","participant","pollUpdates","status"`},
	{"Label", `"id","instanceId","labelId","name","color","predefinedId","createdAt","updatedAt"`},
	{"LocalTemplate", `"id","instanceId","name","language","components","enabled","version","deletedAt","createdAt","updatedAt"`},
	{"Template", `"id","instanceId","templateId","name","template","webhookUrl","createdAt","updatedAt"`},
	{"IntegrationSession", `"id","instanceId","sessionId","remoteJid","pushName","status","awaitUser","context","type","createdAt","updatedAt","parameters","botId"`},
	{"ManagerOptionalServiceSetting", `"service","enabled","pendingDisable","version","createdAt","updatedAt"`},
	{"ManagerEmbeddingSetting", `"id","configured","enabled","allowedOrigins","version","createdAt","updatedAt"`},
	{"StorageCleanupPolicy", `"id","enabled","statusRetentionHours","runEveryHours","orphanCleanupEnabled","orphanRetentionHours","rules","version","lastRunAt","nextRunAt","leaseUntil","createdAt","updatedAt"`},
	{"StorageCleanupExecution", `"id","scope","instanceId","resource","mode","status","requested","removed","skipped","failed","freedBytes","createdAt","finishedAt"`},
}, nodeBotTableList()...)

const nodeMetaProviderPredicate = `("integration"='WHATSAPP-BUSINESS' AND "number" ~ '^[0-9]{8,25}$' AND "businessId" ~ '^[0-9]{8,25}$' AND "token" IS NOT NULL AND "token"<>'')`
const nodeSupportedProviders = `("integration" IN ('WHATSAPP-ZAPO','WHATSAPP-BAILEYS','WHATSAPP-WHATSMEOW') OR ` + nodeMetaProviderPredicate + `)`

func nodeAllowedInstanceIDs(schema string) string {
	return `(SELECT "id" FROM ` + pq.QuoteIdentifier(schema) + `."Instance" WHERE ` + nodeSupportedProviders + `)`
}

var migrationID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var migrationDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
var migrationSchema = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

func nodeSourceURI(raw, schema string) (string, string, error) {
	if schema == "" {
		schema = "public"
	}
	if !migrationSchema.MatchString(schema) {
		return "", "", errors.New("invalid source schema")
	}
	u, e := url.Parse(raw)
	if e != nil || u == nil || (u.Scheme != "postgresql" && u.Scheme != "postgres") || u.Hostname() == "" || u.User == nil || u.User.Username() == "" || u.Path == "" || u.Path == "/" || u.Fragment != "" {
		return "", "", errors.New("invalid Node PostgreSQL source URI")
	}
	q := u.Query()
	if old := q.Get("schema"); old != "" && old != schema {
		return "", "", errors.New("source URI schema differs from selected schema")
	}
	q.Del("schema")
	if q.Has("search_path") || q.Has("options") || q.Has("service") {
		return "", "", errors.New("source connection overrides are not supported")
	}
	if !q.Has("connect_timeout") {
		q.Set("connect_timeout", "10")
	}
	q.Set("application_name", "connect-go-node-migration-readonly")
	u.RawQuery = q.Encode()
	return u.String(), schema, nil
}

type nodeMigrationValidator struct {
	report     *NodeMigrationReport
	instances  map[string]bool
	tokens     map[string]bool
	names      map[string]bool
	settings   map[string]bool
	webhooks   map[string]bool
	chats      map[string]bool
	contacts   map[string]bool
	configs    map[string]bool
	labels     map[string]bool
	templates  map[string]bool
	botCreds   map[string]string
	botIDs     map[string]string
	botSetting map[string]bool
	metaPhones map[string]bool
}
type nodeKey struct{ instance, id, jid string }

func newNodeValidator(report *NodeMigrationReport) *nodeMigrationValidator {
	return &nodeMigrationValidator{report: report, instances: map[string]bool{}, tokens: map[string]bool{}, names: map[string]bool{}, settings: map[string]bool{}, webhooks: map[string]bool{}, chats: map[string]bool{}, contacts: map[string]bool{}, configs: map[string]bool{}, labels: map[string]bool{}, templates: map[string]bool{}, botCreds: map[string]string{}, botIDs: map[string]string{}, botSetting: map[string]bool{}, metaPhones: map[string]bool{}}
}

func nodeValue(row Object, key string) string { v, _ := row[key].(string); return v }
func nodeBool(row Object, key string, def bool) bool {
	v, ok := row[key].(bool)
	if ok {
		return v
	}
	return def
}
func nodeDate(v string) (string, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999"} {
		if t, e := time.Parse(layout, v); e == nil {
			return t.UTC().Format(time.RFC3339Nano), true
		}
	}
	return "", false
}
func nodePositiveInt(v any) (int, bool) {
	if n, ok := v.(json.Number); ok {
		i, e := n.Int64()
		if e != nil || i < 1 || uint64(i) > uint64(^uint(0)>>1) {
			return 0, false
		}
		return int(i), true
	}
	return nativeInstanceLimit(v)
}
func nodeJSON(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	b, _ := json.Marshal(v)
	return b
}
func nodeDefaultSettings() Object {
	return Object{"rejectCall": false, "msgCall": "", "groupsIgnore": true, "alwaysOnline": false, "readMessages": false, "readStatus": false, "syncFullHistory": false}
}
func nodeSettings(row Object) (Object, error) {
	v := Object{}
	for _, k := range []string{"rejectCall", "groupsIgnore", "alwaysOnline", "readMessages", "readStatus", "syncFullHistory"} {
		b, ok := row[k].(bool)
		if !ok {
			return nil, errors.New("invalid source settings")
		}
		v[k] = b
	}
	v["msgCall"] = nodeValue(row, "msgCall")
	if raw := row["voipMaxConcurrentCalls"]; raw != nil {
		n, ok := nodePositiveInt(raw)
		if !ok {
			return nil, errors.New("invalid source call capacity")
		}
		v["voipMaxConcurrentCalls"] = n
	}
	return v, nil
}
func nodeWebhook(row Object) (Webhook, error) {
	// Match the public webhook DTO, retaining filters, original destinations
	// and headers. No HTTP request, DNS lookup or webhook is made here.
	var input WebhookInput
	decoded := Object{"enabled": nodeBool(row, "enabled", true), "url": nodeValue(row, "url"), "headers": row["headers"], "events": row["events"], "webhookByEvents": nodeBool(row, "webhookByEvents", false), "webhookBase64": nodeBool(row, "webhookBase64", false), "phoneNumbers": row["phoneNumbers"]}
	if raw := row["additionalTargets"]; raw != nil {
		xs, ok := raw.([]any)
		if !ok {
			return Webhook{}, errors.New("invalid additional webhook targets")
		}
		out := make([]any, 0, len(xs))
		for _, x := range xs {
			v, ok := x.(map[string]any)
			if !ok {
				return Webhook{}, errors.New("invalid additional webhook target")
			}
			dst := Object{}
			for k, val := range v {
				switch k {
				case "name", "enabled", "url", "headers", "byEvents", "events", "phoneNumbers":
					dst[k] = val
				case "webhookByEvents":
					if _, exists := v["byEvents"]; exists {
						return Webhook{}, errors.New("ambiguous additional target")
					}
					dst["byEvents"] = val
				default:
					return Webhook{}, errors.New("unsupported additional target configuration")
				}
			}
			out = append(out, dst)
		}
		decoded["additionalTargets"] = out
	}
	b, e := json.Marshal(decoded)
	if e != nil || json.Unmarshal(b, &input) != nil {
		return Webhook{}, errors.New("invalid source webhook")
	}
	return webhookConfig(Webhook{Events: []string{}, Additional: []Target{}}, input)
}
func nodeProxyConfig(row Object) (Object, error) {
	enabled, ok := row["enabled"].(bool)
	if !ok {
		return nil, errors.New("invalid source proxy flag")
	}
	host, port, protocol, user, pass := nodeValue(row, "host"), nodeValue(row, "port"), strings.ToLower(nodeValue(row, "protocol")), nodeValue(row, "username"), nodeValue(row, "password")
	if enabled {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 || host == "" || strings.ContainsAny(host, "/\\@ \t\r\n") || (protocol != "http" && protocol != "https" && protocol != "socks5") {
			return nil, errors.New("unsupported source proxy endpoint")
		}
	}
	if len(user) > 256 || len(pass) > 1024 || (pass != "" && user == "") {
		return nil, errors.New("invalid source proxy authentication")
	}
	return Object{"enabled": enabled, "host": host, "port": port, "protocol": protocol, "username": user, "passwordConfigured": pass != "", "version": 2}, nil
}

var nodeEventPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`)

func nodeEventConfig(table string, row Object, instanceName string) (Object, error) {
	enabled, ok := row["enabled"].(bool)
	if !ok {
		return nil, errors.New("invalid source event integration flag")
	}
	raw, ok := row["events"].([]any)
	if !ok || len(raw) > 100 {
		return nil, errors.New("invalid source event list")
	}
	events := []string{}
	for _, x := range raw {
		ev, ok := x.(string)
		if !ok || !nodeEventPattern.MatchString(ev) {
			return nil, errors.New("invalid source event entry")
		}
		events = append(events, ev)
	}
	v := Object{"enabled": enabled, "events": events}
	if table == "Pusher" {
		for _, k := range []string{"appId", "key", "secret", "cluster"} {
			v[k] = nodeValue(row, k)
		}
		v["useTLS"] = true
		v["channel"] = "private-" + instanceName
		if enabled && (str(v, "appId") == "" || str(v, "key") == "" || str(v, "secret") == "" || !safeCluster.MatchString(str(v, "cluster"))) {
			return nil, errors.New("invalid source Pusher credentials")
		}
	}
	return v, nil
}
func nodeMessage(row Object) (Message, nodeKey, error) {
	key, ok := row["key"].(map[string]any)
	if !ok || nodeValue(key, "id") == "" || nodeValue(key, "remoteJid") == "" || nodeValue(row, "messageType") == "" {
		return Message{}, nodeKey{}, errors.New("invalid message key/type")
	}
	if _, ok := key["fromMe"].(bool); !ok {
		return Message{}, nodeKey{}, errors.New("source message direction missing")
	}
	if _, ok := row["message"].(map[string]any); !ok {
		return Message{}, nodeKey{}, errors.New("invalid source message")
	}
	number, ok := row["messageTimestamp"].(json.Number)
	if !ok {
		return Message{}, nodeKey{}, errors.New("invalid source message timestamp")
	}
	ts, e := number.Int64()
	if e != nil || ts < 0 {
		return Message{}, nodeKey{}, errors.New("invalid source message timestamp")
	}

	m := Message{SourceID: nodeValue(row, "id"), SessionID: nodeValue(row, "sessionId"), Key: key, Message: nodeJSON(row["message"]), Timestamp: int64(ts), Status: nodeValue(row, "status"), InstanceID: nodeValue(row, "instanceId"), MessageType: nodeValue(row, "messageType"), PushName: nodeValue(row, "pushName"), Participant: nodeValue(row, "participant"), Source: nodeValue(row, "source"), ContextInfo: nodeJSON(row["contextInfo"])}
	return m, nodeKey{m.InstanceID, nodeValue(key, "id"), nodeValue(key, "remoteJid")}, nil
}
func nodeTemplate(row Object) ([]TemplateComponent, error) {
	if e := templateIdentity(nodeValue(row, "name"), nodeValue(row, "language")); e != nil {
		return nil, e
	}
	raw := nodeJSON(row["components"])
	var items []TemplateComponent
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if d.Decode(&items) != nil {
		return nil, errors.New("unsupported source local template components")
	}
	return validateTemplate(items)
}
func (v *nodeMigrationValidator) adjust(key string) { v.report.Adjustments[key]++ }
func (v *nodeMigrationValidator) validate(table string, row Object) error {
	if table == nodeSpeechTable {
		return v.validateNodeSpeechHistory(row)
	}
	if nodeManagerModel(table) {
		return v.validateNodeManager(table, row)
	}
	id := nodeValue(row, "id")
	if !migrationID.MatchString(id) {
		return errors.New("invalid source record identity")
	}
	instance := nodeValue(row, "instanceId")
	if table != "Instance" && !v.instances[instance] {
		return errors.New("source record references an unknown instance")
	}
	if nodeIntegrationRecord(table) {
		return v.validateNodeIntegrationRecord(table, row)
	}
	if spec, ok := nodeBotSpec(table); ok {
		return v.validateNodeBot(spec, row)
	}
	switch table {
	case "Instance":
		provider := nodeValue(row, "integration")
		if provider != "WHATSAPP-ZAPO" && provider != "WHATSAPP-BAILEYS" && provider != "WHATSAPP-WHATSMEOW" && provider != metaProvider {
			return errors.New("source instance provider not supported by this migration")
		}
		name, token := nodeValue(row, "name"), nodeValue(row, "token")
		if !namePattern.MatchString(name) || token == "" || len(token) > 512 || strings.ContainsRune(token, 0) || v.names[name] || (provider != metaProvider && v.tokens[digest(token)]) || v.instances[id] {
			return errors.New("source instance contains invalid or duplicate name/token/id")
		}
		number := nodeValue(row, "number")
		if provider == metaProvider {
			if !metaObjectID.MatchString(number) || !metaObjectID.MatchString(nodeValue(row, "businessId")) || v.metaPhones[number] {
				return errors.New("invalid or duplicate source Meta binding")
			}
			v.metaPhones[number] = true
		} else if number != "" && !phonePattern.MatchString(number) {
			return errors.New("invalid source instance number")
		}
		if _, ok := nodeDate(nodeValue(row, "createdAt")); !ok {
			return errors.New("source instance creation timestamp unavailable")
		}
		v.instances[id] = true
		v.names[name] = true
		if provider == metaProvider {
			v.adjust("metaBusinessLocalTokenRotated")
			v.adjust("metaBusinessRequiresVerification")
		} else {
			v.tokens[digest(token)] = true
			v.report.PairingRequired++
		}
	case "Setting":
		if v.settings[instance] {
			return errors.New("duplicate source settings")
		}
		v.settings[instance] = true
		_, e := nodeSettings(row)
		return e
	case "Webhook":
		if v.webhooks[instance] {
			return errors.New("duplicate source webhook")
		}
		v.webhooks[instance] = true
		_, e := nodeWebhook(row)
		return e
	case "Proxy", "Rabbitmq", "Sqs", "Websocket", "Pusher":
		key := table + "\x00" + instance
		if v.configs[key] {
			return errors.New("duplicate source integration config")
		}
		v.configs[key] = true
		if table == "Proxy" {
			if _, e := nodeProxyConfig(row); e != nil {
				return e
			}
			if nodeBool(row, "enabled", false) {
				v.adjust("proxyHostsRequireOperatorAllowList")
			}
		}
		if table != "Proxy" {
			if _, e := nodeEventConfig(table, row, "fixture"); e != nil {
				return e
			}
			if nodeBool(row, "enabled", false) {
				v.adjust("eventProvidersRequireOperatorConfig")
			}
		}
		if table == "Pusher" {
			v.adjust("pusherPrivateChannelDerived")
			if !nodeBool(row, "useTLS", false) {
				v.adjust("pusherTLSRequired")
			}
		}
	case "Chatwoot", "MetaCompatibility":
		key := table + "\x00" + instance
		if v.configs[key] {
			return errors.New("duplicate source integration config")
		}
		v.configs[key] = true
		if table == "Chatwoot" {
			if _, e := nodeChatwootConfig(row); e != nil {
				return e
			}
			if nodeBool(row, "enabled", true) {
				v.adjust("chatwootRequiresSecretAndInboxValidation")
			}
			if nodeBool(row, "mergeBrazilContacts", false) || nodeBool(row, "importContacts", false) || nodeBool(row, "importMessages", false) {
				v.adjust("chatwootBulkImportOrMergeNotSupported")
			}
		} else {
			if _, e := nodeMetaCompat(row); e != nil {
				return e
			}
			if nodeBool(row, "enabled", true) {
				v.adjust("metaCompatibilityRequiresActivation")
			}
		}
	case "Chat", "Contact":
		remote := nodeValue(row, "remoteJid")
		if remote == "" || strings.ContainsRune(remote, 0) {
			return errors.New("invalid source chat/contact identity")
		}
		key := instance + "\x00" + remote
		seen := v.chats
		if table == "Contact" {
			seen = v.contacts
		}
		if seen[key] {
			return errors.New("duplicate source chat/contact identity")
		}
		seen[key] = true
		for _, name := range []string{"createdAt", "updatedAt"} {
			if row[name] != nil {
				if _, ok := nodeDate(nodeValue(row, name)); !ok {
					return errors.New("invalid source chat/contact timestamp")
				}
			}
		}
		if table == "Chat" {
			num, ok := row["unreadMessages"].(json.Number)
			if !ok {
				return errors.New("invalid source unread count")
			}
			n, e := num.Int64()
			if e != nil || n < 0 {
				return errors.New("invalid source unread count")
			}
		}
	case "Message":
		if e := validateNodeMessageSession(row); e != nil {
			return e
		}
		_, _, e := nodeMessage(row)
		return e
	case "MessageUpdate":
		// Parent and duplicate status are computed by the source database in
		// the read-only snapshot, avoiding a Go map of every historical message.
		from, ok := row["fromMe"].(bool)
		if !ok || nodeValue(row, "parentInstance") != instance || nodeValue(row, "parentKeyId") != nodeValue(row, "keyId") || nodeValue(row, "parentRemoteJid") != nodeValue(row, "remoteJid") || nodeValue(row, "status") == "" || nodeValue(row, "parentFromMe") != strconv.FormatBool(from) {
			return errors.New("source receipt and message identity mismatch")
		}
		v.adjust("receiptTimestampUnknown")
		if row["pollUpdates"] != nil {
			v.adjust("receiptPollDataNotMapped")
		}
		if nodeValue(row, "participant") != "" {
			v.adjust("receiptParticipantNotMapped")
		}
		if nodeBool(row, "duplicateStatus", false) {
			v.adjust("duplicateReceiptStatusCoalesced")
		}

	case "Label":
		label := nodeValue(row, "labelId")
		if label == "" || v.labels[instance+"\x00"+label] {
			return errors.New("source label has invalid or duplicate identity")
		}
		v.labels[instance+"\x00"+label] = true
	case "LocalTemplate":
		if _, e := nodeTemplate(row); e != nil {
			return e
		}
		if n, ok := nodePositiveInt(row["version"]); !ok || n < 1 {
			return errors.New("invalid source template version")
		}
		for _, field := range []string{"createdAt", "updatedAt"} {
			if _, ok := nodeDate(nodeValue(row, field)); !ok {
				return errors.New("invalid source template dates")
			}
		}
		if row["deletedAt"] != nil {
			if _, ok := nodeDate(nodeValue(row, "deletedAt")); !ok {
				return errors.New("invalid source template deletion date")
			}
		}
		key := instance + "\x00" + nodeValue(row, "name") + "\x00" + nodeValue(row, "language")
		if v.templates[key] {
			return errors.New("duplicate source local template")
		}
		v.templates[key] = true
	}
	return nil
}

// Stable, unambiguous framing for the exact read-only rows, no credentials or
// content printed. The digest is a local snapshot confirmation, not a backup.
func nodeHash(h hash.Hash, table string, raw []byte) {
	for _, b := range [][]byte{[]byte(table), raw} {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
}
func nodeVisit(ctx context.Context, tx *sql.Tx, schema string, visit func(string, Object, []byte) error) error {
	for _, t := range nodeTables {
		filter := `"instanceId" IN ` + nodeAllowedInstanceIDs(schema)
		if t.name == "Instance" {
			filter = nodeSupportedProviders
		}
		order := pq.QuoteIdentifier(nodeManagerOrder(t.name))
		if nodeManagerModel(t.name) {
			filter = "TRUE"
			if t.name == "StorageCleanupExecution" {
				filter = `("instanceId" IS NULL OR "instanceId" IN ` + nodeAllowedInstanceIDs(schema) + ")"
			}
		}
		q := "SELECT to_jsonb(source_row)::text FROM (SELECT " + t.columns + " FROM " + pq.QuoteIdentifier(schema) + "." + pq.QuoteIdentifier(t.name) + " WHERE " + filter + " ORDER BY " + order + ") source_row ORDER BY source_row." + order
		if t.name == nodeSpeechTable {
			cols := strings.Split(t.columns, ",")
			for i := range cols {
				cols[i] = "u." + cols[i]
			}
			prefix := pq.QuoteIdentifier(schema) + "."
			q = "SELECT to_jsonb(source_row)::text FROM (SELECT " + strings.Join(cols, ",") + `, COALESCE(u."checkpoint"->'durationKnown'='true'::jsonb,false) AS "durationKnown", m."instanceId" AS "parentInstance" FROM ` + prefix + `"TranscriptionJob" u LEFT JOIN ` + prefix + `"Message" m ON u."messageId"=m."id" WHERE ` + nodeSpeechPredicate(pq.QuoteIdentifier, "u.", nodeAllowedInstanceIDs(schema), false) + `) source_row ORDER BY source_row."id"`
		}
		if t.name == "Message" || t.name == "Media" {
			cols := strings.Split(t.columns, ",")
			for i := range cols {
				cols[i] = "u." + cols[i]
			}
			prefix := pq.QuoteIdentifier(schema) + "."
			if t.name == "Message" {
				q = "SELECT to_jsonb(source_row)::text FROM (SELECT " + strings.Join(cols, ",") + `, m."instanceId" AS "sessionInstance" FROM ` + prefix + `"Message" u LEFT JOIN ` + prefix + `"IntegrationSession" m ON u."sessionId"=m."id" WHERE u."instanceId" IN ` + nodeAllowedInstanceIDs(schema) + `) source_row ORDER BY source_row."id"`
			} else {
				q = "SELECT to_jsonb(source_row)::text FROM (SELECT " + strings.Join(cols, ",") + `, m."instanceId" AS "parentInstance", m."key"->>'id' AS "parentKeyId", m."key"->>'remoteJid' AS "parentRemoteJid" FROM ` + prefix + `"Media" u LEFT JOIN ` + prefix + `"Message" m ON u."messageId"=m."id" WHERE u."instanceId" IN ` + nodeAllowedInstanceIDs(schema) + `) source_row ORDER BY source_row."id"`
			}
		}
		if t.name == "MessageUpdate" {
			cols := strings.Split(t.columns, ",")
			for i := range cols {
				cols[i] = "u." + cols[i]
			}
			prefix := pq.QuoteIdentifier(schema) + "."
			q = "SELECT to_jsonb(source_row)::text FROM (SELECT " + strings.Join(cols, ",") + `, m."instanceId" AS "parentInstance", m."key"->>'id' AS "parentKeyId", m."key"->>'remoteJid' AS "parentRemoteJid", m."key"->>'fromMe' AS "parentFromMe", (row_number() OVER(PARTITION BY u."instanceId",u."keyId",u."remoteJid",u."status" ORDER BY u."id")>1) AS "duplicateStatus" FROM ` + prefix + `"MessageUpdate" u LEFT JOIN ` + prefix + `"Message" m ON u."messageId"=m."id" WHERE u."instanceId" IN ` + nodeAllowedInstanceIDs(schema) + `) source_row ORDER BY source_row."id"`
		}

		rows, e := tx.QueryContext(ctx, q)
		if e != nil {
			return errors.New("cannot read required Node model " + t.name + " at audited schema revision")
		}
		for rows.Next() {
			var raw []byte
			if e = rows.Scan(&raw); e != nil {
				rows.Close()
				return errors.New("cannot read source row in " + t.name)
			}
			var row Object
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.UseNumber()
			if e = decoder.Decode(&row); e != nil {
				rows.Close()
				return errors.New("invalid source JSON in " + t.name)
			}
			if e = visit(t.name, row, raw); e != nil {
				rows.Close()
				return errors.New(t.name + ": " + e.Error())
			}
			clear(raw)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return errors.New("source read interrupted in " + t.name)
		}
	}
	return nil
}

var nodeUnmappedFields = map[string][]string{
	"Instance": {"profilePicUrl", "clientName", "disconnectionReasonCode", "disconnectionObject", "disconnectionAt", "updatedAt"},
	"Message":  {"chatwootMessageId", "chatwootInboxId", "chatwootConversationId", "chatwootContactInboxSourceId", "chatwootIsRead", "webhookUrl"},
}

func nodeUnmapped(ctx context.Context, tx *sql.Tx, schema string, mysqlSource bool) (map[string]int64, error) {
	quote := pq.QuoteIdentifier
	allowed := nodeAllowedInstanceIDs(schema)
	param := "$1"
	foldNames := false
	if mysqlSource {
		quote = mysqlNodeQuote
		allowed = mysqlNodeAllowed(schema)
		param = "?"
		var policy int
		if e := tx.QueryRowContext(ctx, "SELECT @@lower_case_table_names").Scan(&policy); e != nil {
			return nil, errors.New("cannot verify MySQL model name policy")
		}
		foldNames = policy != 0
	}
	rows, e := tx.QueryContext(ctx, "SELECT table_name FROM information_schema.tables WHERE table_schema="+param+" AND table_type='BASE TABLE' ORDER BY table_name", schema)
	if e != nil {
		return nil, errors.New("cannot inventory source schema")
	}
	supported := map[string]bool{"_prisma_migrations": true}
	for _, t := range nodeTables {
		name := t.name
		if foldNames {
			name = strings.ToLower(name)
		}
		supported[name] = true
	}
	var names []string
	for rows.Next() {
		var name string
		if rows.Scan(&name) != nil {
			rows.Close()
			return nil, errors.New("cannot inventory source models")
		}
		key := name
		if foldNames {
			key = strings.ToLower(key)
		}
		if !supported[key] {
			names = append(names, name)
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, errors.New("cannot inventory source models")
	}
	out := map[string]int64{}
	for _, name := range names {
		var count int64
		// Count only. In particular, never SELECT Session.creds.
		if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+quote(schema)+"."+quote(name)).Scan(&count); e != nil {
			return nil, errors.New("cannot count unmapped source model")
		}
		if count > 0 {
			out[name] = count
		}
	}
	for _, model := range nodeTables {
		if model.name == nodeSpeechTable {
			var count int64
			predicate := nodeSpeechPredicate(quote, "", allowed, mysqlSource)
			if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+quote(schema)+"."+quote(model.name)+" WHERE NOT COALESCE("+predicate+",false)").Scan(&count); e != nil {
				return nil, errors.New("cannot inventory nonterminal or unscoped source speech jobs")
			}
			if count > 0 {
				out[model.name+".nonterminalOrUnscoped"] = count
			}
			continue
		}
		if nodeManagerModel(model.name) && model.name != "StorageCleanupExecution" {
			continue
		}
		var count int64
		col := quote("instanceId")
		if model.name == "Instance" {
			col = quote("id")
		}
		if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+quote(schema)+"."+quote(model.name)+" WHERE "+col+" NOT IN "+allowed).Scan(&count); e != nil {
			return nil, errors.New("cannot inventory unsupported provider rows")
		}
		if count > 0 {
			out[model.name+".unsupportedProvider"] = count
		}
	}
	var businessUnmapped int64
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+quote(schema)+"."+quote("Instance")+" WHERE "+quote("businessId")+" IS NOT NULL AND ("+quote("integration")+" IS NULL OR "+quote("integration")+"<>'WHATSAPP-BUSINESS' OR "+quote("id")+" NOT IN "+allowed+")").Scan(&businessUnmapped); e != nil {
		return nil, errors.New("cannot inventory unmapped source business IDs")
	}
	if businessUnmapped > 0 {
		out["Instance.businessId"] = businessUnmapped
	}
	for model, fields := range nodeUnmappedFields {
		for _, field := range fields {
			var n int64
			if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+quote(schema)+"."+quote(model)+" WHERE "+quote(field)+" IS NOT NULL").Scan(&n); e != nil {
				return nil, errors.New("cannot inventory unmapped fields in " + model)
			}
			if n > 0 {
				out[model+"."+field] = n
			}
		}
	}
	return out, nil
}

// Audit and apply the same repeatable-read source snapshot. A changed plan,
// unmapped models without explicit acknowledgement, or nonempty target always
// fail closed. The public entry point returns counts and no source values.
func MigrateNode(ctx context.Context, o NodeMigrationOptions) (NodeMigrationReport, error) {
	r := NodeMigrationReport{Reference: NodeMigrationReference, ImporterFormat: nodeMigrationFormat, Mapped: map[string]int64{}, Unmapped: map[string]int64{}, Adjustments: map[string]int64{}}
	if e := refusePostgresSessionPortable(o.DataDir); e != nil {
		return r, e
	}
	u, e := url.Parse(o.SourceURI)
	if e != nil || u == nil {
		return r, errors.New("invalid source URI")
	}
	mysqlSource := u.Scheme == "mysql"
	var db *sql.DB
	var schema string
	if mysqlSource {
		db, schema, e = openMySQLNodeSource(ctx, o)
		r.SourceProvider = "mysql"
	} else {
		var uri string
		uri, schema, e = nodeSourceURI(o.SourceURI, o.SourceSchema)
		if e == nil {
			db, e = sql.Open("postgres", uri)
		}
		r.SourceProvider = "postgresql"
	}
	if e != nil || db == nil {
		return r, errors.New("source connection configuration or read-only setup invalid")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, e := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if e != nil {
		return r, errors.New("cannot begin read-only Node snapshot")
	}
	defer tx.Rollback()
	var duplicate bool
	if mysqlSource {
		var readonly bool
		if e = tx.QueryRowContext(ctx, "SELECT @@session.transaction_read_only").Scan(&readonly); e != nil || !readonly {
			return r, errors.New("source session is not read-only")
		}
		q := "SELECT EXISTS(SELECT 1 FROM " + mysqlNodeQuote(schema) + ".`Message` WHERE `instanceId` IN " + mysqlNodeAllowed(schema) + " GROUP BY `instanceId`,JSON_UNQUOTE(JSON_EXTRACT(`key`,'$.id')),JSON_UNQUOTE(JSON_EXTRACT(`key`,'$.remoteJid')) HAVING count(*)>1)"
		e = tx.QueryRowContext(ctx, q).Scan(&duplicate)
	} else {
		var readonly string
		if e = tx.QueryRowContext(ctx, "SHOW transaction_read_only").Scan(&readonly); e != nil || readonly != "on" {
			return r, errors.New("source transaction is not read-only")
		}
		e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM `+pq.QuoteIdentifier(schema)+`."Message" WHERE "instanceId" IN `+nodeAllowedInstanceIDs(schema)+` GROUP BY "instanceId","key"->>'id',"key"->>'remoteJid' HAVING count(*)>1)`).Scan(&duplicate)
	}
	if e != nil {
		return r, errors.New("cannot validate source message key uniqueness")
	}

	if duplicate {
		return r, errors.New("duplicate WhatsApp message key in source")
	}
	h := sha256.New()
	nodeHash(h, "reference", []byte(NodeMigrationReference))
	nodeHash(h, "importer-format", []byte(nodeMigrationFormat))
	nodeHash(h, "source-provider", []byte(r.SourceProvider))
	v := newNodeValidator(&r)
	visit := nodeVisit
	if mysqlSource {
		visit = mysqlNodeVisit
	}
	e = visit(ctx, tx, schema, func(table string, row Object, raw []byte) error {
		if e := v.validate(table, row); e != nil {
			return e
		}
		r.Mapped[table]++
		nodeHash(h, table, raw)
		return nil
	})
	if e != nil {
		return r, e
	}

	if n := r.Mapped["Instance"] - r.Mapped["Setting"]; n > 0 {
		r.Adjustments["missingSettingsUseSafeDefaults"] = n
	}
	r.Unmapped, e = nodeUnmapped(ctx, tx, schema, mysqlSource)
	if e != nil {
		return r, e
	}
	b, _ := json.Marshal(r.Unmapped)
	nodeHash(h, "unmapped", b)
	b, _ = json.Marshal(r.Adjustments)
	nodeHash(h, "adjustments", b)
	r.PlanSHA256 = hex.EncodeToString(h.Sum(nil))
	r.RequiresPartialApproval = len(r.Unmapped) > 0 || r.Adjustments["receiptPollDataNotMapped"] > 0 || r.Adjustments["receiptParticipantNotMapped"] > 0 || r.Adjustments["duplicateReceiptStatusCoalesced"] > 0 || r.Adjustments["missingSettingsUseSafeDefaults"] > 0 || r.Adjustments["pusherPrivateChannelDerived"] > 0 || r.Adjustments["pusherTLSRequired"] > 0 || r.Adjustments["chatwootRequiresSecretAndInboxValidation"] > 0 || r.Adjustments["chatwootBulkImportOrMergeNotSupported"] > 0 || r.Adjustments["metaCompatibilityRequiresActivation"] > 0 || r.Adjustments["botRequiresActivation"] > 0 || r.Adjustments["botCredentialNeedsReview"] > 0 || r.Adjustments["botSourceOptionsRequireReview"] > 0 || r.Adjustments["botFallbackNotMapped"] > 0 || r.Adjustments["metaBusinessLocalTokenRotated"] > 0 || r.Adjustments["metaBusinessRequiresVerification"] > 0 || r.Adjustments["managerSettingsRequireReview"] > 0 || r.Adjustments["cleanupExecutionInterrupted"] > 0 || r.Adjustments["integrationSnapshotRequiresVerification"] > 0 || r.Adjustments["mediaBytesRequireRecovery"] > 0 || r.Adjustments["speechHistoryRequiresRecovery"] > 0
	if r.Mapped["Instance"] == 0 {
		return r, errors.New("source contains no supported WhatsApp instances")
	}
	if o.ExpectedPlan == "" {
		return r, nil
	}
	if !migrationDigest.MatchString(o.ExpectedPlan) || !eq(o.ExpectedPlan, r.PlanSHA256) {
		return r, errors.New("source plan changed; rerun dry-run")
	}
	if r.RequiresPartialApproval && !o.AllowPartial {
		return r, errors.New("source has unmapped or coalesced records; explicit partial import approval required")
	}
	if o.DataDir == "" {
		return r, errors.New("explicit target DATA_DIR required")
	}
	if e = applyNodeSnapshot(ctx, tx, schema, o.DataDir, &r, mysqlSource); e != nil {
		return r, e
	}
	return r, nil
}

func applyNodeSnapshot(ctx context.Context, source *sql.Tx, schema, dir string, r *NodeMigrationReport, mysqlSource bool) error {
	s, e := openStoreConfigured(dir)
	if e != nil {
		return errors.New("cannot open target application store")
	}
	defer s.Close()
	tx, e := s.db.Begin()
	if e != nil {
		return errors.New("cannot begin target transaction")
	}
	defer tx.Rollback()
	var previous string
	e = tx.QueryRow("SELECT plan_sha256 FROM node_migration_runs WHERE plan_sha256=?", r.PlanSHA256).Scan(&previous)
	if e == nil {
		r.AlreadyApplied = true
		return nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return errors.New("cannot verify target migration history")
	}
	for _, table := range []string{"instances", "manager_settings", "storage_executions", "diagnostic_events", "speech_jobs", "outbox", "node_migration_runs"} {
		var n int64
		if e = tx.QueryRow("SELECT count(*) FROM " + table).Scan(&n); e != nil || n != 0 {
			return errors.New("target application store is not empty; import refused")
		}
	}
	visit := nodeVisit
	if mysqlSource {
		visit = mysqlNodeVisit
	}
	e = visit(ctx, source, schema, func(table string, row Object, _ []byte) error { return writeNodeRow(s, tx, table, row) })
	if e != nil {
		return e
	}
	stored := *r
	stored.Applied = true
	record, _ := json.Marshal(stored)
	if _, e = tx.Exec("INSERT INTO node_migration_runs(plan_sha256,applied_at,report) VALUES(?,?,?)", r.PlanSHA256, nowISO(), string(record)); e != nil {
		return errors.New("cannot record target migration receipt")
	}
	if e = tx.Commit(); e != nil {
		return errors.New("target commit not confirmed; verify migration receipt before retrying")
	}
	r.Applied = true
	return nil
}
func writeNodeRow(s *Store, tx *portableTx, table string, row Object) error {
	if table == nodeSpeechTable {
		return writeNodeSpeechHistory(s, tx, row)
	}
	if nodeManagerModel(table) {
		return writeNodeManager(tx, table, row)
	}
	if nodeIntegrationRecord(table) {
		return writeNodeIntegrationRecord(s, tx, table, row)
	}
	if spec, ok := nodeBotSpec(table); ok {
		return writeNodeBot(s, tx, spec, row)
	}
	id, instance := nodeValue(row, "id"), nodeValue(row, "instanceId")
	var e error
	switch table {
	case "Instance":
		sourceProvider := nodeValue(row, "integration")
		token := nodeValue(row, "token")
		localToken := token
		targetProvider := "WHATSAPP-WHATSMEOW"
		if sourceProvider == metaProvider {
			random := make([]byte, 32)
			if _, x := rand.Read(random); x != nil {
				return errors.New("cannot generate separate local Meta token")
			}
			localToken = hex.EncodeToString(random)
			clear(random)
			targetProvider = metaProvider
		}
		sealed, x := s.seal(id, localToken)
		if x != nil {
			return errors.New("cannot encrypt target instance token")
		}
		settings, _ := json.Marshal(nodeDefaultSettings())
		wh, _ := json.Marshal(Webhook{Events: []string{}, Additional: []Target{}})
		created, _ := nodeDate(nodeValue(row, "createdAt"))
		// Always start disconnected. Existing IDs and API tokens are preserved;
		// source provider is recorded for audit, not represented as a session.
		_, e = tx.Exec("INSERT INTO instances(id,name,integration,number,token_hash,token_cipher,created_at,owner_jid,profile_name,settings,webhook) VALUES(?,?,?,?,?,?,?,?,?,?,?)", id, nodeValue(row, "name"), targetProvider, nodeValue(row, "number"), digest(localToken), sealed, created, nodeValue(row, "ownerJid"), nodeValue(row, "profileName"), string(settings), string(wh))
		if e == nil && sourceProvider == metaProvider {
			binding := metaBinding{PhoneID: nodeValue(row, "number"), BusinessID: nodeValue(row, "businessId"), Token: token, Display: digitsPhone(nodeValue(row, "ownerJid")), Name: nodeValue(row, "profileName"), Active: false}
			raw, _ := json.Marshal(binding)
			cipher, x := s.seal("meta:"+id, string(raw))
			if x != nil {
				return errors.New("cannot encrypt source official Meta credential")
			}
			_, e = tx.Exec("INSERT INTO meta_bindings(instance_id,phone_id,business_id,cipher,active) VALUES(?,?,?,?,?)", id, binding.PhoneID, binding.BusinessID, cipher, false)
		}
		if e == nil {
			_, e = tx.Exec("INSERT INTO node_migration_instances(instance_id,source_provider,source_state) VALUES(?,?,?)", id, sourceProvider, nodeValue(row, "connectionStatus"))
		}
	case "Setting":
		v, x := nodeSettings(row)
		if x != nil {
			return x
		}
		b, _ := json.Marshal(v)
		_, e = tx.Exec("UPDATE instances SET settings=? WHERE id=?", string(b), instance)
	case "Webhook":
		v, x := nodeWebhook(row)
		if x != nil {
			return x
		}
		b, _ := json.Marshal(v)
		_, e = tx.Exec("UPDATE instances SET webhook=? WHERE id=?", string(b), instance)
	case "Proxy":
		v, x := nodeProxyConfig(row)
		if x != nil {
			return x
		}
		cipher, x := s.seal("proxy:"+instance, nodeValue(row, "password"))
		if x != nil {
			return errors.New("cannot encrypt proxy credential")
		}
		v["passwordCipher"] = cipher
		b, _ := json.Marshal(v)
		_, e = tx.Exec("INSERT INTO manager_settings(key,version,body) VALUES(?,?,?)", "proxy:"+instance, 2, string(b))
	case "Rabbitmq", "Sqs", "Websocket", "Pusher":
		var instanceName string
		if x := tx.QueryRow("SELECT name FROM instances WHERE id=?", instance).Scan(&instanceName); x != nil {
			return errors.New("missing target instance")
		}
		v, x := nodeEventConfig(table, row, instanceName)
		if x != nil {
			return x
		}
		b, _ := json.Marshal(v)
		provider := strings.ToLower(table)
		cipher, x := s.seal("event:"+instance+":"+provider, string(b))
		if x != nil {
			return errors.New("cannot encrypt event configuration")
		}
		_, e = tx.Exec("INSERT INTO external_event_config(instance_id,provider,cipher) VALUES(?,?,?)", instance, provider, cipher)
	case "Chatwoot":
		cfg, x := nodeChatwootConfig(row)
		if x != nil {
			return x
		}
		raw, _ := json.Marshal(cfg)
		cipher, x := s.seal("cw:"+instance, string(raw))
		if x != nil {
			return errors.New("cannot encrypt Chatwoot configuration")
		}
		_, e = tx.Exec("INSERT INTO chatwoot_config(instance_id,cipher) VALUES(?,?)", instance, cipher)
	case "MetaCompatibility":
		cfg, x := nodeMetaCompat(row)
		if x != nil {
			return x
		}
		raw, _ := json.Marshal(cfg)
		_, e = tx.Exec("INSERT INTO manager_settings(key,version,body) VALUES(?,?,?)", graphConfigKey(instance), 1, string(raw))
		if e == nil {
			_, e = tx.Exec("INSERT INTO meta_compat(instance_id,url) VALUES(?,?)", instance, nodeValue(row, "webhookUrl"))
		}
	case "Chat", "Contact":
		remote := nodeValue(row, "remoteJid")
		body := Object{"id": id, "instanceId": instance, "remoteJid": remote, "metadataSource": "node-migration-snapshot", "createdAt": row["createdAt"], "updatedAt": row["updatedAt"]}
		var ts int64
		if value, ok := nodeDate(nodeValue(row, "createdAt")); ok {
			body["createdAt"] = value
		}
		if value, ok := nodeDate(nodeValue(row, "updatedAt")); ok {
			body["updatedAt"] = value
			when, _ := time.Parse(time.RFC3339Nano, value)
			ts = when.Unix()
		}
		if table == "Chat" {
			body["name"] = row["name"]
			body["labels"] = row["labels"]
			body["unreadMessages"] = row["unreadMessages"]
			b, _ := json.Marshal(body)
			_, e = tx.Exec("INSERT INTO node_chat_metadata(instance_id,remote_jid,updated_ts,body) VALUES(?,?,?,?)", instance, remote, ts, string(b))
		} else {
			body["pushName"] = row["pushName"]
			body["profilePicUrl"] = row["profilePicUrl"]
			contactClassification(body)
			b, _ := json.Marshal(body)
			_, e = tx.Exec("INSERT INTO node_contact_metadata(instance_id,remote_jid,source_id,push_name,body) VALUES(?,?,?,?,?)", instance, remote, id, nodeValue(row, "pushName"), string(b))
		}
	case "Message":
		m, k, x := nodeMessage(row)
		if x != nil {
			return x
		}
		b, _ := json.Marshal(m)
		_, e = tx.Exec("INSERT INTO messages(instance_id,id,remote_jid,ts,body) VALUES(?,?,?,?,?)", instance, k.id, k.jid, m.Timestamp, string(b))
		if e == nil {
			e = writeNodeMessageSession(s, tx, row, m, k)
		}
	case "MessageUpdate":
		_, e = tx.Exec("INSERT OR IGNORE INTO message_updates(instance_id,key_id,remote_jid,status,ts) VALUES(?,?,?,?,?)", instance, nodeValue(row, "keyId"), nodeValue(row, "remoteJid"), nodeValue(row, "status"), int64(0))
	case "Label":
		label := nodeValue(row, "labelId")
		b, _ := json.Marshal(Object{"id": label, "name": nodeValue(row, "name"), "color": nodeValue(row, "color"), "predefinedId": nodeValue(row, "predefinedId"), "sourceId": id, "createdAt": row["createdAt"], "updatedAt": row["updatedAt"]})
		_, e = tx.Exec("INSERT INTO labels(instance_id,id,body) VALUES(?,?,?)", instance, label, string(b))
	case "LocalTemplate":
		c, x := nodeTemplate(row)
		if x != nil {
			return x
		}
		b, _ := json.Marshal(c)
		created, _ := nodeDate(nodeValue(row, "createdAt"))
		updated, _ := nodeDate(nodeValue(row, "updatedAt"))
		version, _ := nodePositiveInt(row["version"])
		_, e = tx.Exec("INSERT INTO local_templates(id,instance_id,name,language,components,enabled,version,created,updated,deleted) VALUES(?,?,?,?,?,?,?,?,?,?)", id, instance, nodeValue(row, "name"), nodeValue(row, "language"), string(b), nodeBool(row, "enabled", true), version, created, updated, row["deletedAt"] != nil)
	}
	if e != nil {
		return errors.New("target record insert failed; transaction rolled back")
	}
	return nil
}
