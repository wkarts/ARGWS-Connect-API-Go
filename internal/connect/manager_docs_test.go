package connect

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNativeDocumentationEmbedded(t *testing.T) {
	s, _ := setup(t)
	t.Setenv("MANAGER_DIR", t.TempDir())
	for _, path := range []string{"", "docs.js", "docs.css", "openapi.json", "openapi-graph-compat.json", "openapi-meta-templates.json", "openapi-miniapps.json"} {
		req := httptest.NewRequest("GET", "/manager/docs/"+path, nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("%s: %d", path, w.Code)
		}
		csp := w.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "frame-ancestors 'self'") || !strings.Contains(csp, "connect-src 'self'") || strings.Contains(csp, "https:") {
			t.Fatal(csp)
		}
		if strings.HasSuffix(path, ".json") {
			var spec struct {
				Info  struct{ Version string }
				Paths map[string]any
			}
			if err := json.Unmarshal(w.Body.Bytes(), &spec); err != nil || len(spec.Paths) == 0 || spec.Info.Version == "" {
				t.Fatalf("invalid embedded %s", path)
			}
		}
		if path == "" && !bytes.Contains(w.Body.Bytes(), []byte("Connect|API DOCs")) {
			t.Fatal("SPA fallback instead of reference")
		}
	}
	want(t, s, "GET", "/manager/docs/missing", "", "", 404)
	b := want(t, s, "GET", "/manager/assets/runtime-config.js", "", "", 200)
	if !bytes.Contains(b, []byte(`"docs":true`)) {
		t.Fatal("documentation disabled")
	}
}
