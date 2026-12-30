package main

import (
	"connect-api-go/internal/connect"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

// Explicit local operator command. No REST permission, no credentials from
// flags/environment, and never starts the WhatsMeow runtime.
func nodeSessionMigrationCommand(args []string) (bool, error) {
	if len(args) == 0 || args[0] != "--migrate-node-session" {
		return false, nil
	}
	opts := connect.NodeSessionMigrationOptions{DataDir: os.Getenv("DATA_DIR")}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--envelope":
			if opts.EnvelopeFile != "" || i+1 >= len(args) {
				return true, errors.New("specify exactly one protected envelope file")
			}
			i++
			opts.EnvelopeFile = args[i]
		case "--key-file":
			if opts.KeyFile != "" || i+1 >= len(args) {
				return true, errors.New("specify exactly one protected key file")
			}
			i++
			opts.KeyFile = args[i]
		case "--apply":
			if opts.ExpectedPlan != "" || i+1 >= len(args) {
				return true, errors.New("specify one approved plan SHA-256")
			}
			i++
			opts.ExpectedPlan = args[i]
		case "--confirm-source-stopped":
			if opts.ConfirmSourceStopped {
				return true, errors.New("duplicate confirmation")
			}
			opts.ConfirmSourceStopped = true
		default:
			return true, errors.New("supported options: --envelope <file> --key-file <file> [--apply <plan-sha256> --confirm-source-stopped]")
		}
	}
	if !filepath.IsAbs(opts.DataDir) || !filepath.IsAbs(opts.EnvelopeFile) || !filepath.IsAbs(opts.KeyFile) {
		return true, errors.New("absolute DATA_DIR, envelope and key-file required")
	}
	if e := connect.ValidateNodeSessionTargetDirectory(opts.DataDir); e != nil {
		return true, errors.New("existing offline target directory required")
	}
	if (opts.ExpectedPlan != "") != opts.ConfirmSourceStopped {
		return true, errors.New("apply requires source-stopped confirmation")
	}
	// Protect against a running target even during preflight.
	unlock, e := acquireDataDirectory(opts.DataDir)
	if e != nil {
		return true, errors.New("target DATA_DIR is busy or unavailable")
	}
	defer unlock()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	report, e := connect.MigrateNodeSession(ctx, opts)
	if report.PlanSHA256 != "" {
		if x := json.NewEncoder(os.Stdout).Encode(report); x != nil {
			return true, errors.New("migration report output failed")
		}
	}
	return true, e
}
