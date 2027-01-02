//go:build windows

package connect

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"unsafe"
)

func privateSessionACL(path string) error {
	sd, e := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		return sessionErr("private Windows ACL unavailable")
	}
	who, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return sessionErr("Windows owner unavailable")
	}
	trusted := func(sid *windows.SID) bool {
		return sid != nil && (sid.Equals(who.User.Sid) || sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid))
	}
	owner, _, e := sd.Owner()
	if e != nil || !trusted(owner) {
		return sessionErr("Windows owner not trusted")
	}
	acl, _, e := sd.DACL()
	if e != nil || acl == nil || acl.AceCount > 256 {
		return sessionErr("private Windows DACL required")
	}
	for i := uint16(0); i < acl.AceCount; i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if e = windows.GetAce(acl, uint32(i), &ace); e != nil || ace == nil {
			return sessionErr("invalid Windows ACL")
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceSize < 16 {
			return sessionErr("unsupported Windows ACL")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !trusted(sid) {
			return sessionErr("Windows ACL grants another principal")
		}
	}
	return nil
}
func checkSessionPath(path string, dir bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return sessionErr("unsafe local path")
	}
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' {
		return sessionErr("network/device path refused")
	}
	drive, e := windows.UTF16PtrFromString(volume + "\\")
	if e != nil || windows.GetDriveType(drive) != windows.DRIVE_FIXED {
		return sessionErr("fixed local drive required")
	}
	cur := path
	first := true
	for {
		st, e := os.Lstat(cur)
		if e != nil || st.Mode()&os.ModeSymlink != 0 {
			return sessionErr("linked or unavailable path")
		}
		if (!first || dir) && !st.IsDir() || first && !dir && !st.Mode().IsRegular() {
			return sessionErr("unsafe local path type")
		}
		p, e := windows.UTF16PtrFromString(cur)
		if e != nil {
			return sessionErr("path invalid")
		}
		attr, e := windows.GetFileAttributes(p)
		if e != nil || attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return sessionErr("Windows reparse point refused")
		}
		if first || (!dir && cur == filepath.Dir(path)) {
			if e = privateSessionACL(cur); e != nil {
				return e
			}
		}
		next := filepath.Dir(cur)
		if next == cur {
			return nil
		}
		first = false
		cur = next
	}
}
func renameSessionNoReplace(from, to string) error {
	a, e := windows.UTF16PtrFromString(from)
	if e != nil {
		return e
	}
	b, e := windows.UTF16PtrFromString(to)
	if e != nil {
		return e
	}
	return windows.MoveFileEx(a, b, 0)
}
