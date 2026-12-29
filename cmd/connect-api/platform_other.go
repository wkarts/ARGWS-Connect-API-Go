//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func platformCommand(args []string) (bool, error) {
	if len(args) > 0 && (args[0] == "--service" || args[0] == "--configure-service") {
		return true, errors.New("Windows service commands are available only on Windows")
	}
	return false, nil
}

// Same DATA_DIR ownership invariant as the Windows file share lock. Keep
// the open descriptor until all stores/engines have closed. The file is not
// deleted on exit, avoiding an inode-replacement race between processes.
func acquireDataDirectory(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	fd, err := unix.Open(filepath.Join(dir, ".server.lock"), unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, errors.New("data directory lock unavailable")
	}
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		unix.Close(fd)
		return nil, errors.New("invalid data directory lock")
	}
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		return nil, errors.New("data directory is already owned by another process")
	}
	return func() { _ = unix.Flock(fd, unix.LOCK_UN); _ = unix.Close(fd) }, nil
}
