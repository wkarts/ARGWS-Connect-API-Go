package connect

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

// This test is built into a disposable Linux fixture binary, not a release.
// It is never enabled in ordinary test runs or against real account data.
func TestDockerBackupFixture(t *testing.T) {
	mode := os.Getenv("CONNECT_DOCKER_BACKUP_FIXTURE")
	if mode == "" {
		t.Skip("isolated backup fixture only")
	}
	if mode != "seed" && mode != "verify" && mode != "delete" {
		t.Fatal("invalid fixture mode")
	}
	dir := os.Getenv("DATA_DIR")
	if !filepath.IsAbs(dir) || !pgSessionsSelected() {
		t.Fatal("fixture requires isolated PG DATA_DIR")
	}
	marker := filepath.Join(dir, "backup-fixture-only")
	if _, e := os.Stat(marker); e != nil {
		t.Fatal("fixture marker required")
	}
	s, e := openStoreConfigured(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	s.pgSessions, e = initPGSessionStore(dir, s)
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	type evidence struct{ JID, Noise, Address, Session, Token string }
	expected := map[string]evidence{}
	filename := filepath.Join(dir, "fixture-auth-evidence.json")
	names := []string{"fixture-default-one", "fixture-default-two"}
	if mode != "seed" {
		raw, e := os.ReadFile(filename)
		if e != nil || json.Unmarshal(raw, &expected) != nil {
			t.Fatal("fixture evidence unavailable")
		}
	}
	for index, name := range names {
		i, e := s.Get(name)
		if mode == "seed" && e != nil {
			tok := "fixture-token-" + name
			i = Instance{ID: uuid.NewString(), Name: name, Integration: "WHATSAPP-WHATSMEOW", TokenHash: digest(tok), Created: "2027-01-01T00:00:00Z"}
			if e = s.Insert(i, tok, Object{}, Webhook{}); e != nil {
				t.Fatal(e)
			}
		} else if e != nil {
			t.Fatal(e)
		}
		token, e := s.Token(i.ID)
		if e != nil {
			t.Fatal(e)
		}
		c, b, e := s.pgSessions.open(i)
		if e != nil {
			t.Fatal(e)
		}
		if mode == "seed" {
			x := syntheticSessionEnvelope(t).Snapshot
			if index == 1 {
				x.Device.MeJID = "550000000001:4@s.whatsapp.net"
				x.Device.MeLID = "123000000001:4@lid"
			}
			d, e := sessionDeviceFromSnapshot(c, x.Device)
			if e != nil {
				t.Fatal(e)
			}
			d.Container = b
			saveSynthetic(t, d, x)
			expected[name] = evidence{JID: d.ID.String(), Noise: digest(string(d.NoiseKey.Priv[:])), Address: x.Sessions[0].Addr,
				Session: digest(string(x.Sessions[0].Session)), Token: digest(token)}
			if _, e = s.db.Exec("INSERT INTO media_jobs(id,instance_id,message_id,jid,status,created,attempts,next_at) VALUES(?,?,?,?,?,?,?,?)",
				uuid.NewString(), i.ID, "fixture-message", x.Device.MeJID, "pending", 1, 0, 9999999999); e != nil {
				t.Fatal(e)
			}
			if _, e = s.db.Exec("INSERT INTO media_objects(id,instance_id,message_id,jid,object_key,kind,mimetype,created,size) VALUES(?,?,?,?,?,?,?,?,?)",
				uuid.NewString(), i.ID, "fixture-message", x.Device.MeJID, "connect-go/backup-fixture-"+name, "image", "application/octet-stream", 1, 12); e != nil {
				t.Fatal(e)
			}
		} else {
			d, e := b.device(ctx)
			if e != nil || d == nil || d.ID == nil {
				t.Fatal("restored device missing", e)
			}
			want := expected[name]
			data, e := d.Sessions.GetSession(ctx, want.Address)
			if e != nil || d.ID.String() != want.JID || digest(string(d.NoiseKey.Priv[:])) != want.Noise || digest(string(data)) != want.Session || digest(token) != want.Token {
				t.Fatal("restored token/device/Signal credentials differ")
			}
		}
		b.release()
	}
	if mode == "seed" {
		if _, e = s.db.Exec("INSERT INTO outbox(url,headers,payload,next_at) VALUES(?,?,?,?)", "https://example.invalid/fixture", "{}", "{}", 9999999999); e != nil {
			t.Fatal(e)
		}
		raw, _ := json.Marshal(expected)
		if e = os.WriteFile(filename, raw, 0600); e != nil {
			t.Fatal(e)
		}
	} else {
		var count int
		for _, table := range []string{"media_jobs", "media_objects", "outbox"} {
			if e = s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); e != nil || count < 1 {
				t.Fatal("durable queue/media missing")
			}
		}
		if mode == "delete" {
			two, e := s.Get(names[1])
			if e != nil {
				t.Fatal(e)
			}
			if e = s.Delete(two.ID); e != nil {
				t.Fatal(e)
			}
			if e = s.db.QueryRow("SELECT count(*) FROM " + s.pgSessions.deviceTable()).Scan(&count); e != nil || count != 1 {
				t.Fatal("shared auth deletion crossed instances")
			}
		}
	}
}
