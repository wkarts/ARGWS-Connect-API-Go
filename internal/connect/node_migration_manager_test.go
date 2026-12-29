package connect

import (
	"bytes"
	"encoding/json"
	"testing"
)

func assertImportedManager(t *testing.T, s *Store) {
	t.Helper()
	policy, e := s.config("storage", nil)
	if e != nil || boolv(policy, "enabled") || boolv(policy, "orphanCleanupEnabled") || intv(policy, "version") != 3 || intv(policy, "statusRetentionHours") != 48 || intv(policy, "runEveryHours") != 2 || policy["nextRunAt"] != nil {
		t.Fatal("cleanup was activated or configuration lost")
	}
	embedding, e := s.config("embedding", nil)
	if e != nil || boolv(embedding, "enabled") || !boolv(embedding, "configured") || intv(embedding, "version") != 7 {
		t.Fatal("embedding was activated or configuration lost")
	}
	ss := &Server{store: s}
	t.Setenv("MANAGER_IFRAME_ENABLED", "true")
	t.Setenv("MANAGER_FRAME_ANCESTORS", "https://other.fixture.invalid")
	eSet, e := ss.embeddingSettings()
	if e != nil || boolv(eSet, "enabled") || str(eSet, "effectiveFrameAncestors") != "'none'" {
		t.Fatal("environment unexpectedly enabled imported embedding")
	}
	for k, expected := range map[string]string{"node-migration:optional-service:pusher": `"pendingDisable":true`, "node-migration:StorageCleanupPolicy": `"orphanCleanupEnabled":true`, "node-migration:ManagerEmbeddingSetting": `"allowedOrigins":["https://embed.fixture.invalid"]`} {
		var raw string
		if e = s.db.QueryRow("SELECT body FROM manager_settings WHERE key=?", k).Scan(&raw); e != nil || !bytes.Contains([]byte(raw), []byte(expected)) {
			t.Fatal("manager source snapshot lost")
		}
	}
	var raw string
	if e = s.db.QueryRow("SELECT body FROM storage_executions WHERE id=?", "historical-global").Scan(&raw); e != nil || !bytes.Contains([]byte(raw), []byte("9007199254740997")) || !bytes.Contains([]byte(raw), []byte(`"historical":true`)) {
		t.Fatal("execution counter precision lost")
	}
	if e = s.db.QueryRow("SELECT body FROM storage_executions WHERE id=?", "historical-instance").Scan(&raw); e != nil || !bytes.Contains([]byte(raw), []byte(`"sourceStatus":"running"`)) || !bytes.Contains([]byte(raw), []byte(`"status":"interrupted"`)) {
		t.Fatal("historical running execution resumed or lost")
	}
	var n int
	if e = s.db.QueryRow("SELECT count(*) FROM storage_executions").Scan(&n); e != nil || n != 2 {
		t.Fatal("unexpected execution import")
	}
}

func managerFixtureRow(t *testing.T, raw string) Object {
	t.Helper()
	var r Object
	d := json.NewDecoder(bytes.NewBufferString(raw))
	d.UseNumber()
	if e := d.Decode(&r); e != nil {
		t.Fatal(e)
	}
	return r
}

func TestNodeManagerMetadataSafeImport(t *testing.T) {
	t.Setenv("DATABASE_PROVIDER", "sqlite")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	t.Setenv("DATABASE_SCHEMA", "")
	s, e := OpenStore(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	report := &NodeMigrationReport{Adjustments: map[string]int64{}}
	v := newNodeValidator(report)
	v.instances["ci_node_one"] = true
	rows := []struct{ table, raw string }{
		{"ManagerOptionalServiceSetting", `{"service":"pusher","enabled":true,"pendingDisable":true,"version":5,"createdAt":"2026-01-01T00:00:00","updatedAt":"2026-01-02T00:00:00"}`},
		{"ManagerEmbeddingSetting", `{"id":1,"configured":true,"enabled":true,"allowedOrigins":["https://embed.fixture.invalid"],"version":7,"createdAt":"2026-01-01T00:00:00","updatedAt":"2026-01-02T00:00:00"}`},
		{"StorageCleanupPolicy", `{"id":1,"enabled":true,"statusRetentionHours":48,"runEveryHours":2,"orphanCleanupEnabled":true,"orphanRetentionHours":72,"rules":[{"resource":"media","enabled":true}],"version":3,"lastRunAt":"2026-01-01T00:00:00","nextRunAt":"2026-01-02T00:00:00","leaseUntil":"2026-01-03T00:00:00","createdAt":"2026-01-01T00:00:00","updatedAt":"2026-01-02T00:00:00"}`},
		{"StorageCleanupExecution", `{"id":"historical-global","scope":"global","instanceId":null,"resource":"status-broadcast","mode":"manual","status":"completed","requested":5,"removed":3,"skipped":2,"failed":0,"freedBytes":9007199254740997,"createdAt":"2026-01-01T00:00:00","finishedAt":"2026-01-02T00:00:00"}`},
		{"StorageCleanupExecution", `{"id":"historical-instance","scope":"instance","instanceId":"ci_node_one","resource":"media","mode":"automatic","status":"running","requested":2,"removed":0,"skipped":0,"failed":0,"freedBytes":0,"createdAt":"2026-01-02T00:00:00","finishedAt":null}`},
	}
	tx, e := s.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	for _, r := range rows {
		row := managerFixtureRow(t, r.raw)
		if e = v.validate(r.table, row); e != nil {
			t.Fatal(e)
		}
		if e = writeNodeRow(s, tx, r.table, row); e != nil {
			t.Fatal(e)
		}
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	assertImportedManager(t, s)
	if report.Adjustments["managerSettingsRequireReview"] != 3 || report.Adjustments["cleanupExecutionInterrupted"] != 1 {
		t.Fatal("review adjustment missing")
	}
	if e = v.validate(rows[0].table, managerFixtureRow(t, rows[0].raw)); e == nil {
		t.Fatal("duplicate accepted")
	}
	bad := managerFixtureRow(t, rows[4].raw)
	bad["id"] = "other"
	bad["instanceId"] = "unmapped"
	if e = v.validate(rows[4].table, bad); e == nil {
		t.Fatal("unknown instance accepted")
	}
	bad = managerFixtureRow(t, rows[2].raw)
	bad["version"] = json.Number("-1")
	if _, _, _, e = nodeManagerSnapshot(rows[2].table, bad); e == nil {
		t.Fatal("bad version accepted")
	}
}
