package connect

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"connect-api-go/internal/backup"
)

// The caller owns the installation exclusively and has stopped every API
// worker and protocol socket. Reuse the existing portable storage migration
// rather than copying a running WAL or inventing a new database format.
func CreatePortableBackup(ctx context.Context, dir string, output io.Writer, passphrase []byte) (backup.Result, error) {
	var zero backup.Result
	if e := refusePostgresSessionPortable(dir); e != nil {
		return zero, e
	}
	source, err := databaseOptionsFromEnvironment()
	if err != nil {
		return zero, err
	}
	stage, err := createBackupStage()
	if err != nil {
		return zero, errors.New("private backup staging unavailable")
	}
	defer os.RemoveAll(stage) // exclusively created transient directory
	opts := StorageMigrationOptions{SourceDir: dir, TargetDir: stage, SourceProvider: source.provider, SourceURI: source.uri, SourceSchema: source.schema, TargetProvider: "sqlite"}
	report, err := MigrateStorage(ctx, opts)
	if err != nil {
		return zero, err
	}
	if len(report.Pending) != 0 {
		return zero, &ResponseError{409, "Concilie trabalhos pendentes ou incertos antes de criar o backup portátil."}
	}
	opts.ExpectedPlan = report.PlanSHA256
	report, err = MigrateStorage(ctx, opts)
	if err != nil {
		return zero, err
	}
	if !report.Applied || !report.ActivationRequired {
		return zero, errors.New("portable backup snapshot not verified")
	}
	// Preserve the local visual opt-in independently from DB data.
	original := filepath.Join(dir, managerMenuFilename)
	if st, e := os.Lstat(original); e == nil {
		if !st.Mode().IsRegular() || st.Size() > 8192 {
			return zero, errors.New("invalid manager.conf in backup source")
		}
		f, e := os.Open(original)
		if e != nil {
			return zero, e
		}
		info, e := f.Stat()
		if e != nil || !os.SameFile(st, info) {
			f.Close()
			return zero, errors.New("manager configuration changed")
		}
		raw, e := io.ReadAll(io.LimitReader(f, 8193))
		f.Close()
		if e != nil || len(raw) > 8192 {
			return zero, errors.New("cannot copy manager configuration")
		}
		if e = createMigrationFile(filepath.Join(stage, managerMenuFilename), raw); e != nil {
			return zero, e
		}
	} else if !os.IsNotExist(e) {
		return zero, e
	}
	names := []string{"connect.db", "token.key", storageMigrationBlock, storageMigrationReceipt}
	for _, name := range []string{"connect.db-wal", "connect.db-journal", managerMenuFilename} {
		if st, e := os.Lstat(filepath.Join(stage, name)); e == nil && st.Mode().IsRegular() {
			names = append(names, name)
		} else if e != nil && !os.IsNotExist(e) {
			return zero, e
		}
	}
	files, err := storageMigrationFiles(stage)
	if err != nil {
		return zero, err
	}
	for _, f := range files {
		names = append(names, f.name)
	}
	return backup.Create(ctx, output, stage, names, passphrase, source.provider, Version, report.Rows["media_objects"] > 0 || strings.EqualFold(os.Getenv("S3_ENABLED"), "true"))
}

// Verify a staged restore's logical DB and native session hashes against the
// pre-existing migration receipt without unblocking startup. Activation
// remains a separate offline command after source decommission.
func VerifyPortableBackupStage(ctx context.Context, dir string) (string, error) {
	p, err := os.ReadFile(filepath.Join(dir, storageMigrationBlock))
	if err != nil {
		return "", errors.New("restore activation blocker missing")
	}
	plan := strings.TrimSpace(string(p))
	if err = verifyStorageMigration(ctx, dir, "sqlite", "", "", plan); err != nil {
		return "", err
	}
	return plan, nil
}

func RestorePortableBackup(ctx context.Context, src io.Reader, passphrase []byte, dir string) (backup.Result, string, error) {
	if e := refusePostgresSessionPortable(dir); e != nil {
		return backup.Result{}, "", e
	}
	report, err := backup.Read(ctx, src, passphrase, dir)
	if err != nil {
		return backup.Result{}, "", err
	}
	plan, err := VerifyPortableBackupStage(ctx, dir)
	if err != nil {
		return backup.Result{}, "", err
	}
	return report, plan, nil
}
