//go:build !windows

package connect

import "os"

func createBackupStage() (string, error) { return os.MkdirTemp("", "connect-backup-stage-") }

func CreatePrivateBackupDirectory(path string) error { return os.Mkdir(path, 0700) }
