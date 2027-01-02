package connect

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"connect-api-go/internal/backup"
)

func TestPortableBackupFromRealDatabaseAndSessionStore(t *testing.T) {
	t.Setenv("DATABASE_PROVIDER", "sqlite")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	t.Setenv("DATABASE_SCHEMA", "")
	src, dst := t.TempDir(), t.TempDir()
	storageMigrationFixture(t, src, databaseOptions{provider: "sqlite"})
	ensureManagerMenuConfig(src)
	pass := []byte("synthetic-backup-passphrase")
	var encrypted bytes.Buffer
	r, e := CreatePortableBackup(context.Background(), src, &encrypted, pass)
	if e != nil {
		t.Fatal(e)
	}
	if r.SourceProvider != "sqlite" || r.Files < 4 {
		t.Fatal(r)
	}
	if bytes.Contains(encrypted.Bytes(), []byte("synthetic-token-portability")) {
		t.Fatal("backup exposed secret")
	}
	if v, e := backup.Read(context.Background(), bytes.NewReader(encrypted.Bytes()), pass, ""); e != nil || v != r {
		t.Fatal(e)
	}
	rr, plan, e := RestorePortableBackup(context.Background(), bytes.NewReader(encrypted.Bytes()), pass, dst)
	if e != nil || rr != r || plan == "" {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(dst, storageMigrationBlock)); e != nil {
		t.Fatal("restore stage was activated")
	}
	if e = ActivateStorageMigration(context.Background(), dst, "sqlite", "", "", plan); e != nil {
		t.Fatal(e)
	}
	store, e := OpenStore(dst)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	token, e := store.Token("fixture-instance")
	if e != nil || token != "synthetic-token-portability" {
		t.Fatal("token not preserved")
	}
	if _, e = os.Stat(filepath.Join(dst, "sessions", "fixture-instance", "auth.db")); e != nil {
		t.Fatal("session file not restored")
	}
	if _, e = VerifyPortableBackupStage(context.Background(), dst); e == nil {
		t.Fatal("activated directory accepted as staging")
	}
}
