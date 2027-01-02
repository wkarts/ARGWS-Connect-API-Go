//go:build linux

package connect

import (
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"syscall"
)

func checkSessionPath(path string, dir bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return sessionErr("unsafe local path")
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
		// The actual file/directory and input's immediate parent must belong to
		// this effective operator and not be accessible to group/other.
		if first || (!dir && cur == filepath.Dir(path)) {
			info, ok := st.Sys().(*syscall.Stat_t)
			if !ok || info.Uid != uint32(os.Geteuid()) || st.Mode().Perm()&0077 != 0 {
				return sessionErr("input or destination permissions are not private")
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
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}
