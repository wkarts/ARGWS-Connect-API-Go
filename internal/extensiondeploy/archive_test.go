package extensiondeploy

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Only the public ID key from the existing manifest is used in these
// synthetic fixtures; no extension code, account, tokens or credentials.
const fixturePublicKey = "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAumXXOvzr5M5wDsLC9dvfTDQKxhrpTXlt57blWJmfV1lK9sEpYq9VA1r4foLZuteYLuPSo3VEF8MfEtdB8q9eqRhTeDUcLyAkpFgBd2Kf0f2Wc5U0x+8Z1MRfyJnfW7LqpgZ84C/YBdmHk0Cjr1uTB898Jk3tEccd6YL+oW+/0aiYZHSGZvIdJYfrEs8oiFiusFdCsDFIP2AiysEUGMtyRgOKZHzD7d7+RhopQVTwk/NAq9bxLXga2GeCrBMwLmLiykNNEe2UwT70nGNCUZ00WWjYhl5qGtn9TWvzJKCcDvmazGW1rfiXedoRKvEfOGjFYT+EfPS4xd/Abc0c+ZNjjQIDAQAB"

type fixtureEntry struct {
	name string
	data []byte
	mode os.FileMode
}

func fixtureManifest(t *testing.T, changes map[string]any) []byte {
	t.Helper()
	values := map[string]any{"name": Name, "key": fixturePublicKey, "version": "0.1.7", "manifest_version": 3}
	for k, v := range changes {
		values[k] = v
	}
	b, e := json.Marshal(values)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func fixtureZIP(t *testing.T, entries ...fixtureEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		f, x := w.CreateHeader(h)
		if x != nil {
			t.Fatal(x)
		}
		if _, x = f.Write(e.data); x != nil {
			t.Fatal(x)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestValidateTrustedArchiveIdentity(t *testing.T) {
	manifest := fixtureManifest(t, nil)
	raw := fixtureZIP(t, fixtureEntry{"manifest.json", manifest, 0}, fixtureEntry{"icons/icon.png", []byte("fixture"), 0}, fixtureEntry{"background.js", []byte("// synthetic no behavior"), 0})
	a, e := ValidateArchive(raw)
	if e != nil || a.Version() != "0.1.7" || len(a.SHA256()) != 64 {
		t.Fatalf("valid ZIP: %v", e)
	}
	// Original input changes after validation cannot mutate staged files.
	clear(raw)
	if !bytes.Equal(a.files[0].data, manifest) {
		t.Fatal("archive bytes alias input")
	}
}
func TestRejectUnsafeArchivePaths(t *testing.T) {
	manifest := fixtureManifest(t, nil)
	for _, name := range []string{"../escape.js", "/absolute.js", "C:/escape.js", "folder\\evil.js", "icons/../../bad.js", "evil.js:stream", "CON.txt", "LPT1.js", "con .txt", "dir./a.js", "foo.js ", "x//a.js", "x/./a.js", "Ⴕ.js", "evil.lnk", "evil.exe"} {
		t.Run(name, func(t *testing.T) {
			raw := fixtureZIP(t, fixtureEntry{"manifest.json", manifest, 0}, fixtureEntry{name, []byte("fixture"), 0})
			if _, e := ValidateArchive(raw); e == nil {
				t.Fatal("unsafe name accepted")
			}
		})
	}
	for _, items := range [][]fixtureEntry{
		{{"icons/a.png", []byte("a"), 0}, {"ICONS/b.png", []byte("b"), 0}},
		{{"icons/a.png", []byte("a"), 0}, {"icons/A.png", []byte("b"), 0}},
		{{"manifest.json", manifest, 0}},
		{{"foo.js", []byte("a"), 0}, {"foo.js/x.json", []byte("b"), 0}},
		{{"evil.js", []byte("target"), os.ModeSymlink | 0777}},
	} {
		raw := fixtureZIP(t, append([]fixtureEntry{{"manifest.json", manifest, 0}}, items...)...)
		if _, e := ValidateArchive(raw); e == nil {
			t.Fatal("collision/link accepted")
		}
	}
}
func TestRejectWrongManifestIdentity(t *testing.T) {
	for _, change := range []map[string]any{{"name": "Untrusted"}, {"manifest_version": 2}, {"key": "dGVzdA=="}, {"version": "1.65536"}, {"version": "1.01"}, {"version": "-1"}, {"version": "1.2.3.4.5"}} {
		raw := fixtureZIP(t, fixtureEntry{"manifest.json", fixtureManifest(t, change), 0})
		if _, e := ValidateArchive(raw); e == nil {
			t.Fatal("invalid manifest accepted")
		}
	}
	// Duplicate JSON fields cannot have divergent interpretations in browsers.
	m := strings.TrimSuffix(string(fixtureManifest(t, nil)), "}") + `,"name":"Other"}`
	if _, e := ValidateArchive(fixtureZIP(t, fixtureEntry{"manifest.json", []byte(m), 0})); e == nil {
		t.Fatal("duplicate manifest key accepted")
	}
	if _, e := ValidateArchive(fixtureZIP(t, fixtureEntry{"folder/manifest.json", fixtureManifest(t, nil), 0})); e == nil {
		t.Fatal("ambiguous wrapper directory accepted")
	}
}
func TestRejectZIPBombLimits(t *testing.T) {
	manifest := fixtureManifest(t, nil)
	large := make([]byte, maxFile+1)
	raw := fixtureZIP(t, fixtureEntry{"manifest.json", manifest, 0}, fixtureEntry{"big.js", large, 0})
	if _, e := ValidateArchive(raw); e == nil {
		t.Fatal("oversized expanded entry accepted")
	}
	raw = fixtureZIP(t, fixtureEntry{"manifest.json", manifest, 0}, fixtureEntry{"ratio.js", make([]byte, 2<<20), 0})
	if _, e := ValidateArchive(raw); e == nil {
		t.Fatal("compression bomb accepted")
	}
	if _, e := ValidateArchive(make([]byte, maxZip+1)); e == nil {
		t.Fatal("oversized input accepted")
	}
}
func TestInstallRefusalAndPreservedBackup(t *testing.T) {
	root := t.TempDir()
	build := func(v string, data string) *Archive {
		a, e := ValidateArchive(fixtureZIP(t, fixtureEntry{"manifest.json", fixtureManifest(t, map[string]any{"version": v}), 0}, fixtureEntry{"background.js", []byte(data), 0}))
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	a := build("0.1.7", "first")
	b := build("0.1.8", "second")
	exists, e := Existing(root)
	if e != nil || exists {
		t.Fatal("unexpected target", e)
	}
	dest, e := Destination(root)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Dir(dest)); !os.IsNotExist(e) {
		t.Fatal("preview created folder")
	}
	first, e := Install(a, root, false)
	if e != nil || first.Directory != dest || first.BackupDirectory != "" {
		t.Fatal("install", e)
	}
	exists, e = Existing(root)
	if e != nil || !exists {
		t.Fatal("missing installed dir", e)
	}
	if _, e = Install(b, root, false); e == nil {
		t.Fatal("unapproved replacement")
	}
	old, e := os.ReadFile(filepath.Join(dest, "background.js"))
	if e != nil || string(old) != "first" {
		t.Fatal("old target changed")
	}
	second, e := Install(b, root, true)
	if e != nil || second.BackupDirectory == "" {
		t.Fatal("backup missing", e)
	}
	old, e = os.ReadFile(filepath.Join(second.BackupDirectory, "background.js"))
	if e != nil || string(old) != "first" {
		t.Fatal("old extension lost")
	}
	newData, e := os.ReadFile(filepath.Join(dest, "background.js"))
	if e != nil || string(newData) != "second" {
		t.Fatal("replacement data mismatch")
	}
	entries, e := os.ReadDir(filepath.Dir(dest))
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".findhub-stage-") {
			t.Fatal("abandoned stage")
		}
	}
}
func TestInstallRejectsSymlinkDestination(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	if e := os.Symlink(other, filepath.Join(root, parentName)); e != nil {
		t.Skip("symlink unavailable")
	}
	a, e := ValidateArchive(fixtureZIP(t, fixtureEntry{"manifest.json", fixtureManifest(t, nil), 0}))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Install(a, root, true); e == nil {
		t.Fatal("symlink parent accepted")
	}
	entries, e := os.ReadDir(other)
	if e != nil || len(entries) != 0 {
		t.Fatal("wrote outside target")
	}
}
