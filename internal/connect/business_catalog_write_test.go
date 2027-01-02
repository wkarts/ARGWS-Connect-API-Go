package connect

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

func pointer[T any](v T) *T { return &v }
func catalogTestImage(t *testing.T) catalogImageInput {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 250, G: 20, B: 50, A: 255})
	var b bytes.Buffer
	if e := png.Encode(&b, img); e != nil {
		t.Fatal(e)
	}
	return catalogImageInput{MIME: "image/png", DataBase64: base64.StdEncoding.EncodeToString(b.Bytes())}
}
func catalogWriteFixtureResponse(p catalogMutationPlan, q whatsmeow.DangerousInfoQuery) *waBinary.Node {
	n := q.Content.([]waBinary.Node)[0]
	if p.operation == "productDelete" {
		return &waBinary.Node{Tag: "iq", Attrs: waBinary.Attrs{"type": "result"}, Content: []waBinary.Node{{Tag: n.Tag, Attrs: waBinary.Attrs{"deleted_count": "1"}}}}
	}
	id := p.input.ProductID
	if id == "" {
		id = "product-FIXTURE"
	}
	name := "Fixture"
	if p.input.Name != nil {
		name = *p.input.Name
	}
	product := waBinary.Node{Tag: "product", Attrs: waBinary.Attrs{"is_hidden": "false"}, Content: []waBinary.Node{catalogValue("id", id), catalogValue("name", name), {Tag: "status_info", Content: []waBinary.Node{catalogValue("status", "PENDING")}}}}
	if p.input.IsHidden != nil && *p.input.IsHidden {
		product.Attrs["is_hidden"] = "true"
	}
	for _, f := range []struct {
		tag   string
		value *string
	}{{"description", p.input.Description}, {"retailer_id", p.input.RetailerID}, {"price", p.input.PriceAmount1000}, {"currency", p.input.Currency}} {
		if f.value != nil {
			product.Content = append(product.Content.([]waBinary.Node), catalogValue(f.tag, *f.value))
		}
	}
	if len(p.images) > 0 {
		product.Content = append(product.Content.([]waBinary.Node), waBinary.Node{Tag: "media", Content: []waBinary.Node{{Tag: "image", Content: []waBinary.Node{catalogValue("original_image_url", "https://mmg.whatsapp.net/fixture-image")}}}})
	}
	return catalogFixtureResult(n.Tag, product)
}
func TestBusinessCatalogWriteLegacyExactIQAndConfirmation(t *testing.T) {
	in := catalogMutationInput{Transport: "legacy", RequestID: "fixture-request-0001", ExpectedOwnerJID: "5511999999999@s.whatsapp.net", Confirm: true, Name: pointer("Fixture"), Description: pointer("Synthetic"), RetailerID: pointer("SKU"), PriceAmount1000: pointer("25990"), Currency: pointer("BRL"), OriginCountryCode: pointer("BR"), IsHidden: pointer(false), Images: []catalogImageInput{catalogTestImage(t)}}
	p, e := planCatalogMutation("productCreate", in)
	if e != nil {
		t.Fatal(e)
	}
	sent, uploads := 0, 0
	out, state, e := runCatalogMutation(context.Background(), p, func(_ context.Context, q whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
		sent++
		if q.Namespace != "w:biz:catalog" || q.Type != "set" || q.To != types.ServerJID || !q.NoRetry {
			t.Fatal("incorrect mutation IQ")
		}
		n := q.Content.([]waBinary.Node)[0]
		if n.Tag != "product_catalog_add" || n.Attrs["v"] != "1" {
			t.Fatal("wrong create stanza")
		}
		product, _ := n.GetOptionalChildByTag("product")
		price, _, _ := catalogTag(product, "price", 64)
		country, _ := product.GetOptionalChildByTag("compliance_info")
		origin, _, _ := catalogTag(country, "country_code_origin", 8)
		img, _ := product.GetOptionalChildByTag("media", "image")
		u, _, _ := catalogTag(img, "url", 4096)
		if price != "25990" || origin != "BR" || u != "https://mmg.whatsapp.net/fixture-image" {
			t.Fatal("wrong mutation fields")
		}
		return catalogWriteFixtureResponse(p, q), nil
	}, func(_ context.Context, b []byte) (string, error) {
		uploads++
		if len(b) == 0 {
			t.Fatal("missing image")
		}
		return "https://mmg.whatsapp.net/fixture-image", nil
	})
	if e != nil || state != "confirmed" || str(out, "productId") != "product-FIXTURE" || sent != 1 || uploads != 1 {
		t.Fatalf("create %v %s %v", out, state, e)
	}
	edit := catalogMutationInput{Transport: "legacy", RequestID: "fixture-request-0002", ExpectedOwnerJID: in.ExpectedOwnerJID, Confirm: true, ProductID: "product-FIXTURE", Name: pointer("Edited"), IsHidden: pointer(true)}
	p, e = planCatalogMutation("productUpdate", edit)
	if e != nil {
		t.Fatal(e)
	}
	out, state, e = runCatalogMutation(context.Background(), p, func(_ context.Context, q whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
		n := q.Content.([]waBinary.Node)[0]
		if n.Tag != "product_catalog_edit" {
			t.Fatal("wrong edit stanza")
		}
		item, _ := n.GetOptionalChildByTag("product")
		if _, ok := item.GetOptionalChildByTag("media"); ok {
			t.Fatal("edit omitted images but replaced media")
		}
		return catalogWriteFixtureResponse(p, q), nil
	}, nil)
	if e != nil || state != "confirmed" || str(out, "productId") != edit.ProductID {
		t.Fatal("edit failed", e)
	}
	del := catalogMutationInput{Transport: "legacy", RequestID: "fixture-request-0003", ExpectedOwnerJID: in.ExpectedOwnerJID, Confirm: true, ProductID: edit.ProductID}
	p, e = planCatalogMutation("productDelete", del)
	if e != nil {
		t.Fatal(e)
	}
	out, state, e = runCatalogMutation(context.Background(), p, func(_ context.Context, q whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
		n := q.Content.([]waBinary.Node)[0]
		if n.Tag != "product_catalog_delete" || len(n.GetChildren()) != 1 {
			t.Fatal("wrong delete stanza")
		}
		return catalogWriteFixtureResponse(p, q), nil
	}, nil)
	if e != nil || state != "confirmed" || intv(out, "deleted") != 1 {
		t.Fatal("delete failed", e)
	}
	for _, casev := range []struct {
		resp  *waBinary.Node
		err   error
		state string
	}{{nil, whatsmeow.ErrIQTimedOut, "unknown"}, {nil, &whatsmeow.IQError{Code: 403, Text: "SECRET"}, "rejected"}, {catalogFixtureResult("product_catalog_delete"), nil, "unknown"}, {&waBinary.Node{Tag: "iq", Attrs: waBinary.Attrs{"type": "result"}, Content: []waBinary.Node{{Tag: "product_catalog_delete", Attrs: waBinary.Attrs{"deleted_count": "0"}}}}, nil, "rejected"}} {
		n := 0
		v, st, e := runCatalogMutation(context.Background(), p, func(context.Context, whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
			n++
			return casev.resp, casev.err
		}, nil)
		if v != nil || e == nil || st != casev.state || n != 1 || strings.Contains(e.Error(), "SECRET") {
			t.Fatalf("mutation failure masked %s %v", st, e)
		}
	}
	in.Images = []catalogImageInput{{MIME: "image/png", DataBase64: base64.StdEncoding.EncodeToString([]byte("bad"))}}
	if _, e = planCatalogMutation("productCreate", in); e == nil {
		t.Fatal("invalid image accepted")
	}
	in.Images = []catalogImageInput{catalogTestImage(t)}
	in.Confirm = false
	if _, e = planCatalogMutation("productCreate", in); e == nil {
		t.Fatal("unconfirmed mutation accepted")
	}
}

