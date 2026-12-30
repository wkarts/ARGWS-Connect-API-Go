package connect

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestFindHubDeployerDownloadIntegrityAndAdmin(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	dir := t.TempDir()
	t.Setenv("MANAGER_DIR", dir)
	route := "/manager-api/v1/findhub/deployer"
	want(t, s, "GET", route, adminKey, "", 404)
	want(t, s, "GET", route, "one-token", "", 403)
	d := filepath.Join(dir, "downloads")
	if e := os.Mkdir(d, 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(d, findHubDeployerFilename)
	data := []byte("MZsynthetic installer fixture, not executable")
	if e := os.WriteFile(file, data, 0600); e != nil {
		t.Fatal(e)
	}
	want(t, s, "GET", route, adminKey, "", 503)
	sum := sha256.Sum256(data)
	if e := os.WriteFile(file+".sha256", []byte(fmt.Sprintf("%x  %s\n", sum, findHubDeployerFilename)), 0600); e != nil {
		t.Fatal(e)
	}
	b := want(t, s, "GET", route, adminKey, "", 200)
	if !bytes.Equal(b, data) {
		t.Fatal("installer bytes differ")
	}
	// Windows MSYS2 sha256sum uses the binary mode marker.
	if e := os.WriteFile(file+".sha256", []byte(fmt.Sprintf("%x *%s\r\n", sum, findHubDeployerFilename)), 0600); e != nil {
		t.Fatal(e)
	}
	if b := want(t, s, "GET", route, adminKey, "", 200); !bytes.Equal(b, data) {
		t.Fatal("binary checksum rejected")
	}
	if e := os.WriteFile(file+".sha256", []byte(fmt.Sprintf("%x *other.exe\n", sum)), 0600); e != nil {
		t.Fatal(e)
	}
	want(t, s, "GET", route, adminKey, "", 503)
	if e := os.WriteFile(file+".sha256", []byte(fmt.Sprintf("%x *%s\n", sum, findHubDeployerFilename)), 0600); e != nil {
		t.Fatal(e)
	}
	want(t, s, "GET", "/manager/downloads/"+findHubDeployerFilename, adminKey, "", 404)
	if e := os.WriteFile(file, []byte("MZcorrupted"), 0600); e != nil {
		t.Fatal(e)
	}
	want(t, s, "GET", route, adminKey, "", 503)
}
