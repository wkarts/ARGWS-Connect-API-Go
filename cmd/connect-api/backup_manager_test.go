package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connect-api-go/internal/backup"
	"connect-api-go/internal/connect"
)

func TestBackupManagerActualOfflineStorageLifecycle(t *testing.T) {
	t.Setenv("DATABASE_PROVIDER", "sqlite")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	t.Setenv("DATABASE_SCHEMA", "")
	dir := t.TempDir()
	key := "fixture-backup-admin-key"
	pass := "fixture-backup-passphrase"
	open := func() (*connect.Server, error) { return connect.NewServer(dir, key, "", nil, nil) }
	initial, e := open()
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newBackupManager(ctx, dir, key, initial, open)
	defer m.Close()
	request := func(method, path, token, body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("apikey", token)
		r.Header.Set("content-type", "application/json")
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	waitJob := func() backupJob {
		t.Helper()
		deadline := time.After(12 * time.Second)
		for {
			select {
			case <-deadline:
				t.Fatal("backup job timeout")
			default:
			}
			w := request("GET", backupPrefix, key, "", 200)
			var result struct {
				Job backupJob `json:"job"`
			}
			if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
				t.Fatal(e)
			}
			if result.Job.State != "running" {
				return result.Job
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	request("POST", "/instance/create", key, `{"instanceName":"backup-fixture","integration":"WHATSAPP-WHATSMEOW","qrcode":false,"token":"synthetic-fixture-token"}`, 201)
	request("GET", backupPrefix, "unauthorized", "", 403)
	request("POST", backupPrefix, key, `{"passphrase":"`+pass+`","confirmation":"wrong"}`, 400)
	request("POST", backupPrefix, key, `{"passphrase":"`+pass+`","confirmation":"CRIAR BACKUP COM MANUTENCAO"}`, 202)
	j := waitJob()
	if j.State != "complete" || j.BackupID == "" || j.Result == nil {
		t.Fatalf("backup not complete: %+v", j)
	}
	request("GET", "/health", key, "", 200)
	b := request("GET", backupPrefix+"/"+j.BackupID+"/download", key, "", 200).Body.Bytes()
	if !bytes.HasPrefix(b, []byte(backup.Magic)) {
		t.Fatal("not encrypted archive")
	}
	request("POST", backupPrefix+"/"+j.BackupID+"/restore", key, `{"passphrase":"`+pass+`","confirmation":"RESTAURAR EM AREA ISOLADA"}`, 202)
	j2 := waitJob()
	if j2.State != "complete" || j2.RestoreID == "" || j2.ActivationPlan == "" {
		t.Fatalf("restoration not validated: %+v", j2)
	}
	stage := filepath.Join(dir, "restores", j2.RestoreID)
	if _, e = os.Stat(filepath.Join(stage, "storage-migration.pending")); e != nil {
		t.Fatal(e)
	}
	if s, e := connect.NewServer(stage, key, "", nil, nil); e == nil {
		_ = s.Close()
		t.Fatal("staged restoration auto-activated")
	}
	request("GET", "/instance/fetchInstances", key, "", 200)
	// Upload encrypted bytes and require a separate verification.
	upload := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+backupPrefix+"/upload", bytes.NewReader(b))
	upload.RemoteAddr = "127.0.0.1:12345"
	upload.Header.Set("apikey", key)
	upload.Header.Set("content-type", "application/octet-stream")
	w := httptest.NewRecorder()
	m.ServeHTTP(w, upload)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	request("POST", backupPrefix+"/"+j.BackupID+"/verify", key, `{"passphrase":"`+pass+`","confirmation":"VERIFICAR BACKUP"}`, 202)
	if jj := waitJob(); jj.State != "complete" {
		t.Fatal(jj.Message)
	}
}
func TestBackupRejectsUntrustedForwardedHTTPS(t *testing.T) {
	t.Setenv("CONNECT_BACKUP_TRUSTED_PROXY_IPS", "172.16.0.2")
	r := httptest.NewRequest("GET", "http://server.local"+backupPrefix, nil)
	r.RemoteAddr = "172.16.0.3:12345"
	r.Header.Set("X-Forwarded-Proto", "https")
	if backupSecure(r) {
		t.Fatal("untrusted proxy accepted")
	}
	r.RemoteAddr = "172.16.0.2:12345"
	if !backupSecure(r) {
		t.Fatal("configured proxy rejected")
	}
	r.Header.Set("X-Forwarded-Proto", "https, http")
	if backupSecure(r) {
		t.Fatal("ambiguous forwarded protocol accepted")
	}
}
