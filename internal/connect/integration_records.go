package connect

import (
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"strings"
	"time"
)

// An encrypted migration snapshot is never interpreted as a live bot
// conversation or a provider-approved template. Active provider operations
// still query Meta; this table records receipts and preserves source metadata.
const officialTemplateRecord = "meta-template"
const historicalBotSessionRecord = "node-integration-session"
const historicalMediaRecord = "node-media"
const historicalMessageSessionRecord = "node-message-session"

func integrationRecordAAD(instance, kind, id string) string {
	return "integration-record:" + instance + ":" + kind + ":" + id
}
func encodeIntegrationRecord(s *Store, instance, kind, id string, body Object) (string, error) {
	raw, e := json.Marshal(body)
	if e != nil {
		return "", errors.New("invalid integration record")
	}
	return s.seal(integrationRecordAAD(instance, kind, id), string(raw))
}
func (s *Store) integrationRecord(instance, kind, id string) (Object, error) {
	var cipher string
	if e := s.db.QueryRow("SELECT cipher FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?", instance, kind, id).Scan(&cipher); e != nil {
		return nil, e
	}
	raw, e := s.openValue(integrationRecordAAD(instance, kind, id), cipher)
	if e != nil {
		return nil, e
	}
	var body Object
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	if e = d.Decode(&body); e != nil {
		return nil, e
	}
	return body, nil
}
func (s *Store) saveMetaTemplateReceipt(instance, name, webhook string, response Object) (Object, error) {
	id := str(response, "id")
	if !metaObjectID.MatchString(id) {
		return nil, errors.New("provider template identity not confirmed")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	body := Object{"id": uuid.NewString(), "templateId": id, "name": name, "template": response, "webhookUrl": nil, "instanceId": instance, "createdAt": now, "updatedAt": now}
	if webhook != "" {
		body["webhookUrl"] = webhook
	}
	c, e := encodeIntegrationRecord(s, instance, officialTemplateRecord, id, body)
	if e != nil {
		return nil, e
	}
	// Do not report a second local receipt for an already persisted remote ID.
	_, e = s.db.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) VALUES(?,?,?,?,?,?,?,?)", instance, officialTemplateRecord, id, id, name, c, now, now)
	if e != nil {
		return nil, e
	}
	return body, nil
}
func (s *Store) removeMetaTemplateReceipt(instance, name, id string) error {
	if id != "" {
		_, e := s.db.Exec("DELETE FROM integration_records WHERE instance_id=? AND record_kind=? AND id=?", instance, officialTemplateRecord, id)
		return e
	}
	_, e := s.db.Exec("DELETE FROM integration_records WHERE instance_id=? AND record_kind=? AND record_name=?", instance, officialTemplateRecord, name)
	return e
}
func nodeIntegrationRecord(table string) bool {
	return table == "Template" || table == "IntegrationSession" || table == "Media"
}
func nodeIntegrationText(r Object, k string, max int, required bool) error {
	x := r[k]
	if x == nil && !required {
		return nil
	}
	v, ok := x.(string)
	if !ok || (max > 0 && len(v) > max) || strings.ContainsRune(v, 0) || (required && v == "") {
		return errors.New("invalid source integration metadata")
	}
	return nil
}
func nodeIntegrationSnapshot(table string, row Object) (kind, id, remote, name, created, updated string, body Object, e error) {
	if table == "Media" {
		return nodeMediaSnapshot(row)
	}
	kind = historicalBotSessionRecord
	id = nodeValue(row, "id")
	if !migrationID.MatchString(id) {
		e = errors.New("invalid source integration identity")
		return
	}
	if e = nodeManagerDates(row, []string{"updatedAt"}, []string{"createdAt"}); e != nil {
		return
	}
	if row["createdAt"] != nil {
		created, _ = nodeDate(nodeValue(row, "createdAt"))
	}
	updated, _ = nodeDate(nodeValue(row, "updatedAt"))
	body = Object{}
	for k, x := range row {
		body[k] = x
	}
	body["metadataSource"] = "node-migration-snapshot"
	body["activationRequired"] = true
	if table == "Template" {
		kind = officialTemplateRecord
		remote = nodeValue(row, "templateId")
		id = remote
		name = nodeValue(row, "name")
		if !metaObjectID.MatchString(remote) || nodeIntegrationText(row, "name", 255, true) != nil || nodeIntegrationText(row, "webhookUrl", 500, false) != nil {
			e = errors.New("invalid source official template identity")
			return
		}
		if _, ok := row["template"].(map[string]any); !ok {
			e = errors.New("invalid source official template response")
			return
		}
	} else {
		remote = nodeValue(row, "sessionId")
		for k, max := range map[string]int{"sessionId": 255, "remoteJid": 100} {
			if e = nodeIntegrationText(row, k, max, true); e != nil {
				return
			}
		}
		for k, max := range map[string]int{"pushName": 0, "type": 100, "botId": 0} {
			if e = nodeIntegrationText(row, k, max, false); e != nil {
				return
			}
		}
		if e = nodeManagerFlags(row, "awaitUser"); e != nil {
			return
		}
		switch nodeValue(row, "status") {
		case "opened", "closed", "paused":
		default:
			e = errors.New("invalid source integration status")
			return
		}
		// Older generic IntegrationSession may coexist for the same JID or even
		// reference a deleted bot: preserve history, never restart its activity.
		body["historical"] = true
	}
	return
}
func (v *nodeMigrationValidator) validateNodeIntegrationRecord(table string, row Object) error {
	kind, id, _, _, _, _, _, e := nodeIntegrationSnapshot(table, row)
	if e != nil {
		return e
	}
	key := nodeValue(row, "instanceId") + "\x00" + kind + "\x00" + id
	if v.configs[key] {
		return errors.New("duplicate source integration record")
	}
	v.configs[key] = true
	if table == "Media" {
		parent := nodeValue(row, "instanceId") + "\x00node-media-message\x00" + nodeValue(row, "messageId")
		if v.configs[parent] {
			return errors.New("duplicate source media message association")
		}
		v.configs[parent] = true
		v.adjust("mediaBytesRequireRecovery")
	} else {
		v.adjust("integrationSnapshotRequiresVerification")
	}
	return nil
}
func writeNodeIntegrationRecord(s *Store, tx *portableTx, table string, row Object) error {
	kind, id, remote, name, created, updated, body, e := nodeIntegrationSnapshot(table, row)
	if e != nil {
		return e
	}
	instance := nodeValue(row, "instanceId")
	cipher, e := encodeIntegrationRecord(s, instance, kind, id, body)
	if e != nil {
		return errors.New("cannot encrypt integration history")
	}
	_, e = tx.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) VALUES(?,?,?,?,?,?,?,?)", instance, kind, id, remote, name, cipher, created, updated)
	if e != nil {
		return errors.New("target integration record insert failed")
	}
	return nil
}

