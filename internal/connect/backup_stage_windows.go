//go:build windows

package connect

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Atomic private DACL at directory creation avoids a window where restored
// session files would inherit permissive ACLs from the system temp folder.
func CreatePrivateBackupDirectory(path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sid := user.User.Sid.String()
	sddl := "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + sid + ")"
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.CreateDirectory(p, &sa)
}

func createBackupStage() (string, error) {
	root, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return "", err
	}
	for i := 0; i < 4; i++ {
		var id [16]byte
		if _, err = rand.Read(id[:]); err != nil {
			return "", err
		}
		path := filepath.Join(root, "connect-backup-stage-"+hex.EncodeToString(id[:]))
		if err = CreatePrivateBackupDirectory(path); errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			continue
		} else if err != nil {
			return "", err
		}
		return path, nil
	}
	return "", errors.New("private backup directory unavailable")
}
