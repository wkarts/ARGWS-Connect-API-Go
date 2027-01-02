//go:build windows

package main

import (
	"bytes"
	"golang.org/x/sys/windows"
	"path/filepath"
	"testing"
)

func TestWindowsExclusiveDataDirectory(t *testing.T) {
	dir := t.TempDir()
	release, err := acquireDataDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if other, e := acquireDataDirectory(dir); e == nil {
		other()
		t.Fatal("second process lock permitted")
	}
	// Lock remains usable by a separate independent installation.
	other, e := acquireDataDirectory(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	other()
}
func TestWindowsDPAPIRoundTrip(t *testing.T) {
	data := []byte("synthetic-secret-for-fixture")
	cipher, err := dpapi(data, true)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(cipher, data) {
		t.Fatal("secret present in ciphertext")
	}
	dec, err := dpapi(cipher, false)
	if err != nil || !bytes.Equal(dec, data) {
		t.Fatal("DPAPI round trip failed")
	}
	cipher[len(cipher)-1] ^= 0xff
	if _, err = dpapi(cipher, false); err == nil {
		t.Fatal("altered ciphertext accepted")
	}
}

func TestWindowsPrivateServiceDirectory(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("administrator required")
	}
	dir := filepath.Join(t.TempDir(), "private")
	if err := protectedConfigDirectory(dir); err != nil {
		t.Fatal(err)
	}
	if !privateServiceDirectory(dir) {
		t.Fatal("created directory lacks exact private ownership and ACL")
	}
	if err := protectedConfigDirectory(dir); err != nil {
		t.Fatal(err)
	}
}