type catalogTransportRoundTrip func(*http.Request) (*http.Response, error)

func (f catalogTransportRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestBusinessCatalogNativeImageUploadExactHashProxyAndRefusal(t *testing.T) {
	data, e := validatedCatalogImage(catalogTestImage(t))
	if e != nil {
		t.Fatal(e)
	}
	hash := sha256.Sum256(data)
	token := base64.RawURLEncoding.EncodeToString(hash[:])
	calls := 0
	client, closeIdle, e := catalogMediaHTTP("http://fixture-proxy.invalid:8080", true)
	if e != nil {
		t.Fatal(e)
	}
	defer closeIdle()
	u, _ := client.Transport.(*http.Transport).Proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: "mmg.whatsapp.net"}})
	if u.Host != "fixture-proxy.invalid:8080" {
		t.Fatal("proxy not preserved")
	}
	client.Transport = catalogTransportRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if r.URL.Host != "mmg.whatsapp.net" || r.URL.Path != "/product/image/"+token || r.URL.Query().Get("auth") != "fixture-auth-only" || r.URL.Query().Get("token") != token || !bytes.Equal(data, body) || r.Header.Get("Content-Type") != "application/octet-stream" {
			t.Fatal("wrong catalog image transport")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"direct_path":"/v/fixture?x=1"}`)), Header: make(http.Header), Request: r}, nil
	})
	u2, e := sendCatalogImage(context.Background(), client, "mmg.whatsapp.net", "fixture-auth-only", data)
	if e != nil || u2 != "https://mmg.whatsapp.net/v/fixture?x=1" || calls != 1 {
		t.Fatalf("upload %s %v", u2, e)
	}
	client.Transport = catalogTransportRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://evil.invalid/"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	if _, e = sendCatalogImage(context.Background(), client, "mmg.whatsapp.net", "fixture-auth-only", data); e == nil || calls != 2 {
		t.Fatal("redirect followed or falsely confirmed")
	}
	if _, e = sendCatalogImage(context.Background(), client, "evil.invalid", "fixture-auth-only", data); e == nil || calls != 2 {
		t.Fatal("arbitrary host accepted")
	}
	if _, e = catalogMediaPath("//evil.invalid/trick"); e == nil {
		t.Fatal("invalid media path")
	}
}

type catalogWriteFixtureEngine struct {
	*fakeEngine
	own    types.JID
	writes int
	fail   bool
}

func (f *catalogWriteFixtureEngine) Identity() (string, string) { return f.own.String(), "Fixture" }
func (f *catalogWriteFixtureEngine) WriteBusinessCatalog(ctx context.Context, p catalogMutationPlan) (Object, string, error) {
	f.writes++
	return runCatalogMutation(ctx, p, func(_ context.Context, q whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
		if f.fail {
			return nil, whatsmeow.ErrIQTimedOut
		}
		return catalogWriteFixtureResponse(p, q), nil
	}, func(context.Context, []byte) (string, error) { return "https://mmg.whatsapp.net/fixture-image", nil })
}
func TestBusinessCatalogWriteRESTScopeJournalAndNoReplay(t *testing.T) {
	engines := map[string]*catalogWriteFixtureEngine{}
	s, e := newContractTestServer(t, t.TempDir(), adminKey, "https://fixture.invalid", func(i Instance, emit func(Event)) (Engine, error) {
		raw := "5511999999999@s.whatsapp.net"
		if i.Name == "two" {
			raw = "5511888888888@s.whatsapp.net"
		}
		own, _ := catalogOwner(raw)
		f := &catalogWriteFixtureEngine{fakeEngine: &fakeEngine{state: "open", emit: emit}, own: own}
		engines[i.Name] = f
		return f, nil
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	in := catalogMutationInput{Transport: "legacy", RequestID: "write-fixture-create-01", ExpectedOwnerJID: engines["one"].own.String(), Confirm: true, Name: pointer("PRIVATE-SYNTHETIC-PRODUCT"), Images: []catalogImageInput{catalogTestImage(t)}}
	raw, _ := json.Marshal(in)
	caps := want(t, s, "GET", "/business/capabilities/one", "one-token", "", 200)
	if !strings.Contains(string(caps), `"writeReady":true`) || !strings.Contains(string(caps), in.ExpectedOwnerJID) {
		t.Fatal("write scope missing")
	}
	want(t, s, "POST", "/business/productCreate/two", "one-token", string(raw), 401)
	wrong := in
	wrong.ExpectedOwnerJID = engines["two"].own.String()
	badRaw, _ := json.Marshal(wrong)
	want(t, s, "POST", "/business/productCreate/one", "one-token", string(badRaw), 409)
	body := want(t, s, "POST", "/business/productCreate/one", "one-token", string(raw), 200)
	if !strings.Contains(string(body), `"mutationState":"confirmed"`) {
		t.Fatal("create not confirmed")
	}
	repeat := want(t, s, "POST", "/business/productCreate/one", "one-token", string(raw), 200)
	if !strings.Contains(string(repeat), `"replayed":true`) || engines["one"].writes != 1 {
		t.Fatal("duplicate publication")
	}
	in.Name = pointer("Changed")
	badRaw, _ = json.Marshal(in)
	want(t, s, "POST", "/business/productCreate/one", "one-token", string(badRaw), 409)
	i, _ := s.store.Get("one")
	var recorded string
	if e = s.store.db.QueryRow("SELECT body FROM manager_settings WHERE key=?", catalogJournalKey(i.ID, in.RequestID)).Scan(&recorded); e != nil || strings.Contains(recorded, "PRIVATE-SYNTHETIC-PRODUCT") || strings.Contains(recorded, "dataBase64") {
		t.Fatal("journal stored raw product or image")
	}
	statusPath := "/business/mutationStatus/one?requestId=" + in.RequestID + "&expectedOwnerJid=" + url.QueryEscape(in.ExpectedOwnerJID)
	want(t, s, "GET", statusPath, "two-token", "", 401)
	want(t, s, "GET", statusPath, "one-token", "", 200)
	in.RequestID = "write-fixture-timeout-02"
	engines["one"].fail = true
	raw, _ = json.Marshal(in)
	want(t, s, "POST", "/business/productCreate/one", "one-token", string(raw), 504)
	want(t, s, "POST", "/business/productCreate/one", "one-token", string(raw), 409)
	if engines["one"].writes != 2 || engines["two"].writes != 0 {
		t.Fatal("unknown mutation replay or scope violation")
	}
	statusPath = "/business/mutationStatus/one?requestId=" + in.RequestID + "&expectedOwnerJid=" + url.QueryEscape(in.ExpectedOwnerJID)
	body = want(t, s, "GET", statusPath, "one-token", "", 200)
	if !strings.Contains(string(body), `"mutationState":"unknown"`) {
		t.Fatal("unknown state not durable")
	}
	want(t, s, "DELETE", "/instance/delete/one", "one-token", "", 200)
	var count int
	if e = s.store.db.QueryRow("SELECT COUNT(*) FROM manager_settings WHERE key LIKE ?", catalogJournalPrefix(i.ID)+"%").Scan(&count); e != nil || count != 0 {
		t.Fatal("instance journal not removed")
	}
}
