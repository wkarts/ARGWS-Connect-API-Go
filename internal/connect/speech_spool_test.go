package connect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpeechSpoolRecoveryScope(t *testing.T) {
	data := t.TempDir()
	root, e := openSpeechSpool(data)
	if e != nil {
		t.Fatal(e)
	}
	root.Close()
	path := filepath.Join(data, speechSpoolDirName)
	owned := "connect-pcm-" + strings.Repeat("a", 32) + ".pcm"
	unknown := "operator-note.pcm"
	linked := "connect-pcm-" + strings.Repeat("b", 32) + ".pcm"
	directory := "connect-pcm-" + strings.Repeat("c", 32) + ".pcm"
	for _, n := range []string{owned, unknown} {
		if e = os.WriteFile(filepath.Join(path, n), []byte("synthetic"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	outside := filepath.Join(data, "outside.pcm")
	if e = os.WriteFile(outside, []byte("preserve"), 0600); e != nil {
		t.Fatal(e)
	}
	linkCreated := os.Symlink(outside, filepath.Join(path, linked)) == nil
	if e = os.Mkdir(filepath.Join(path, directory), 0700); e != nil {
		t.Fatal(e)
	}
	if e = cleanSpeechSpool(data); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Lstat(filepath.Join(path, owned)); !os.IsNotExist(e) {
		t.Fatal("owned stale file not recovered")
	}
	for _, n := range []string{unknown, directory} {
		if _, e = os.Lstat(filepath.Join(path, n)); e != nil {
			t.Fatal("unknown entry removed")
		}
	}
	if linkCreated {
		if st, e := os.Lstat(filepath.Join(path, linked)); e != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Fatal("symlink was modified")
		}
	}
	if b, e := os.ReadFile(outside); e != nil || string(b) != "preserve" {
		t.Fatal("outside file altered")
	}
	if files, e := storageMigrationFiles(data); e != nil || len(files) != 0 {
		t.Fatal("spool leaked into portable backup allowlist")
	}
	f, cleanup, e := createSpeechSpoolFile(data)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.Write([]byte("fixture")); e != nil {
		t.Fatal(e)
	}
	cleanup()
	entries, e := os.ReadDir(path)
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range entries {
		if entry.Name() != unknown && entry.Name() != directory && entry.Name() != linked {
			t.Fatal("normal cleanup left new PCM file")
		}
	}
}
func TestSpeechSpoolRejectsLinkedRoot(t *testing.T) {
	data := t.TempDir()
	outside := t.TempDir()
	if e := os.Symlink(outside, filepath.Join(data, speechSpoolDirName)); e != nil {
		t.Skip("symlink unavailable")
	}
	if root, e := openSpeechSpool(data); e == nil {
		root.Close()
		t.Fatal("linked spool root accepted")
	}
	if e := cleanSpeechSpool(data); e == nil {
		t.Fatal("linked root recovery accepted")
	}
}
