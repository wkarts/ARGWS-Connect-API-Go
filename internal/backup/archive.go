// Package backup defines a streaming, authenticated, locally generated
// Connect API Go portable backup. It contains private application state;
// callers must acquire exclusive storage ownership before creating it.
package backup

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/scrypt"
)

const Magic = "CONNECT-GO-BACKUP-1\n"
const chunkSize = 1 << 20
const maxArchive = 1 << 40 // 1 TiB, streaming; protects counters and exhaustion.
const maxFiles = 100000
const maxManifest = 32 << 20
const manifestName = "manifest.json"

var sessionID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type Manifest struct {
	Format         string `json:"format"`
	CreatedAt      string `json:"createdAt"`
	SourceProvider string `json:"sourceProvider"`
	Version        string `json:"version"`
	ExternalMedia  bool   `json:"externalMediaRequiresSeparateBackup"`
	Files          []File `json:"files"`
}
type Result struct {
	Format         string `json:"format"`
	CreatedAt      string `json:"createdAt"`
	SourceProvider string `json:"sourceProvider"`
	Version        string `json:"version"`
	ExternalMedia  bool   `json:"externalMediaRequiresSeparateBackup"`
	Files          int    `json:"files"`
	Bytes          int64  `json:"bytes"`
}

func validName(name string) bool {
	switch name {
	case "connect.db", "connect.db-wal", "connect.db-journal", "token.key", "manager.conf", "storage-migration.pending", "storage-migration.receipt.json":
		return true
	}
	parts := strings.Split(name, "/")
	return len(parts) == 3 && parts[0] == "sessions" && sessionID.MatchString(parts[1]) && (parts[2] == "auth.db" || parts[2] == "auth.db-wal" || parts[2] == "auth.db-journal")
}
func key(pass []byte, salt []byte) (cipher.AEAD, error) {
	if len(pass) < 16 || len(pass) > 1024 {
		return nil, errors.New("backup passphrase must contain 16-1024 bytes")
	}
	k, e := scrypt.Key(pass, salt, 1<<15, 8, 1, 32)
	if e != nil {
		return nil, e
	}
	defer clear(k)
	b, e := aes.NewCipher(k)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(b)
}

type cryptWriter struct {
	dst    io.Writer
	aead   cipher.AEAD
	header []byte
	buf    []byte
	seq    uint64
	total  int64
}

func newWriter(dst io.Writer, pass []byte) (*cryptWriter, error) {
	h := make([]byte, len(Magic)+20)
	copy(h, Magic)
	if _, e := rand.Read(h[len(Magic):]); e != nil {
		return nil, e
	}
	a, e := key(pass, h[len(Magic):len(Magic)+16])
	if e != nil {
		return nil, e
	}
	if e = writeAll(dst, h); e != nil {
		return nil, e
	}
	return &cryptWriter{dst: dst, aead: a, header: h, buf: make([]byte, 0, chunkSize)}, nil
}
func writeAll(w io.Writer, p []byte) error {
	n, e := w.Write(p)
	if e == nil && n != len(p) {
		return io.ErrShortWrite
	}
	return e
}
func metadata(h []byte, seq uint64, length uint32) (nonce []byte, aad []byte) {
	nonce = make([]byte, 12)
	copy(nonce, h[len(Magic)+16:])
	binary.BigEndian.PutUint64(nonce[4:], seq)
	aad = make([]byte, len(h)+12)
	copy(aad, h)
	binary.BigEndian.PutUint64(aad[len(h):], seq)
	binary.BigEndian.PutUint32(aad[len(h)+8:], length)
	return
}
func (w *cryptWriter) flush() error {
	n := uint32(len(w.buf))
	if w.total+int64(n) > maxArchive {
		return errors.New("backup size exceeds format limit")
	}
	nonce, aad := metadata(w.header, w.seq, n)
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], n)
	ciphertext := w.aead.Seal(nil, nonce, w.buf, aad)
	if e := writeAll(w.dst, size[:]); e != nil {
		return e
	}
	if e := writeAll(w.dst, ciphertext); e != nil {
		return e
	}
	w.seq++
	w.total += int64(n)
	clear(w.buf)
	w.buf = w.buf[:0]
	return nil
}
func (w *cryptWriter) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		n := min(len(p), chunkSize-len(w.buf))
		w.buf = append(w.buf, p[:n]...)
		written += n
		p = p[n:]
		if len(w.buf) == chunkSize {
			if e := w.flush(); e != nil {
				return written, e
			}
		}
	}
	return written, nil
}
func (w *cryptWriter) finish() error {
	if len(w.buf) > 0 {
		if e := w.flush(); e != nil {
			return e
		}
	}
	return w.flush()
}

