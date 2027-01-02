package connect

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Source transcription.service.ts at the audited Node revision exposes
// completed, failed and cancelled jobs. Preserve the public receipt, not
// a worker, queue lease, source deletion token, or executable job.
const nodeSpeechTable = "TranscriptionJob"

func nodeSpeechPredicate(quote func(string) string, qualifier, allowed string, mysql bool) string {
	col := func(n string) string { return qualifier + quote(n) }
	instance, scope := col("instanceId"), col("scopeKey")
	expected := "'instance:' || " + instance
	if mysql {
		expected = "CONCAT('instance:'," + instance + ")"
	}
	return "(" + col("status") + " IN ('completed','failed','cancelled') AND " +
		"(" + instance + " IS NULL AND " + scope + "='admin:global' OR " +
		instance + " IS NOT NULL AND " + instance + " IN " + allowed + " AND " + scope + "=" + expected + "))"
}

var nodeSpeechPublicFields = []string{
	"id", "workerId", "messageId", "instanceId", "mode", "sourceType", "originalFilename", "sizeBytes",
	"audioHash", "provider", "model", "requestedModel", "effectiveModel", "engine", "modelRevision", "language",
	"status", "stage", "progressPercent", "processedDurationMs", "heartbeatAt", "controlHeartbeatAt",
	"engineProgressAt", "generation", "leaseExpiresAt", "deadlineAt", "cancelRequestedAt", "text",
	"detectedLanguage", "durationMs", "segments", "errorCode", "errorMessage", "attempts",
	"createdAt", "startedAt", "completedAt", "updatedAt",
}

func nodeSpeechHistory(row Object) (SpeechJob, Object, error) {
	j := SpeechJob{ID: nodeValue(row, "id"), InstanceID: nodeValue(row, "instanceId"),
		Mode: nodeValue(row, "mode"), Status: nodeValue(row, "status"), Historical: true}
	if !migrationID.MatchString(j.ID) || (j.InstanceID != "" && !migrationID.MatchString(j.InstanceID)) {
		return j, nil, errors.New("invalid source speech identity")
	}
	expected := "admin:global"
	if j.InstanceID != "" {
		expected = "instance:" + j.InstanceID
	}
	if nodeValue(row, "scopeKey") != expected || (j.InstanceID == "" && row["instanceId"] != nil) {
		return j, nil, errors.New("invalid source speech scope")
	}
	if row["messageId"] != nil {
		if j.InstanceID == "" || !migrationID.MatchString(nodeValue(row, "messageId")) ||
			nodeValue(row, "parentInstance") != j.InstanceID {
			return j, nil, errors.New("invalid source speech message relation")
		}
	}
	if j.Mode != "transcription" && j.Mode != "dictation" {
		return j, nil, errors.New("invalid source speech mode")
	}
	switch j.Status {
	case "completed", "failed", "cancelled":
	default:
		return j, nil, errors.New("nonterminal source speech job")
	}
	for _, k := range []string{"progressPercent", "processedDurationMs", "generation", "attempts", "sizeBytes", "durationMs"} {
		if row[k] == nil && (k == "sizeBytes" || k == "durationMs") {
			continue
		}
		n, ok := row[k].(json.Number)
		if !ok {
			return j, nil, errors.New("invalid source speech number")
		}
		v, e := n.Int64()
		if e != nil || v < 0 || (k == "progressPercent" && v > 100) || (k == "generation" && v < 1) {
			return j, nil, errors.New("invalid source speech number")
		}
	}
	for _, k := range []string{"workerId", "sourceType", "originalFilename", "audioHash", "provider", "model", "requestedModel", "effectiveModel", "engine", "modelRevision", "language", "stage", "text", "detectedLanguage", "errorCode", "errorMessage"} {
		if row[k] == nil && k != "sourceType" && k != "provider" && k != "model" {
			continue
		}
		if v, ok := row[k].(string); !ok || strings.ContainsRune(v, 0) {
			return j, nil, errors.New("invalid source speech text")
		}
	}
	if nodeValue(row, "sourceType") == "" || nodeValue(row, "provider") == "" || nodeValue(row, "model") == "" {
		return j, nil, errors.New("missing source speech metadata")
	}
	if _, ok := row["durationKnown"].(bool); !ok {
		return j, nil, errors.New("invalid source duration metadata")
	}
	public := Object{}
	for _, k := range nodeSpeechPublicFields {
		public[k] = row[k]
	}
	for _, k := range []string{"heartbeatAt", "controlHeartbeatAt", "engineProgressAt", "leaseExpiresAt", "deadlineAt", "cancelRequestedAt", "createdAt", "startedAt", "completedAt", "updatedAt"} {
		if row[k] == nil && k != "createdAt" && k != "updatedAt" {
			continue
		}
		date, ok := nodeDate(nodeValue(row, k))
		if !ok {
			return j, nil, errors.New("invalid source speech timestamp")
		}
		public[k] = date
	}
	j.Created, j.Updated = str(public, "createdAt"), str(public, "updatedAt")
	public["historical"] = true
	public["sourceAvailable"] = false
	public["durationKnown"] = boolv(row, "durationKnown") || j.Status == "completed"
	if nodeValue(row, "stage") == "" {
		public["stage"] = j.Status
	}
	if nodeValue(row, "effectiveModel") != "" {
		public["model"] = row["effectiveModel"]
	}
	if nodeValue(row, "requestedModel") == "" {
		public["requestedModel"] = row["model"]
	}
	// A never-started historical job has no measured queue wait.
	public["queueWaitMs"] = nil
	if started := str(public, "startedAt"); started != "" {
		start, _ := time.Parse(time.RFC3339Nano, started)
		created, _ := time.Parse(time.RFC3339Nano, j.Created)
		public["queueWaitMs"] = max(int64(0), start.Sub(created).Milliseconds())
	}
	source := Object{"scopeKey": row["scopeKey"], "sourceBucket": row["sourceBucket"], "sourceKey": row["sourceKey"],
		"sourceMimeType": row["sourceMimeType"], "sourceDeletedAt": row["sourceDeletedAt"], "sourceExpiresAt": row["sourceExpiresAt"],
		"protocolVersion": row["protocolVersion"]}
	return j, Object{"public": public, "source": source}, nil
}

