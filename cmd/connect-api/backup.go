package main

import (
	"connect-api-go/internal/backup"
	"connect-api-go/internal/connect"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

func backupCommand(args []string) (bool, error) {
	if len(args) == 0 || (args[0] != "--backup-create" && args[0] != "--backup-verify" && args[0] != "--backup-restore") {
		return false, nil
	}
	if len(args) < 2 || !filepath.IsAbs(args[1]) {
		return true, errors.New("backup command requires an absolute archive path")
	}
	pass, err := io.ReadAll(io.LimitReader(os.Stdin, 1026))
	if err != nil {
		return true, errors.New("cannot read backup passphrase")
	}
	defer clear(pass)
	// A single terminal line or protected input stream, never argv/env/logs.
	if len(pass) > 0 && pass[len(pass)-1] == '\n' {
		pass = pass[:len(pass)-1]
		if len(pass) > 0 && pass[len(pass)-1] == '\r' {
			pass = pass[:len(pass)-1]
		}
	}
	if len(pass) < 16 || len(pass) > 1024 {
		return true, errors.New("backup passphrase must contain 16-1024 bytes")
	}
	ctx := context.Background()
	var result backup.Result
	plan := ""
	switch args[0] {
	case "--backup-create":
		if len(args) != 2 || !filepath.IsAbs(os.Getenv("DATA_DIR")) {
			return true, errors.New("backup create requires explicit absolute DATA_DIR and archive path")
		}
		dir, err := filepath.EvalSymlinks(os.Getenv("DATA_DIR"))
		if err != nil {
			return true, errors.New("source data directory unavailable")
		}
		unlock, err := acquireDataDirectory(dir)
		if err != nil {
			return true, err
		}
		defer unlock()
		f, err := os.OpenFile(args[1], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return true, errors.New("cannot create backup archive; existing files are never replaced")
		}
		result, err = connect.CreatePortableBackup(ctx, dir, f, pass)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(args[1])
			return true, err
		}
	case "--backup-verify", "--backup-restore":
		if (args[0] == "--backup-verify" && len(args) != 2) || (args[0] == "--backup-restore" && (len(args) != 3 || !filepath.IsAbs(args[2]))) {
			return true, errors.New("restore requires an absolute NEW empty target directory")
		}
		f, err := os.Open(args[1])
		if err != nil {
			return true, errors.New("archive unavailable")
		}
		defer f.Close()
		if args[0] == "--backup-verify" {
			result, err = backup.Read(ctx, f, pass, "")
		} else {
			if err = connect.CreatePrivateBackupDirectory(args[2]); err != nil {
				return true, errors.New("restore destination must not exist")
			}
			ok := false
			defer func() {
				if !ok {
					_ = os.RemoveAll(args[2])
				}
			}()
			result, plan, err = connect.RestorePortableBackup(ctx, f, pass, args[2])
			if err == nil {
				ok = true
			}
		}
		if err != nil {
			return true, err
		}
	}
	return true, json.NewEncoder(os.Stdout).Encode(struct {
		backup.Result
		ActivationPlan string `json:"activationPlan,omitempty"`
	}{result, plan})
}
