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

// Explicit operator-only command, never a REST endpoint or a service startup.
func nodeMigrationCommand(args []string) (bool, error) {
	if len(args) == 0 || args[0] != "--migrate-node" {
		return false, nil
	}
	opts := connect.NodeMigrationOptions{SourceURI: os.Getenv("CONNECT_MIGRATION_SOURCE_URI"), SourceSchema: os.Getenv("CONNECT_MIGRATION_SOURCE_SCHEMA"), DataDir: os.Getenv("DATA_DIR")}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--apply":
			if opts.ExpectedPlan != "" || i+1 >= len(args) || args[i+1] == "" {
				return true, errors.New("specify exactly one dry-run plan SHA-256 after --apply")
			}
			i++
			opts.ExpectedPlan = args[i]
		case "--allow-partial":
			if opts.AllowPartial {
				return true, errors.New("duplicate --allow-partial")
			}
			opts.AllowPartial = true
		default:
			return true, errors.New("supported migration options: --apply <plan-sha256> and --allow-partial")
		}
	}
	if opts.ExpectedPlan == "" && opts.AllowPartial {
		return true, errors.New("--allow-partial requires --apply")
	}
	if opts.ExpectedPlan != "" {
		if b, e := hex.DecodeString(opts.ExpectedPlan); e != nil || len(b) != 32 {
			return true, errors.New("invalid dry-run plan SHA-256")
		}
		if !filepath.IsAbs(opts.DataDir) {
			return true, errors.New("migration requires an explicit absolute target DATA_DIR")
		}
		release, e := acquireDataDirectory(opts.DataDir)
		if e != nil {
			return true, e
		}
		defer release()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	report, e := connect.MigrateNode(ctx, opts)
	// Counts only, never source connection URI, credential, webhook or message.
	if report.PlanSHA256 != "" {
		if enc := json.NewEncoder(os.Stdout).Encode(report); enc != nil {
			return true, enc
		}
	}
	return true, e
}