// The original Prisma Media row has no file bytes, size, hash or bucket ID.
// Preserve its exact historical association, never publish it as a recovered
// object or sign a URL until an independently verified object is recovered.
func nodeMediaSnapshot(row Object) (kind, id, remote, name, created, updated string, body Object, e error) {
	kind = historicalMediaRecord
	id = nodeValue(row, "id")
	remote = nodeValue(row, "messageId")
	if !migrationID.MatchString(id) || !migrationID.MatchString(remote) ||
		nodeValue(row, "parentInstance") != nodeValue(row, "instanceId") ||
		nodeValue(row, "parentKeyId") == "" || nodeValue(row, "parentRemoteJid") == "" {
		e = errors.New("invalid source media parent")
		return
	}
	for _, k := range []string{"fileName", "type", "mimetype"} {
		if e = nodeIntegrationText(row, k, 0, true); e != nil {
			return
		}
	}
	if row["createdAt"] != nil {
		date, ok := row["createdAt"].(string)
		if !ok {
			e = errors.New("invalid source media date")
			return
		}
		// The PostgreSQL source uses DATE, while the MySQL source uses
		// TIMESTAMP. Preserve whichever precision the source actually has.
		if _, err := time.Parse("2006-01-02", date); err == nil {
			created = date
		} else if normalized, ok := nodeDate(date); ok {
			created = normalized
		} else {
			e = errors.New("invalid source media date")
			return
		}
	}
	body = Object{}
	for k, x := range row {
		body[k] = x
	}
	if created != "" {
		body["createdAt"] = created
	}
	body["metadataSource"] = "node-migration-snapshot"
	body["historical"] = true
	body["bytesRecovered"] = false
	return
}

func validateNodeMessageSession(row Object) error {
	if row["sessionId"] == nil {
		return nil
	}
	id, ok := row["sessionId"].(string)
	if !ok || !migrationID.MatchString(id) || nodeValue(row, "sessionInstance") != nodeValue(row, "instanceId") {
		return errors.New("source message/session relationship mismatch")
	}
	return nil
}

// Preserve the original link independently of the live message upsert. A
// later history-sync event can replace the displayed payload, but cannot
// erase the source relationship or cause a historical bot to resume.
func writeNodeMessageSession(s *Store, tx *portableTx, row Object, m Message, k nodeKey) error {
	if m.SessionID == "" {
		return nil
	}
	if e := validateNodeMessageSession(row); e != nil {
		return e
	}
	body := Object{"metadataSource": "node-migration-snapshot", "historical": true, "sourceMessageId": m.SourceID, "sourceSessionId": m.SessionID, "key": m.Key, "messageTimestamp": m.Timestamp}
	cipher, e := encodeIntegrationRecord(s, k.instance, historicalMessageSessionRecord, m.SourceID, body)
	if e != nil {
		return errors.New("cannot encrypt source message/session link")
	}
	_, e = tx.Exec("INSERT INTO integration_records(instance_id,record_kind,id,remote_id,record_name,cipher,created,updated) VALUES(?,?,?,?,?,?,?,?)", k.instance, historicalMessageSessionRecord, m.SourceID, m.SessionID, "", cipher, "", "")
	if e != nil {
		return errors.New("cannot store source message/session link")
	}
	return nil
}