func (v *nodeMigrationValidator) validateNodeSpeechHistory(row Object) error {
	j, _, e := nodeSpeechHistory(row)
	if e != nil {
		return e
	}
	if j.InstanceID != "" && !v.instances[j.InstanceID] {
		return errors.New("source speech references unknown instance")
	}
	v.adjust("speechHistoryRequiresRecovery")
	return nil
}

func speechHistoryAAD(instance, id string) string {
	return "node-speech-history:" + instance + ":" + id
}

func writeNodeSpeechHistory(s *Store, tx *portableTx, row Object) error {
	j, snapshot, e := nodeSpeechHistory(row)
	if e != nil {
		return e
	}
	raw, e := json.Marshal(snapshot)
	if e != nil {
		return errors.New("cannot encode source speech history")
	}
	j.HistoryCipher, e = s.seal(speechHistoryAAD(j.InstanceID, j.ID), string(raw))
	clear(raw)
	if e != nil {
		return errors.New("cannot encrypt source speech history")
	}
	created, _ := time.Parse(time.RFC3339Nano, j.Created)
	updated, _ := time.Parse(time.RFC3339Nano, j.Updated)
	body, e := json.Marshal(j)
	if e != nil {
		return errors.New("cannot encode history reference")
	}
	// Historical jobs have no audio or live dedup/reservation/lease. The
	// reserved idempotency namespace is not a source idempotency key.
	_, e = tx.Exec("INSERT INTO speech_jobs(id,instance_id,mode,status,idem,fingerprint,created,updated,body,audio) VALUES(?,?,?,?,?,?,?,?,?,NULL)",
		j.ID, j.InstanceID, j.Mode, j.Status, "node-history:"+j.ID, "node-history", created.Unix(), updated.Unix(), string(body))
	if e != nil {
		return errors.New("cannot store source speech history")
	}
	return nil
}
