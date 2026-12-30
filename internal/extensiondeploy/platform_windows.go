//go:build windows

package extensiondeploy

import (
	"errors"
	"golang.org/x/sys/windows"
	"path/filepath"
)

func checkLocalVolume(p string) error {
	volume := filepath.VolumeName(p)
	if len(volume) != 2 || volume[1] != ':' {
		return errors.New("caminhos de rede/dispositivo não permitidos")
	}
	root, e := windows.UTF16PtrFromString(volume + "\\")
	if e != nil {
		return e
	}
	switch windows.GetDriveType(root) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE:
		return nil
	default:
		return errors.New("unidade local indisponível ou não permitida")
	}
}
func checkNoReparse(p string) error {
	ptr, e := windows.UTF16PtrFromString(p)
	if e != nil {
		return e
	}
	attrs, e := windows.GetFileAttributes(ptr)
	if e != nil {
		return e
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("reparse point não permitido")
	}
	return nil
}
