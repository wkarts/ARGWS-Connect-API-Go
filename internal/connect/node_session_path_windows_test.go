//go:build windows

package connect

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// All files here are synthetic and disposable. Broaden only the test ACL
// deliberately to prove the real acceptance gate rejects Everyone access.
func allowEveryoneReadFixture(t *testing.T, path string) {
	t.Helper()
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		t.Fatal(e)
	}
	sddl := "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;;FR;;;WD)"
	sd, e := windows.SecurityDescriptorFromString(sddl)
	if e != nil {
		t.Fatal(e)
	}
	dacl, _, e := sd.DACL()
	if e != nil {
		t.Fatal(e)
	}
	if e = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); e != nil {
		t.Fatal(e)
	}
}
func TestNodeSessionWindowsPrivateACL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "session-private")
	if e := CreatePrivateBackupDirectory(dir); e != nil {
		t.Fatal(e)
	}
	if e := checkSessionPath(dir, true); e != nil {
		t.Fatal("private directory rejected", e)
	}
	stage, e := createPrivateNodeSessionStage(dir)
	if e != nil {
		t.Fatal(e)
	}
	if e = checkSessionPath(stage, true); e != nil {
		t.Fatal("private stage rejected", e)
	}
	file := filepath.Join(stage, "fixture.key")
	if e = os.WriteFile(file, []byte("synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = checkSessionPath(file, false); e != nil {
		t.Fatal("private inherited file rejected", e)
	}
	allowEveryoneReadFixture(t, file)
	if e = checkSessionPath(file, false); e == nil || !strings.Contains(e.Error(), "ACL grants another principal") {
		t.Fatal("broad file ACL accepted", e)
	}
	allowEveryoneReadFixture(t, dir)
	if e = checkSessionPath(dir, true); e == nil || !strings.Contains(e.Error(), "ACL grants another principal") {
		t.Fatal("broad directory ACL accepted", e)
	}
}
func TestNodeSessionWindowsSQLiteURI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "session-private")
	if e := CreatePrivateBackupDirectory(dir); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "fixture # metadata.db")
	dsn := sessionSQLite(path, false)
	u, e := url.Parse(dsn)
	if e != nil || u.Host != "" || u.Path != "/"+filepath.ToSlash(path) || !strings.HasPrefix(dsn, "file:///") {
		t.Fatal("Windows local SQLite path was interpreted as an authority")
	}
	db, e := sql.Open("sqlite3", dsn)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("CREATE TABLE marker(value TEXT NOT NULL)"); e != nil {
		db.Close()
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO marker(value) VALUES('synthetic')"); e != nil {
		db.Close()
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	if e = checkSessionPath(path, false); e != nil {
		t.Fatal(e)
	}
	db, e = sql.Open("sqlite3", sessionSQLite(path, true))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var value string
	if e = db.QueryRow("SELECT value FROM marker").Scan(&value); e != nil || value != "synthetic" {
		t.Fatal("wrong SQLite database opened", e)
	}
	if _, e = db.Exec("DELETE FROM marker"); e == nil {
		t.Fatal("read-only URI allowed write")
	}
}