type cryptReader struct {
	src         *bufio.Reader
	aead        cipher.AEAD
	header, buf []byte
	seq         uint64
	total       int64
	final       bool
}

func newReader(src io.Reader, pass []byte) (*cryptReader, error) {
	r := bufio.NewReader(src)
	h := make([]byte, len(Magic)+20)
	if _, e := io.ReadFull(r, h); e != nil || !bytes.Equal(h[:len(Magic)], []byte(Magic)) {
		return nil, errors.New("unknown backup format")
	}
	a, e := key(pass, h[len(Magic):len(Magic)+16])
	if e != nil {
		return nil, e
	}
	return &cryptReader{src: r, aead: a, header: h}, nil
}
func (r *cryptReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(r.buf) == 0 {
		if r.final {
			return 0, io.EOF
		}
		var size [4]byte
		if _, e := io.ReadFull(r.src, size[:]); e != nil {
			return 0, errors.New("backup truncated")
		}
		n := binary.BigEndian.Uint32(size[:])
		if n > chunkSize || r.total+int64(n) > maxArchive {
			return 0, errors.New("invalid encrypted backup chunk")
		}
		c := make([]byte, int(n)+r.aead.Overhead())
		if _, e := io.ReadFull(r.src, c); e != nil {
			return 0, errors.New("backup truncated")
		}
		nonce, aad := metadata(r.header, r.seq, n)
		plain, e := r.aead.Open(nil, nonce, c, aad)
		clear(c)
		if e != nil {
			return 0, errors.New("backup authentication failed")
		}
		r.seq++
		r.total += int64(n)
		r.buf = plain
		if n == 0 {
			r.final = true
			if _, e = r.src.ReadByte(); e != io.EOF {
				return 0, errors.New("trailing bytes after backup")
			}
			return 0, io.EOF
		}
	}
	n := copy(p, r.buf)
	clear(r.buf[:n])
	r.buf = r.buf[n:]
	return n, nil
}

type ctxReader struct {
	context.Context
	io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if e := r.Context.Err(); e != nil {
		return 0, e
	}
	return r.Reader.Read(p)
}

// Create accepts explicit allowlisted paths from a stopped, prepared copy.
// Files cannot be links. The encrypted tar ends with an authenticated manifest.
func Create(ctx context.Context, dst io.Writer, root string, names []string, pass []byte, provider, version string, external bool) (Result, error) {
	var result Result
	if len(names) == 0 || len(names) > maxFiles {
		return result, errors.New("invalid backup file count")
	}
	w, e := newWriter(dst, pass)
	if e != nil {
		return result, e
	}
	defer clear(w.buf)
	t := tar.NewWriter(w)
	m := Manifest{Format: "connect-go-backup/v1", CreatedAt: time.Now().UTC().Format(time.RFC3339), SourceProvider: provider, Version: version, ExternalMedia: external}
	seen := map[string]bool{}
	for _, name := range names {
		if !validName(name) || seen[name] {
			return result, errors.New("invalid backup entry")
		}
		seen[name] = true
		path := filepath.Join(root, filepath.FromSlash(name))
		st, e := os.Lstat(path)
		if e != nil || !st.Mode().IsRegular() {
			return result, errors.New("backup source unavailable")
		}
		f, e := os.Open(path)
		if e != nil {
			return result, errors.New("backup source unavailable")
		}
		fs, e := f.Stat()
		if e != nil || !os.SameFile(st, fs) || !fs.Mode().IsRegular() {
			f.Close()
			return result, errors.New("backup source changed")
		}
		if e = t.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: st.Size(), Typeflag: tar.TypeReg}); e != nil {
			f.Close()
			return result, e
		}
		h := sha256.New()
		n, e := io.Copy(io.MultiWriter(t, h), ctxReader{ctx, f})
		end, statErr := f.Stat()
		closeErr := f.Close()
		if e != nil || statErr != nil || closeErr != nil || n != st.Size() || end.Size() != n || end.ModTime() != st.ModTime() {
			return result, errors.New("backup source changed or read failed")
		}
		m.Files = append(m.Files, File{Name: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))})
	}
	for _, required := range []string{"connect.db", "token.key", "storage-migration.pending", "storage-migration.receipt.json"} {
		if !seen[required] {
			return result, errors.New("backup missing required storage entry")
		}
	}
	raw, e := json.Marshal(m)
	if e != nil || len(raw) > maxManifest {
		return result, errors.New("backup manifest too large")
	}
	if e = t.WriteHeader(&tar.Header{Name: manifestName, Mode: 0600, Size: int64(len(raw)), Typeflag: tar.TypeReg}); e != nil {
		return result, e
	}
	if e = writeAll(t, raw); e != nil {
		return result, e
	}
	if e = t.Close(); e != nil {
		return result, e
	}
	if e = w.finish(); e != nil {
		return result, e
	}
	return summarize(m), nil
}
func summarize(m Manifest) Result {
	r := Result{Format: m.Format, CreatedAt: m.CreatedAt, SourceProvider: m.SourceProvider, Version: m.Version, ExternalMedia: m.ExternalMedia, Files: len(m.Files)}
	for _, f := range m.Files {
		r.Bytes += f.Size
	}
	return r
}

