package connect

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

func catalogFixtureProduct(id string) waBinary.Node {
	return waBinary.Node{Tag: "product", Attrs: waBinary.Attrs{"is_hidden": "true"}, Content: []waBinary.Node{
		catalogValue("id", id), catalogValue("name", "Produto sintético"), catalogValue("currency", "BRL"), catalogValue("price", "25990"), catalogValue("retailer_id", "SKU-FIXTURE"), catalogValue("description", "Descrição sintética"), catalogValue("secret", "SECRET_NOT_EXPOSED"),
		{Tag: "media", Content: []waBinary.Node{{Tag: "image", Content: []waBinary.Node{catalogValue("request_image_url", "https://mmg.whatsapp.net/fixture.png"), catalogValue("original_image_url", "javascript:alert(1)")}}}},
		{Tag: "status_info", Content: []waBinary.Node{catalogValue("status", "APPROVED")}},
	}}
}
func catalogFixtureResult(tag string, children ...waBinary.Node) *waBinary.Node {
	return &waBinary.Node{Tag: "iq", Attrs: waBinary.Attrs{"type": "result"}, Content: []waBinary.Node{{Tag: tag, Content: children}}}
}
func TestBusinessCatalogNativeIQPaginationAndCollections(t *testing.T) {
	owner, e := catalogOwner("5511999999999:4@s.whatsapp.net")
	if e != nil || owner.String() != "5511999999999@s.whatsapp.net" {
		t.Fatal("owner normalization")
	}
	p, e := planCatalog(catalogInput{}, false)
	if e != nil {
		t.Fatal(e)
	}
	p.owner = owner
	p.cursor = "previous"
	p.pages = 2
	calls := 0
	out, e := readNativeCatalog(context.Background(), p, owner, func(_ context.Context, q whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
		calls++
		if q.Namespace != "w:biz:catalog" || q.Type != "get" || q.To != types.ServerJID || q.Timeout != 15*time.Second || !q.NoRetry || q.SMaxID != "" {
			t.Fatal("wrong query envelope")
		}
		n := q.Content.([]waBinary.Node)[0]
		if n.Tag != "product_catalog" || n.Attrs["jid"] != owner.String() || n.Attrs["allow_shop_source"] != "true" {
			t.Fatal("wrong catalog owner")
		}
		after, _, _ := catalogTag(n, "after", 4096)
		if calls == 1 {
			if after != "previous" {
				t.Fatal("cursor not forwarded")
			}
			return catalogFixtureResult("product_catalog", catalogFixtureProduct("one"), waBinary.Node{Tag: "paging", Content: []waBinary.Node{catalogValue("after", "cursor-two")}}), nil
		}
		if after != "cursor-two" {
			t.Fatal("provider cursor not forwarded")
		}
		return catalogFixtureResult("product_catalog", catalogFixtureProduct("two")), nil
	})
	if e != nil || calls != 2 || out["catalogLength"] != 2 || out["hasMore"] != false || out["nextPageCursor"] != "" || out["isBusiness"] != true {
		t.Fatalf("catalog pagination: %#v %v", out, e)
	}
	raw, e := json.Marshal(out)
	if e != nil || !strings.Contains(string(raw), `"price":25990`) || !strings.Contains(string(raw), `"isHidden":true`) || !strings.Contains(string(raw), "SKU-FIXTURE") || !strings.Contains(string(raw), "mmg.whatsapp.net") || strings.Contains(string(raw), "SECRET_NOT_EXPOSED") || strings.Contains(string(raw), "javascript:") {
		t.Fatalf("unsafe or incorrect catalog JSON: %s", raw)
	}
	coll, e := planCatalog(catalogInput{}, true)
	if e != nil {
		t.Fatal(e)
	}
	out, e = readNativeCatalog(context.Background(), coll, owner, func(_ context.Context, q whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
		n := q.Content.([]waBinary.Node)[0]
		if q.SMaxID != "35" || n.Tag != "collections" || n.Attrs["biz_jid"] != owner.String() {
			t.Fatal("collections envelope")
		}
		v, _, _ := catalogTag(n, "collection_limit", 64)
		if v != "20" {
			t.Fatal("collection limit")
		}
		return catalogFixtureResult("collections", waBinary.Node{Tag: "collection", Content: []waBinary.Node{catalogValue("id", "c1"), catalogValue("name", "Coleção"), catalogFixtureProduct("one")}}), nil
	})
	if e != nil || out["collectionsLength"] != 1 {
		t.Fatalf("collections not parsed: %v", e)
	}
}
func TestBusinessCatalogRefusalTimeoutAndMalformedNeverEmptySuccess(t *testing.T) {
	p, _ := planCatalog(catalogInput{}, false)
	p.pages = 1
	owner, _ := catalogOwner("123@lid")
	if owner.String() != "123@lid" {
		t.Fatal("LID coerced")
	}
	empty, e := readNativeCatalog(context.Background(), p, owner, func(context.Context, whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
		return catalogFixtureResult("product_catalog"), nil
	})
	if e != nil || empty["catalogLength"] != 0 || empty["isBusiness"] != nil || empty["numberExists"] != nil {
		t.Fatal("actual empty result misrepresented")
	}
	for _, x := range []struct {
		resp *waBinary.Node
		err  error
		code int
	}{
		{nil, &whatsmeow.IQError{Code: 403, Text: "SECRET_NOT_EXPOSED"}, 502},
		{nil, whatsmeow.ErrIQTimedOut, 504},
		{nil, &whatsmeow.IQError{Code: 429}, 429},
		{nil, errors.New("SECRET_NOT_EXPOSED"), 502},
		{catalogFixtureResult("unrelated"), nil, 502},
		{catalogFixtureResult("product_catalog", waBinary.Node{Tag: "product"}), nil, 502},
	} {
		v, e := readNativeCatalog(context.Background(), p, owner, func(context.Context, whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) { return x.resp, x.err })
		var re *ResponseError
		if v != nil || !errors.As(e, &re) || re.Code != x.code || strings.Contains(re.Message, "SECRET_NOT_EXPOSED") {
			t.Fatalf("upstream failure masked: %v %v", v, e)
		}
	}
	p.cursor = "same"
	v, e := readNativeCatalog(context.Background(), p, owner, func(context.Context, whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
		return catalogFixtureResult("product_catalog", waBinary.Node{Tag: "paging", Content: []waBinary.Node{catalogValue("after", "same")}}), nil
	})
	if e == nil || v != nil {
		t.Fatal("cyclic cursor accepted")
	}
	for _, raw := range []string{"123@g.us", "status@broadcast", "abc@lid", "123@s.whatsapp.net@evil", "123.1:1@s.whatsapp.net"} {
		if _, e = catalogOwner(raw); e == nil {
			t.Fatal("non-user identity accepted")
		}
	}
	limit := 101
	if _, e = planCatalog(catalogInput{Limit: &limit}, false); e == nil {
		t.Fatal("unbounded page size accepted")
	}
}

