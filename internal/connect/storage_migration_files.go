package connect

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Only stopped, same-format WhatsMeow SQLite session stores are portable.
// No authentication key decoding, provider conversions, or network activity.
type storageMigrationFile struct {
	name, SHA256 string
	size         int64
}

func storageMigrationFileHash(path string) (string, int64, error) {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() {
		return "", 0, errors.New("storage migration requires ordinary files")
	}
	f, e := os.Open(path)
	if e != nil {
		return "", 0, errors.New("cannot read storage migration file")
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(st, opened) {
		return "", 0, errors.New("storage migration file changed")
	}
	h := sha256.New()
	n, e := io.Copy(h, f)
	if e != nil || n != st.Size() {
		return "", 0, errors.New("cannot hash storage migration file")
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func storageMigrationFiles(dir string) ([]storageMigrationFile, error) {
	root := filepath.Join(dir, "sessions")
	if st, e := os.Lstat(root); os.IsNotExist(e) {
		return nil, nil
	} else if e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("session directory unavailable")
	}
	var out []storageMigrationFile
	e := filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return errors.New("cannot inspect session directory")
		}
		if path == root {
			return nil
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return errors.New("invalid session path")
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("linked session path refused")
		}
		if d.IsDir() {
			if len(parts) != 1 || parts[0] == "" {
				return errors.New("unknown session directory structure")
			}
			return nil
		}
		if len(parts) != 2 {
			return errors.New("unknown session file structure")
		}
		// SHM contains process-local coordination; the copied DB and WAL
		// reconstruct it. Include DB/WAL/journal only; don't copy unknown files.
		if parts[1] == "auth.db-shm" {
			return nil
		}
		switch parts[1] {
		case "auth.db", "auth.db-wal", "auth.db-journal":
		default:
			return errors.New("unknown session file; migration refused")
		}
		h, n, e := storageMigrationFileHash(path)
		if e != nil {
			return e
		}
		out = append(out, storageMigrationFile{name: filepath.ToSlash(filepath.Join("sessions", rel)), SHA256: h, size: n})
		return nil
	})
	if e != nil {
		return nil, e
	}
	// Sidecar files cannot stand alone.
	dbs := map[string]bool{}
	for _, f := range out {
		if filepath.Base(f.name) == "auth.db" {
			dbs[filepath.Dir(f.name)] = true
		}
	}
	for _, f := range out {
		if !dbs[filepath.Dir(f.name)] {
			return nil, errors.New("session sidecar missing its database")
		}
	}
	return out, nil
}

func storageMigrationCopyFiles(src, dst string, list []storageMigrationFile) error {
	for _, entry := range list {
		from, to := filepath.Join(src, filepath.FromSlash(entry.name)), filepath.Join(dst, filepath.FromSlash(entry.name))
		if e := os.MkdirAll(filepath.Dir(to), 0700); e != nil {
			return errors.New("cannot create target session directory")
		}
		source, e := os.Open(from)
		if e != nil {
			return errors.New("cannot reopen source session file")
		}
		target, e := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			source.Close()
			return errors.New("cannot create target session file")
		}
		h := sha256.New()
		n, e := io.Copy(io.MultiWriter(target, h), source)
		closeSource := source.Close()
		if e == nil {
			e = target.Sync()
		}
		closeTarget := target.Close()
		if e != nil || closeSource != nil || closeTarget != nil || n != entry.size || hex.EncodeToString(h.Sum(nil)) != entry.SHA256 {
			return errors.New("session changed or copy not confirmed; target remains blocked")
		}
		got, bytes, e := storageMigrationFileHash(to)
		if e != nil || got != entry.SHA256 || bytes != entry.size {
			return errors.New("copied session verification failed")
		}
	}
	return nil
}
