//go:build !linux && !windows

package connect

func checkSessionPath(string, bool) error {
	return sessionErr("offline session migration supported only on Linux and Windows")
}
func renameSessionNoReplace(string, string) error {
	return sessionErr("atomic session publication unsupported")
}
