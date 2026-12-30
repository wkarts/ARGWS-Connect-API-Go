// Package nodesessionexport embeds a one-time, offline migration utility
// for the operator's existing Node environment, not a Node runtime.
package nodesessionexport

import (
	"archive/zip"
	"bytes"
	"embed"
	"io/fs"
)

//go:embed scripts/connect-export-wa-session.cjs test/connect-export-wa-session.test.cjs docs/offline-node-session-migration.md
var source embed.FS

func Archive() ([]byte, error) {
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	err := fs.WalkDir(source, ".", func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		raw, e := source.ReadFile(path)
		if e != nil {
			return e
		}
		f, e := w.Create(path)
		if e != nil {
			return e
		}
		_, e = f.Write(raw)
		return e
	})
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
