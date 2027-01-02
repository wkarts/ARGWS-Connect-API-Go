package connect

// Test-only local browser harness. No WhatsApp network, credentials or real data.
import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

type browserCatalogEngine struct {
	*fakeEngine
	own types.JID
}

func (f *browserCatalogEngine) ReadBusinessCatalog(ctx context.Context, p catalogPlan) (Object, error) {
	owner := p.owner
	if owner.IsEmpty() {
		owner = f.own
	}
	return readNativeCatalog(ctx, p, owner, func(_ context.Context, q whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
		if owner.User == "5511777777777" {
			return nil, &whatsmeow.IQError{Code: 403, Text: "SECRET_MUST_NOT_APPEAR"}
		}
		if owner.User == "5511666666666" {
			return catalogFixtureResult("product_catalog"), nil
		}
		n := q.Content.([]waBinary.Node)[0]
		if n.Tag == "collections" {
			return catalogFixtureResult("collections", waBinary.Node{Tag: "collection", Content: []waBinary.Node{catalogValue("id", "c1"), catalogValue("name", "Coleção sintética"), catalogFixtureProduct(owner.User + "-collection")}}), nil
		}
		cursor, _, _ := catalogTag(n, "after", 4096)
		if cursor == "fixture-next" {
			return catalogFixtureResult("product_catalog", catalogFixtureProduct(owner.User+"-second")), nil
		}
		return catalogFixtureResult("product_catalog", catalogFixtureProduct(owner.User+"-first"), waBinary.Node{Tag: "paging", Content: []waBinary.Node{catalogValue("after", "fixture-next")}}), nil
	})
}
func TestBusinessCatalogBrowserFixture(t *testing.T) {
	handoff, dist := os.Getenv("CONNECT_CATALOG_BROWSER"), os.Getenv("CONNECT_CATALOG_MANAGER_DIST")
	if handoff == "" || dist == "" {
		t.Skip("browser fixture only")
	}
	if _, e := os.Stat(filepath.Join(dist, "index.html")); e != nil {
		t.Fatal("built manager missing")
	}
	t.Setenv("DATABASE_PROVIDER", "")
	t.Setenv("DATABASE_CONNECTION_URI", "")
	t.Setenv("CONNECT_TEST_MYSQL_ALL", "")
	t.Setenv("CONNECT_TEST_POSTGRES_ALL", "")
	s, e := newContractTestServer(t, t.TempDir(), adminKey, "https://fixture.invalid", func(i Instance, emit func(Event)) (Engine, error) {
		owner, _ := catalogOwner("5511999999999@s.whatsapp.net")
		if i.Name == "catalog-two" {
			owner, _ = catalogOwner("5511888888888@s.whatsapp.net")
		}
		return &browserCatalogEngine{fakeEngine: &fakeEngine{state: "open", emit: emit}, own: owner}, nil
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	create(t, s, "catalog-one", "catalog-token-one")
	create(t, s, "catalog-two", "catalog-token-two")
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/manager/assets/runtime-config.js" {
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`window.__CONNECT_WEB__={compatibility:'current',authMode:'access-code',appVersion:'develop'}`))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/manager/") {
			rel := strings.TrimPrefix(r.URL.Path, "/manager/")
			file := filepath.Join(dist, filepath.FromSlash(rel))
			clean, e := filepath.Rel(dist, file)
			if e != nil || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
				http.NotFound(w, r)
				return
			}
			if st, e := os.Stat(file); e != nil || st.IsDir() {
				file = filepath.Join(dist, "index.html")
			}
			http.ServeFile(w, r, file)
			return
		}
		// Browser must use the selected instance credential, not the global fallback.
		if strings.HasPrefix(r.URL.Path, "/business/") {
			want := "catalog-token-one"
			if strings.HasSuffix(r.URL.Path, "/catalog-two") {
				want = "catalog-token-two"
			}
			if r.Header.Get("apikey") != want {
				writeError(w, unauthorized())
				return
			}
		}
		s.ServeHTTP(w, r)
	}))
	defer web.Close()
	raw, _ := json.Marshal(Object{"url": web.URL, "admin": adminKey})
	if e = os.WriteFile(handoff, raw, 0600); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(150 * time.Second)
	for time.Now().Before(deadline) {
		if _, e = os.Stat(handoff + ".stop"); e == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("browser fixture timeout")
}