type catalogFixtureEngine struct {
	*fakeEngine
	calls int
	owner types.JID
	fail  error
}

func (f *catalogFixtureEngine) ReadBusinessCatalog(ctx context.Context, p catalogPlan) (Object, error) {
	f.calls++
	owner := p.owner
	if owner.IsEmpty() {
		owner = f.owner
	}
	return readNativeCatalog(ctx, p, owner, func(_ context.Context, q whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
		if f.fail != nil {
			return nil, f.fail
		}
		n := q.Content.([]waBinary.Node)[0]
		if n.Tag == "collections" {
			return catalogFixtureResult("collections", waBinary.Node{Tag: "collection", Content: []waBinary.Node{catalogValue("id", "c1"), catalogValue("name", "Coleção")}}), nil
		}
		return catalogFixtureResult("product_catalog", catalogFixtureProduct(owner.User)), nil
	})
}
func TestBusinessCatalogRESTInstanceAuthAndExplicitCapability(t *testing.T) {
	engines := map[string]*catalogFixtureEngine{}
	s, e := newContractTestServer(t, t.TempDir(), adminKey, "https://fixture.invalid", func(i Instance, emit func(Event)) (Engine, error) {
		owner, _ := catalogOwner("5511999999999@s.whatsapp.net")
		if i.Name == "two" {
			owner, _ = catalogOwner("5511888888888@s.whatsapp.net")
		}
		f := &catalogFixtureEngine{fakeEngine: &fakeEngine{state: "open", emit: emit}, owner: owner}
		engines[i.Name] = f
		return f, nil
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	cap := want(t, s, "GET", "/business/capabilities/one", "one-token", "", 200)
	if !strings.Contains(string(cap), `"status":"experimental"`) || !strings.Contains(string(cap), `"writeCatalog":true`) || !strings.Contains(string(cap), `"writeReady":false`) {
		t.Fatal("false capability advertised")
	}
	want(t, s, "POST", "/business/getCatalog/two", "one-token", `{}`, 401)
	want(t, s, "GET", "/business/capabilities/two", "one-token", "", 401)
	want(t, s, "POST", "/business/getCatalog/one", "one-token", `{"number":"123@g.us"}`, 400)
	want(t, s, "POST", "/business/getCatalog/one", "one-token", `{"limit":0}`, 400)
	b := want(t, s, "POST", "/business/getCatalog/one", "one-token", `{"limit":10,"maxPages":1}`, 200)
	if !strings.Contains(string(b), "5511999999999") || strings.Contains(string(b), "5511888888888") {
		t.Fatal("wrong instance own catalog")
	}
	if engines["one"].calls != 1 || engines["two"].calls != 0 {
		t.Fatal("unauthorized provider reads")
	}
	want(t, s, "POST", "/business/getCollections/one", "one-token", `{}`, 200)
	engines["one"].fail = whatsmeow.ErrIQTimedOut
	want(t, s, "POST", "/business/getCatalog/one", "one-token", `{}`, 504)
}
