package connect

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

// Source MySQL is the audited Prisma MySQL schema, not an adapter that
// pretends PostgreSQL JSON/identifier syntax is portable. Explicit column
// projection and Go decoding preserve scalar types, nulls and JSON numbers.
func mysqlNodeQuote(id string) string { return "`" + strings.ReplaceAll(id, "`", "``") + "`" }
func mysqlNodeProviders() string {
	return "(`integration` IN ('WHATSAPP-ZAPO','WHATSAPP-BAILEYS','WHATSAPP-WHATSMEOW') OR (`integration`='WHATSAPP-BUSINESS' AND REGEXP_LIKE(`number`,'^[0-9]{8,25}$') AND REGEXP_LIKE(`businessId`,'^[0-9]{8,25}$') AND `token` IS NOT NULL AND `token`<>''))"
}
func mysqlNodeAllowed(schema string) string {
	return "(SELECT `id` FROM " + mysqlNodeQuote(schema) + ".`Instance` WHERE " + mysqlNodeProviders() + ")"
}

func openMySQLNodeSource(ctx context.Context, o NodeMigrationOptions) (*sql.DB, string, error) {
	cfg, name, e := mysqlConnection(databaseOptions{provider: "mysql", uri: o.SourceURI, schema: o.SourceSchema})
	if e != nil {
		return nil, "", e
	}
	// Match the driver's UTC time decoding to MySQL session TIMESTAMP rendering.
	cfg.Params["time_zone"] = "'+00:00'"
	c, e := mysql.NewConnector(cfg)
	if e != nil {
		return nil, "", errors.New("invalid Node MySQL source")
	}
	db := sql.OpenDB(c)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	// MySQL's session default is explicit in addition to the driver's
	// START TRANSACTION READ ONLY option at BeginTx.
	if _, e = db.ExecContext(ctx, "SET SESSION TRANSACTION READ ONLY"); e != nil {
		db.Close()
		return nil, "", errors.New("cannot enforce MySQL source read-only mode")
	}
	var version, actual string
	if e = db.QueryRowContext(ctx, "SELECT VERSION(),DATABASE()").Scan(&version, &actual); e != nil || actual != name || !strings.HasPrefix(version, "8.4.") {
		db.Close()
		return nil, "", errors.New("MySQL 8.4 audited source database required")
	}
	return db, name, nil
}

var mysqlNodeBoolFields = map[string]bool{"durationKnown": true, "awaitUser": true, "configured": true, "pendingDisable": true, "orphanCleanupEnabled": true, "enabled": true, "rejectCall": true, "groupsIgnore": true, "alwaysOnline": true, "readMessages": true, "readStatus": true, "syncFullHistory": true, "webhookByEvents": true, "webhookBase64": true, "fromMe": true, "useTLS": true, "duplicateStatus": true, "signMsg": true, "reopenConversation": true, "conversationPending": true, "mergeBrazilContacts": true, "importContacts": true, "importMessages": true}
var mysqlNodeJSONFields = map[string]bool{"TranscriptionJob.segments": true, "Template.template": true, "IntegrationSession.context": true, "IntegrationSession.parameters": true, "ManagerEmbeddingSetting.allowedOrigins": true, "StorageCleanupPolicy.rules": true, "Webhook.headers": true, "Webhook.events": true, "Webhook.phoneNumbers": true, "Webhook.additionalTargets": true, "Rabbitmq.events": true, "Sqs.events": true, "Websocket.events": true, "Pusher.events": true, "Message.key": true, "Message.message": true, "Message.contextInfo": true, "MessageUpdate.pollUpdates": true, "Chat.labels": true, "LocalTemplate.components": true, "Chatwoot.ignoreJids": true}

func mysqlNodeValue(model, column string, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	if mysqlNodeJSONFields[model+"."+column] || nodeBotFieldKind(model, column) == "j" {
		var raw []byte
		switch x := v.(type) {
		case []byte:
			raw = x
		case string:
			raw = []byte(x)
		default:
			return nil, errors.New("invalid source JSON column")
		}
		var decoded any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if e := d.Decode(&decoded); e != nil {
			return nil, errors.New("invalid source JSON column")
		}
		return decoded, nil
	}
	if mysqlNodeBoolFields[column] || nodeBotFieldKind(model, column) == "b" {
		switch x := v.(type) {
		case bool:
			return x, nil
		case int64:
			if x == 0 || x == 1 {
				return x == 1, nil
			}
		case uint64:
			if x == 0 || x == 1 {
				return x == 1, nil
			}
		case []byte:
			if string(x) == "0" || string(x) == "1" {
				return string(x) == "1", nil
			}
		case string:
			if x == "0" || x == "1" {
				return x == "1", nil
			}
		}
		return nil, errors.New("invalid source boolean column")
	}
	switch x := v.(type) {
	case string:
		return x, nil
	case []byte:
		return string(x), nil
	case int64:
		return json.Number(strconv.FormatInt(x, 10)), nil
	case uint64:
		return json.Number(strconv.FormatUint(x, 10)), nil
	case time.Time:
		if x.IsZero() {
			return nil, errors.New("invalid source datetime")
		}
		return x.UTC().Format(time.RFC3339Nano), nil
	default:
		return nil, errors.New("unsupported source scalar column")
	}
}

