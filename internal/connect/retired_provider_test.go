package connect

import (
	"context"
	"strings"
	"testing"
)

// The operational module was withdrawn. Historical rows and backup schema
// must survive unchanged, without network activation or a WhatsApp engine.
func TestRetiredProviderInertAndPreserved(t *testing.T) {
	s, engines := setup(t)
	const legacy = "GOOGLE-FIND-HUB"
	const loc = "retired-instance"
	const token = "retired-fixture-token"
	const id = "retired-fixture-id"
	i := Instance{ID: id, Name: loc, Integration: legacy, TokenHash: digest(token), Created: nowISO()}
	if err := s.store.Insert(i, token, Object{}, Webhook{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.db.Exec("INSERT INTO findhub_bindings(instance_id,remote_name,token_cipher) VALUES(?,?,?)", id, "fixture-only", "encrypted-fixture-placeholder"); err != nil {
		t.Fatal(err)
	}
	if err := s.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if engines[loc] != nil {
		t.Fatal("retired provider instantiated")
	}
	want(t, s, "POST", "/instance/create", adminKey, `{"instanceName":"new-retired","integration":"GOOGLE-FIND-HUB"}`, 501)
	want(t, s, "GET", "/findhub/devices/"+loc, token, "", 404)
	want(t, s, "GET", "/instance/connectionState/"+loc, token, "", 501)
	create(t, s, "valid-wa", "valid-wa-token")
	b := want(t, s, "GET", "/instance/fetchInstances", adminKey, "", 200)
	if strings.Contains(string(b), loc) || !strings.Contains(string(b), "valid-wa") {
		t.Fatal("retired provider exposed or active instance missing")
	}
	still, err := s.store.Get(loc)
	if err != nil || still.ID != id || still.Integration != legacy {
		t.Fatal("historical record removed")
	}
	var cipher string
	if err = s.store.db.QueryRow("SELECT token_cipher FROM findhub_bindings WHERE instance_id=?", id).Scan(&cipher); err != nil || cipher != "encrypted-fixture-placeholder" {
		t.Fatal("historical binding altered")
	}
}
