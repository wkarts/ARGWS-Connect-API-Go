package main

import (
	"connect-api-go/internal/connect"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStorageMigrationCommandAcquiresLocksAndRequiresActivation(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	store, e := connect.OpenStore(src)
	if e != nil {
		t.Fatal(e)
	}
	store.Close()
	t.Setenv("CONNECT_STORAGE_SOURCE_DIR", src)
	t.Setenv("DATA_DIR", dst)
	t.Setenv("CONNECT_STORAGE_SOURCE_PROVIDER", "sqlite")
	t.Setenv("CONNECT_STORAGE_SOURCE_URI", "")
	t.Setenv("CONNECT_STORAGE_SOURCE_SCHEMA", "")
	t.Setenv("DATABASE_PROVIDER", "sqlite")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	t.Setenv("DATABASE_SCHEMA", "")
	unlock, e := acquireDataDirectory(src)
	if e != nil {
		t.Fatal(e)
	}
	if handled, e := storageMigrationCommand([]string{"--migrate-storage"}); !handled || e == nil {
		unlock()
		t.Fatal("active source lock not enforced")
	}
	unlock()
	plan, e := connect.MigrateStorage(context.Background(), connect.StorageMigrationOptions{SourceDir: src, TargetDir: dst, SourceProvider: "sqlite", TargetProvider: "sqlite"})
	if e != nil {
		t.Fatal(e)
	}
	unlock, e = acquireDataDirectory(dst)
	if e != nil {
		t.Fatal(e)
	}
	if handled, e := storageMigrationCommand([]string{"--migrate-storage", "--apply", plan.PlanSHA256}); !handled || e == nil {
		unlock()
		t.Fatal("active target lock not enforced")
	}
	unlock()
	if handled, e := storageMigrationCommand([]string{"--migrate-storage", "--apply", plan.PlanSHA256}); !handled || e != nil {
		t.Fatal("apply command", e)
	}
	if _, e = os.Stat(filepath.Join(dst, "storage-migration.pending")); e != nil {
		t.Fatal("activation marker missing")
	}
	if handled, e := storageMigrationCommand([]string{"--activate-storage", plan.PlanSHA256}); !handled || e != nil {
		t.Fatal("activate command", e)
	}
	if _, e = os.Stat(filepath.Join(dst, "storage-migration.pending")); !os.IsNotExist(e) {
		t.Fatal("activation marker remains")
	}
}
