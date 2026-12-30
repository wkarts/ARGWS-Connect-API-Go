package connect

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"testing"
)

func TestNodeSessionExporterDownload(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "fixture", "fixture-token")
	route := "/manager-api/v1/migration/node-exporter"
	want(t, s, "GET", route, "fixture-token", "", 403)
	r := httptest.NewRequest("GET", route, nil)
	r.Header.Set("apikey", adminKey)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	raw := w.Body.Bytes()
	sum := sha256.Sum256(raw)
	if w.Code != 200 || w.Header().Get("X-Content-SHA256") != hex.EncodeToString(sum[:]) {
		t.Fatal(w.Code)
	}
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil || len(z.File) != 3 {
		t.Fatal(e)
	}
	for _, f := range z.File {
		if f.Name != "docs/offline-node-session-migration.md" && f.Name != "scripts/connect-export-wa-session.cjs" && f.Name != "test/connect-export-wa-session.test.cjs" {
			t.Fatalf("unexpected export archive path %s", f.Name)
		}
	}
}
