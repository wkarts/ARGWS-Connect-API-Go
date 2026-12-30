package connect

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestImportedMetaWebhookRequiresExplicitActivation(t *testing.T) {
	t.Setenv("META_COMPAT_ENABLED", "true")
	s, _ := setup(t)
	// This test checks persistence and authorization only. Stop all outbound
	// workers before creating even synthetic webhook config.
	s.cancel()
	s.wg.Wait()
	create(t, s, "migrated", "migrated-fixture-token")
	create(t, s, "other", "other-fixture-token")
	i, e := s.store.Get("migrated")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.store.db.Exec("UPDATE instances SET number=? WHERE id=?", "5511999991234", i.ID); e != nil {
		t.Fatal(e)
	}
	i, e = s.store.Get("migrated")
	if e != nil {
		t.Fatal(e)
	}
	tx, e := s.store.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	row := Object{"id": "meta-source", "instanceId": i.ID, "enabled": true, "webhookUrl": "https://fixture.invalid/graph"}
	if e = writeNodeRow(s.store, tx, "MetaCompatibility", row); e != nil {
		tx.Rollback()
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	read := func(token string) Object {
		raw := want(t, s, "GET", "/compat/meta/migrated", token, "", 200)
		var v Object
		if json.Unmarshal(raw, &v) != nil {
			t.Fatal("invalid config response")
		}
		return v
	}
	cfg := read("migrated-fixture-token")
	if cfg["enabled"] != true || cfg["webhookEnabled"] != false || cfg["migrationRequiresActivation"] != true || cfg["webhookUrl"] != "https://fixture.invalid/graph" {
		t.Fatal("migrated config lost or activated")
	}
	want(t, s, "GET", "/compat/meta/migrated", "other-fixture-token", "", 401)
	want(t, s, "PUT", "/compat/meta/migrated", "migrated-fixture-token", `{"webhookUrl":"https://fixture.invalid/revised"}`, 200)
	if cfg = read("migrated-fixture-token"); cfg["enabled"] != true || cfg["webhookEnabled"] != false {
		t.Fatal("URL update silently enabled outbound webhook")
	}
	req := httptest.NewRequest("POST", "/graph/v20.0/5511999991234/messages", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer migrated-fixture-token")
	req.SetPathValue("version", "v20.0")
	req.SetPathValue("phoneNumberId", "5511999991234")
	if _, e = s.graphAuthorize(req); e != nil {
		t.Fatal("native Graph must not require webhook activation", e)
	}
	m := Message{Key: Object{"id": "fixture-in", "remoteJid": "5511999997777@s.whatsapp.net", "fromMe": false}, Timestamp: 1730000000, Message: json.RawMessage(`{"conversation":"synthetic"}`), MessageType: "conversation"}
	s.graphEvent(i, Event{Name: "messages.upsert", Message: &m})
	var n int
	if e = s.store.db.QueryRow("SELECT count(*) FROM outbox").Scan(&n); e != nil || n != 0 {
		t.Fatal("disabled webhook queued")
	}
	want(t, s, "PUT", "/compat/meta/migrated", "migrated-fixture-token", `{"enabled":true}`, 200)
	if cfg = read("migrated-fixture-token"); cfg["enabled"] != true || cfg["webhookEnabled"] != true || cfg["migrationRequiresActivation"] != false {
		t.Fatal("explicit activation not applied")
	}
	if _, e = s.graphAuthorize(req); e != nil {
		t.Fatal("activated Graph authorization failed")
	}
	s.graphEvent(i, Event{Name: "messages.upsert", Message: &m})
	if e = s.store.db.QueryRow("SELECT count(*) FROM outbox WHERE url=?", "https://fixture.invalid/revised").Scan(&n); e != nil || n != 1 {
		t.Fatal("activated webhook not queued")
	}
	want(t, s, "PUT", "/compat/meta/migrated", "migrated-fixture-token", `{"enabled":false}`, 200)
	if _, e = s.graphAuthorize(req); e == nil {
		t.Fatal("disabled Graph authorization allowed")
	}
	if e = s.store.Delete(i.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.store.db.QueryRow("SELECT count(*) FROM manager_settings WHERE key=?", graphConfigKey(i.ID)).Scan(&n); e != nil || n != 0 {
		t.Fatal("instance configuration orphaned")
	}
}

func TestImportedOfficialMetaRequiresVerifiedBinding(t *testing.T) {
	t.Setenv("META_BUSINESS_ENABLED", "true")
	s, _ := setup(t)
	s.cancel()
	s.wg.Wait()
	tx, e := s.store.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	source := "synthetic-cloud-access-token"
	row := Object{"id": "cloud-fixture", "name": "cloud-fixture", "integration": metaProvider, "number": "123456789012345", "businessId": "987654321012345", "token": source, "createdAt": "2026-01-01T00:00:00Z", "connectionStatus": "open"}
	if e = writeNodeRow(s.store, tx, "Instance", row); e != nil {
		tx.Rollback()
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	i, e := s.store.Get("cloud-fixture")
	if e != nil {
		t.Fatal(e)
	}
	if e := s.Restore(context.Background()); e != nil {
		t.Fatal("legacy provider blocked server startup", e)
	}
	if _, e := s.engine(i); !errors.Is(e, ErrUnsupported) {
		t.Fatal("retired provider must remain inactive", e)
	}
	b, e := s.store.metaGet(i.ID)
	if e != nil || b.Active || b.Token != source {
		t.Fatal("historical binding not preserved inactive")
	}
	local, e := s.store.Token(i.ID)
	if e != nil || local == source || local == "" {
		t.Fatal("historical credential reused as local token")
	}
	want(t, s, "GET", "/instance/connectionState/cloud-fixture", source, "", 401)
	body := want(t, s, "GET", "/instance/connectionState/cloud-fixture", local, "", 200)
	var status Object
	if json.Unmarshal(body, &status) != nil || str(asObject(status["instance"]), "state") != "close" || str(status, "reason") != "external-provider-retired" {
		t.Fatal("retired provider status invalid")
	}
	want(t, s, "GET", "/instance/connect/cloud-fixture", local, "", 501)

}
