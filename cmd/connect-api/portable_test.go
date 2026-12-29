package main

import (
	"path/filepath"
	"testing"
)

func TestPortableDefaults(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "ConnectApiGo.exe")
	lookup := func(key string) (string, bool) {
		if key == "MANAGER_DIR" {
			return "custom-manager", true
		}
		return "", false
	}
	d := portableDefaults("windows", exe, lookup)
	if len(d) != 3 || d["DATA_DIR"] != filepath.Join(root, "data") || d["FFMPEG_PATH"] != filepath.Join(root, "bin", "ffmpeg.exe") || d["LISTEN_ADDR"] != "127.0.0.1:8080" {
		t.Fatalf("unexpected defaults: %#v", d)
	}
	if len(portableDefaults("linux", exe, lookup)) != 0 {
		t.Fatal("Linux container defaults changed")
	}
}