func mysqlNodeVisit(ctx context.Context, tx *sql.Tx, schema string, visit func(string, Object, []byte) error) error {
	prefix := mysqlNodeQuote(schema) + "."
	for _, model := range nodeTables {
		parts := strings.Split(model.columns, ",")
		cols := make([]string, len(parts))
		for i, c := range parts {
			cols[i] = mysqlNodeQuote(strings.Trim(c, "\""))
		}
		filter := "`instanceId` IN " + mysqlNodeAllowed(schema)
		if model.name == "Instance" {
			filter = mysqlNodeProviders()
		}
		if nodeManagerModel(model.name) {
			filter = "TRUE"
			if model.name == "StorageCleanupExecution" {
				filter = "(`instanceId` IS NULL OR `instanceId` IN " + mysqlNodeAllowed(schema) + ")"
			}
		}
		q := "SELECT " + strings.Join(cols, ",") + " FROM " + prefix + mysqlNodeQuote(model.name) + " WHERE " + filter + " ORDER BY " + mysqlNodeQuote(nodeManagerOrder(model.name))
		if model.name == nodeSpeechTable {
			for i := range cols {
				cols[i] = "u." + cols[i]
			}
			q = "SELECT " + strings.Join(cols, ",") + ",CASE WHEN JSON_EXTRACT(u.`checkpoint`,'$.durationKnown')=CAST('true' AS JSON) THEN 1 ELSE 0 END AS durationKnown,m.`instanceId` AS parentInstance FROM " + prefix + "`TranscriptionJob` u LEFT JOIN " + prefix + "`Message` m ON u.`messageId`=m.`id` WHERE " + nodeSpeechPredicate(mysqlNodeQuote, "u.", mysqlNodeAllowed(schema), true) + " ORDER BY u.`id`"
		}
		if model.name == "Message" || model.name == "Media" {
			for i := range cols {
				cols[i] = "u." + cols[i]
			}
			if model.name == "Message" {
				q = "SELECT " + strings.Join(cols, ",") + ",m.`instanceId` AS sessionInstance FROM " + prefix + "`Message` u LEFT JOIN " + prefix + "`IntegrationSession` m ON u.`sessionId`=m.`id` WHERE u.`instanceId` IN " + mysqlNodeAllowed(schema) + " ORDER BY u.`id`"
			} else {
				q = "SELECT " + strings.Join(cols, ",") + ",m.`instanceId` AS parentInstance,JSON_UNQUOTE(JSON_EXTRACT(m.`key`,'$.id')) AS parentKeyId,JSON_UNQUOTE(JSON_EXTRACT(m.`key`,'$.remoteJid')) AS parentRemoteJid FROM " + prefix + "`Media` u LEFT JOIN " + prefix + "`Message` m ON u.`messageId`=m.`id` WHERE u.`instanceId` IN " + mysqlNodeAllowed(schema) + " ORDER BY u.`id`"
			}
		}
		if model.name == "MessageUpdate" {
			for i := range cols {
				cols[i] = "u." + cols[i]
			}
			q = "SELECT " + strings.Join(cols, ",") + ",m.`instanceId` AS parentInstance,JSON_UNQUOTE(JSON_EXTRACT(m.`key`,'$.id')) AS parentKeyId,JSON_UNQUOTE(JSON_EXTRACT(m.`key`,'$.remoteJid')) AS parentRemoteJid,JSON_UNQUOTE(JSON_EXTRACT(m.`key`,'$.fromMe')) AS parentFromMe,(ROW_NUMBER() OVER(PARTITION BY u.`instanceId`,u.`keyId`,u.`remoteJid`,u.`status` ORDER BY u.`id`)>1) AS duplicateStatus FROM " + prefix + "`MessageUpdate` u LEFT JOIN " + prefix + "`Message` m ON u.`messageId`=m.`id` WHERE u.`instanceId` IN " + mysqlNodeAllowed(schema) + " ORDER BY u.`id`"
		}
		rows, e := tx.QueryContext(ctx, q)
		if e != nil {
			return errors.New("cannot read required Node MySQL model " + model.name + " at audited schema revision")
		}
		names, e := rows.Columns()
		if e != nil {
			rows.Close()
			return errors.New("cannot read MySQL source column metadata")
		}
		values := make([]any, len(names))
		ptr := make([]any, len(names))
		for i := range ptr {
			ptr[i] = &values[i]
		}
		for rows.Next() {
			if e = rows.Scan(ptr...); e != nil {
				rows.Close()
				return errors.New("cannot read source row in " + model.name)
			}
			row := Object{}
			for i, name := range names {
				value, x := mysqlNodeValue(model.name, name, values[i])
				if x != nil {
					rows.Close()
					return errors.New(model.name + ": " + x.Error())
				}
				row[name] = value
			}
			raw, x := json.Marshal(row)
			if x != nil {
				rows.Close()
				return errors.New("cannot canonicalize source row")
			}
			if x = visit(model.name, row, raw); x != nil {
				rows.Close()
				return errors.New(model.name + ": " + x.Error())
			}
			clear(raw)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return errors.New("source read interrupted in " + model.name)
		}
	}
	return nil
}