// Read verifies without writing if target is empty. When restoring, target
// must be a newly-created private empty directory; caller owns cleanup on any
// error. The activation blocker is always retained. No live data is modified.
func Read(ctx context.Context, src io.Reader, pass []byte, target string) (Result, error) {
	var result Result
	if target != "" {
		st, e := os.Lstat(target)
		if e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return result, errors.New("restore target must be an empty directory")
		}
		ent, e := os.ReadDir(target)
		if e != nil || len(ent) != 0 {
			return result, errors.New("restore target must be empty")
		}
	}
	r, e := newReader(src, pass)
	if e != nil {
		return result, e
	}
	t := tar.NewReader(ctxReader{ctx, r})
	seen := map[string]bool{}
	var files []File
	var m Manifest
	gotManifest := false
	for {
		h, e := t.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return result, e
		}
		if gotManifest || h.Typeflag != tar.TypeReg || h.Size < 0 || h.Size > maxArchive || seen[h.Name] {
			return result, errors.New("invalid backup archive entry")
		}
		seen[h.Name] = true
		if h.Name == manifestName {
			if h.Size > maxManifest {
				return result, errors.New("backup manifest too large")
			}
			raw, e := io.ReadAll(t)
			if e != nil {
				return result, e
			}
			d := json.NewDecoder(bytes.NewReader(raw))
			d.DisallowUnknownFields()
			if e = d.Decode(&m); e != nil || d.Decode(new(any)) != io.EOF {
				return result, errors.New("invalid backup manifest")
			}
			gotManifest = true
			continue
		}
		if len(files) >= maxFiles || !validName(h.Name) {
			return result, errors.New("invalid backup archive path")
		}
		sum := sha256.New()
		var out io.Writer = sum
		var f *os.File
		if target != "" {
			path := filepath.Join(target, filepath.FromSlash(h.Name))
			if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
				return result, e
			}
			f, e = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return result, e
			}
			out = io.MultiWriter(sum, f)
		}
		n, e := io.Copy(out, t)
		if f != nil {
			if e == nil {
				e = f.Sync()
			}
			x := f.Close()
			if e == nil {
				e = x
			}
		}
		if e != nil || n != h.Size {
			return result, errors.New("backup entry truncated or unwritable")
		}
		files = append(files, File{Name: h.Name, Size: n, SHA256: hex.EncodeToString(sum.Sum(nil))})
	}
	// Tar's end marker alone is not authentication of the final encrypted
	// chunk. Consume/check final tag, and reject hidden trailing plaintext.
	if n, e := io.Copy(io.Discard, r); e != nil || n != 0 || !r.final {
		return result, errors.New("backup final authentication missing")
	}
	if !gotManifest || m.Format != "connect-go-backup/v1" || len(m.Files) != len(files) {
		return result, errors.New("backup manifest missing or incomplete")
	}
	if _, e = time.Parse(time.RFC3339, m.CreatedAt); e != nil || m.Version == "" || (m.SourceProvider != "sqlite" && m.SourceProvider != "postgresql" && m.SourceProvider != "mysql") {
		return result, errors.New("backup manifest metadata invalid")
	}
	for i, f := range files {
		if m.Files[i] != f {
			return result, fmt.Errorf("backup manifest entry %d differs", i)
		}
	}
	for _, required := range []string{"connect.db", "token.key", "storage-migration.pending", "storage-migration.receipt.json"} {
		if !seen[required] {
			return result, errors.New("backup missing required storage entry")
		}
	}
	return summarize(m), nil
}
