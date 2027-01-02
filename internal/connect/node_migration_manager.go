package connect

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Global Prisma models are projected separately: neither an instance filter
// nor a string "id" is appropriate for singleton numeric settings or service keys.
func nodeManagerModel(name string) bool {
	switch name {
	case "ManagerEmbeddingSetting", "ManagerOptionalServiceSetting", "StorageCleanupPolicy", "StorageCleanupExecution":
		return true
	}
	return false
}
func nodeManagerOrder(name string) string {
	if name == "ManagerOptionalServiceSetting" {
		return "service"
	}
	return "id"
}
func nodeManagerInt(row Object, k string, min int64) (int64, error) {
	n, ok := row[k].(json.Number)
	if !ok {
		return 0, errors.New("invalid source manager number")
	}
	x, e := n.Int64()
	if e != nil || x < min {
		return 0, errors.New("invalid source manager number")
	}
	return x, nil
}
func nodeManagerDates(row Object, required, optional []string) error {
	for _, k := range required {
		if _, ok := nodeDate(nodeValue(row, k)); !ok {
			return errors.New("invalid source manager timestamp")
		}
	}
	for _, k := range optional {
		if row[k] != nil {
			if _, ok := nodeDate(nodeValue(row, k)); !ok {
				return errors.New("invalid source manager timestamp")
			}
		}
	}
	return nil
}
func nodeManagerFlags(row Object, keys ...string) error {
	for _, k := range keys {
		if _, ok := row[k].(bool); !ok {
			return errors.New("invalid source manager flag")
		}
	}
	return nil
}
func nodeManagerSnapshot(table string, row Object) (string, int, Object, error) {
	var key string
	var ver int64 = 1
	var e error
	switch table {
	case "ManagerEmbeddingSetting", "StorageCleanupPolicy":
		id, x := nodeManagerInt(row, "id", 1)
		if x != nil || id != 1 {
			return "", 0, nil, errors.New("unsupported source singleton identity")
		}
		ver, e = nodeManagerInt(row, "version", 1)
		if e != nil || ver > 2147483647 {
			return "", 0, nil, errors.New("invalid source settings version")
		}
		key = "node-migration:" + table
		if table == "ManagerEmbeddingSetting" {
			if e = nodeManagerFlags(row, "configured", "enabled"); e != nil {
				return "", 0, nil, e
			}
			if row["allowedOrigins"] != nil {
				if _, ok := row["allowedOrigins"].([]any); !ok {
					return "", 0, nil, errors.New("invalid source origins list")
				}
			}
		} else {
			if e = nodeManagerFlags(row, "enabled", "orphanCleanupEnabled"); e != nil {
				return "", 0, nil, e
			}
			for _, k := range []string{"statusRetentionHours", "runEveryHours", "orphanRetentionHours"} {
				if _, e = nodeManagerInt(row, k, 1); e != nil {
					return "", 0, nil, e
				}
			}
			if e = nodeManagerDates(row, nil, []string{"lastRunAt", "nextRunAt", "leaseUntil"}); e != nil {
				return "", 0, nil, e
			}
		}
	case "ManagerOptionalServiceSetting":
		service := nodeValue(row, "service")
		if len(service) > 32 || !migrationID.MatchString(service) {
			return "", 0, nil, errors.New("invalid source service")
		}
		key = "node-migration:optional-service:" + service
		if e = nodeManagerFlags(row, "enabled", "pendingDisable"); e != nil {
			return "", 0, nil, e
		}
		ver, e = nodeManagerInt(row, "version", 1)
		if e != nil || ver > 2147483647 {
			return "", 0, nil, errors.New("invalid source settings version")
		}
	case "StorageCleanupExecution":
		id := nodeValue(row, "id")
		if len(id) > 64 || !migrationID.MatchString(id) {
			return "", 0, nil, errors.New("invalid source cleanup execution identity")
		}
		key = "storage-execution:" + id
		for k, n := range map[string]int{"scope": 16, "resource": 100, "mode": 20, "status": 20} {
			x := nodeValue(row, k)
			if x == "" || len(x) > n || strings.ContainsAny(x, "\x00\r\n") {
				return "", 0, nil, errors.New("invalid source cleanup execution field")
			}
		}
		scope := nodeValue(row, "scope")
		if scope != "global" && scope != "instance" {
			return "", 0, nil, errors.New("invalid source cleanup scope")
		}
		if scope == "instance" && !migrationID.MatchString(nodeValue(row, "instanceId")) {
			return "", 0, nil, errors.New("invalid source cleanup instance")
		}
		for _, k := range []string{"requested", "removed", "skipped", "failed", "freedBytes"} {
			if _, e = nodeManagerInt(row, k, 0); e != nil {
				return "", 0, nil, e
			}
		}
		if e = nodeManagerDates(row, []string{"createdAt"}, []string{"finishedAt"}); e != nil {
			return "", 0, nil, e
		}
		snapshot := Object{}
		for k, x := range row {
			snapshot[k] = x
		}
		for _, k := range []string{"createdAt", "finishedAt"} {
			if row[k] != nil {
				normalized, _ := nodeDate(nodeValue(row, k))
				snapshot[k] = normalized
			}
		}
		snapshot["source"] = "node-migration-snapshot"
		snapshot["historical"] = true
		snapshot["sourceStatus"] = row["status"]
		// An unfinished Node execution cannot still be running in this process.
		if row["finishedAt"] == nil {
			snapshot["status"] = "interrupted"
		}
		return key, 1, snapshot, nil
	default:
		return "", 0, nil, errors.New("unknown source manager model")
	}
	if e = nodeManagerDates(row, []string{"createdAt", "updatedAt"}, nil); e != nil {
		return "", 0, nil, e
	}
	return key, int(ver), Object{"model": table, "source": row, "activationRequired": true}, nil
}
func (v *nodeMigrationValidator) validateNodeManager(table string, row Object) error {
	key, _, _, e := nodeManagerSnapshot(table, row)
	if e != nil {
		return e
	}
	if v.configs[key] {
		return errors.New("duplicate source manager record")
	}
	v.configs[key] = true
	if table == "StorageCleanupExecution" {
		if id := nodeValue(row, "instanceId"); id != "" && !v.instances[id] {
			return errors.New("source cleanup execution references unknown instance")
		}
		if row["finishedAt"] == nil {
			v.adjust("cleanupExecutionInterrupted")
		}
	} else {
		v.adjust("managerSettingsRequireReview")
	}
	return nil
}

