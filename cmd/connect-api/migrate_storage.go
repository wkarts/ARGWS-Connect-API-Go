package main

import (
	"connect-api-go/internal/connect"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

func storageMigrationCommand(args []string) (bool, error) {
	if len(args) == 0 || (args[0] != "--migrate-storage" && args[0] != "--activate-storage") {
		return false, nil
	}
	o := connect.StorageMigrationOptions{
		SourceDir: os.Getenv("CONNECT_STORAGE_SOURCE_DIR"), TargetDir: os.Getenv("DATA_DIR"),
		SourceProvider: os.Getenv("CONNECT_STORAGE_SOURCE_PROVIDER"), SourceURI: os.Getenv("CONNECT_STORAGE_SOURCE_URI"), SourceSchema: os.Getenv("CONNECT_STORAGE_SOURCE_SCHEMA"),
		TargetProvider: os.Getenv("DATABASE_PROVIDER"), TargetURI: os.Getenv("DATABASE_CONNECTION_URI"), TargetSchema: os.Getenv("DATABASE_SCHEMA"),
	}
	validPlan := func(p string) bool { b, e := hex.DecodeString(p); return e == nil && len(b) == 32 }
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if args[0] == "--activate-storage" {
		if len(args) != 2 || !validPlan(args[1]) || !filepath.IsAbs(o.TargetDir) {
			return true, errors.New("--activate-storage requires a plan SHA-256 and absolute DATA_DIR")
		}
		dir, e := filepath.EvalSymlinks(o.TargetDir)
		if e != nil {
			return true, errors.New("target directory unavailable")
		}
		unlock, e := acquireDataDirectory(dir)
		if e != nil {
			return true, e
		}
		defer unlock()
		return true, connect.ActivateStorageMigration(ctx, dir, o.TargetProvider, o.TargetURI, o.TargetSchema, args[1])
	}
	if len(args) > 1 {
		if len(args) != 3 || args[1] != "--apply" || !validPlan(args[2]) {
			return true, errors.New("supported option: --apply <plan-sha256>")
		}
		o.ExpectedPlan = args[2]
	}
	src, dst, e := connect.StorageMigrationPaths(o.SourceDir, o.TargetDir)
	if e != nil {
		return true, e
	}
	o.SourceDir, o.TargetDir = src, dst
	unlockSource, e := acquireDataDirectory(src)
	if e != nil {
		return true, e
	}
	defer unlockSource()
	if o.ExpectedPlan != "" {
		unlockTarget, e := acquireDataDirectory(dst)
		if e != nil {
			return true, e
		}
		defer unlockTarget()
	}
	report, e := connect.MigrateStorage(ctx, o)
	if report.PlanSHA256 != "" {
		if x := json.NewEncoder(os.Stdout).Encode(report); x != nil {
			return true, x
		}
	}
	return true, e
}
