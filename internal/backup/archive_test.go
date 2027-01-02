package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestEncryptedBackupRoundTripAndTampering(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	pass := []byte("test-only-encryption-passphrase")
	names := []string{"connect.db", "token.key", "storage-migration.pending", "storage-migration.receipt.json", "sessions/test/auth.db", "manager.conf"}
	for _, name := range names {
		p := filepath.Join(root, filepath.FromSlash(name))
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		data := []byte("synthetic-private-data-" + name)
		if name == "connect.db" {
			data = bytes.Repeat(data, 100000)
		}
		if e := os.WriteFile(p, data, 0600); e != nil {
			t.Fatal(e)
		}
	}
	var b bytes.Buffer
	created, e := Create(ctx, &b, root, names, pass, "sqlite", "0.6.22", true)
	if e != nil {
		t.Fatal(e)
	}
	raw := b.Bytes()
	if bytes.Contains(raw, []byte("synthetic-private-data")) {
		t.Fatal("plaintext exposed")
	}
	verified, e := Read(ctx, bytes.NewReader(raw), pass, "")
	if e != nil || verified != created {
		t.Fatalf("verify: %v %+v %+v", e, verified, created)
	}
	dst := t.TempDir()
	restored, e := Read(ctx, bytes.NewReader(raw), pass, dst)
	if e != nil || restored != created {
		t.Fatal(e)
	}
	for _, name := range names {
		want, _ := os.ReadFile(filepath.Join(root, name))
		got, _ := os.ReadFile(filepath.Join(dst, name))
		if !bytes.Equal(want, got) {
			t.Fatalf("restore mismatch %s", name)
		}
	}
	if _, e = Read(ctx, bytes.NewReader(raw), pass, dst); e == nil {
		t.Fatal("nonempty destination accepted")
	}
	for _, bad := range [][]byte{raw[:len(raw)-1], append(bytes.Clone(raw), 0), bytes.Clone(raw)} {
		if len(bad) == len(raw) {
			bad[len(bad)/2] ^= 0x80
		}
		if _, e := Read(ctx, bytes.NewReader(bad), pass, ""); e == nil {
			t.Fatal("damaged backup accepted")
		}
	}
	if _, e := Read(ctx, bytes.NewReader(raw), []byte("wrong-password-indeed"), ""); e == nil {
		t.Fatal("wrong password accepted")
	}
}
func TestRejectAuthenticatedTraversalOrLink(t *testing.T) {
	for _, entry := range []tar.Header{{Name: "../token.key", Mode: 0600, Size: 1, Typeflag: tar.TypeReg}, {Name: "sessions/test/auth.db", Mode: 0600, Typeflag: tar.TypeSymlink, Linkname: "../../outside"}} {
		var b bytes.Buffer
		pass := []byte("fixture-secret-password")
		w, e := newWriter(&b, pass)
		if e != nil {
			t.Fatal(e)
		}
		archive := tar.NewWriter(w)
		if e = archive.WriteHeader(&entry); e != nil {
			t.Fatal(e)
		}
		if entry.Size > 0 {
			_, _ = archive.Write([]byte{1})
		}
		if e = archive.Close(); e != nil {
			t.Fatal(e)
		}
		if e = w.finish(); e != nil {
			t.Fatal(e)
		}
		if _, e = Read(context.Background(), bytes.NewReader(b.Bytes()), pass, t.TempDir()); e == nil {
			t.Fatal("unsafe entry accepted")
		}
	}
}