func writeNodeManager(tx *portableTx, table string, row Object) error {
	key, ver, snapshot, e := nodeManagerSnapshot(table, row)
	if e != nil {
		return e
	}
	b, e := json.Marshal(snapshot)
	if e != nil {
		return errors.New("invalid source manager snapshot")
	}
	if table == "StorageCleanupExecution" {
		date, _ := nodeDate(nodeValue(row, "createdAt"))
		when, _ := time.Parse(time.RFC3339Nano, date)
		_, e = tx.Exec("INSERT INTO storage_executions(id,ts,body) VALUES(?,?,?)", nodeValue(row, "id"), when.Unix(), string(b))
	} else {
		_, e = tx.Exec("INSERT INTO manager_settings(key,version,body) VALUES(?,?,?)", key, ver, string(b))
		if e == nil && table == "ManagerEmbeddingSetting" {
			// Prevent an environment fallback from enabling imported origins.
			origins := []string{}
			if x, ok := row["allowedOrigins"].([]any); ok {
				if y, err := frameOrigins(x); err == nil {
					origins = y
				}
			}
			body, _ := json.Marshal(Object{"version": ver, "configured": true, "enabled": false, "allowedOrigins": origins, "migrationRequiresActivation": true, "updatedAt": row["updatedAt"]})
			_, e = tx.Exec("INSERT INTO manager_settings(key,version,body) VALUES(?,?,?)", "embedding", ver, string(body))
		}
		if e == nil && table == "StorageCleanupPolicy" {
			// Never activate an imported destructive timer or orphan policy. Retention
			// values outside the supported local range remain only in the snapshot.
			bounded := func(k string, fallback, min, max int64) int64 {
				n, _ := nodeManagerInt(row, k, 1)
				if n < min || n > max {
					return fallback
				}
				return n
			}
			body, _ := json.Marshal(Object{"version": ver, "enabled": false, "statusRetentionHours": bounded("statusRetentionHours", 24, 24, 87600), "runEveryHours": bounded("runEveryHours", 24, 1, 720), "orphanCleanupEnabled": false, "orphanRetentionHours": bounded("orphanRetentionHours", 168, 24, 87600), "rules": []Object{}, "lastRunAt": row["lastRunAt"], "nextRunAt": nil, "updatedAt": row["updatedAt"], "migrationRequiresActivation": true})
			_, e = tx.Exec("INSERT INTO manager_settings(key,version,body) VALUES(?,?,?)", "storage", ver, string(body))
		}
	}
	if e != nil {
		return errors.New("target manager snapshot insert failed")
	}
	return nil
}
