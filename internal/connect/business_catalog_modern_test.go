package connect

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"go.mau.fi/whatsmeow"
)

type modernWriterFixture struct {
	calls int
	op    string
	info  whatsmeow.CatalogOwnerProductInfo
	err   error
}

func (f *modernWriterFixture) result(p whatsmeow.CatalogOwnerProductInfo, id string) (*whatsmeow.CatalogOwnerProduct, error) {
	f.calls++
	f.info = p
	if f.err != nil {
		return nil, f.err
	}
	x := &whatsmeow.CatalogOwnerProduct{ID: id, Name: p.Name, Description: p.Description, RetailerID: p.RetailerID, Currency: p.Currency, URL: p.URL}
	if p.Price != nil {
		x.Price, _ = json.Marshal(*p.Price)
	}
	if p.IsHidden != nil {
		x.IsHidden, _ = json.Marshal(*p.IsHidden)
	}
	return x, nil
}
func (f *modernWriterFixture) CatalogOwnerCreate(_ context.Context, p whatsmeow.CatalogOwnerProductInfo) (*whatsmeow.CatalogOwnerProduct, error) {
	f.op = "create"
	return f.result(p, "101")
}
func (f *modernWriterFixture) CatalogOwnerUpdate(_ context.Context, id string, p whatsmeow.CatalogOwnerProductInfo) (*whatsmeow.CatalogOwnerProduct, error) {
	f.op = "update"
	return f.result(p, id)
}
func (f *modernWriterFixture) CatalogOwnerDelete(_ context.Context, ids []string) (int, error) {
	f.op = "delete"
	f.calls++
	if len(ids) != 1 {
		return 0, errors.New("wrong scope")
	}
	return 1, f.err
}

func TestBusinessCatalogModernAdapterNoFallback(t *testing.T) {
	in := catalogMutationInput{RequestID: "modern-fixture-0001", Confirm: true, ExpectedOwnerJID: "5511999999999@s.whatsapp.net", Name: pointer("Product"), PriceAmount1000: pointer("25990"), Currency: pointer("BRL"), Images: []catalogImageInput{catalogTestImage(t)}}
	p, e := planCatalogMutation("productCreate", in)
	if e != nil {
		t.Fatal(e)
	}
	if p.input.Transport != "modern" {
		t.Fatal("wrong default")
	}
	f := &modernWriterFixture{}
	upload := func(context.Context, []byte) (string, error) { return "https://mmg.whatsapp.net/example", nil }
	current := func() bool { return true }
	out, state, e := runModernCatalogMutation(context.Background(), p, f, upload, nil, current)
	if e != nil || state != "confirmed" || str(out, "productId") != "101" || f.calls != 1 || f.op != "create" || len(f.info.Media.Image) != 1 || *f.info.Price != "25990" {
		t.Fatalf("modern create state=%s result=%v error=%v", state, out, e)
	}
	edit := catalogMutationInput{RequestID: "modern-fixture-0002", Confirm: true, ExpectedOwnerJID: in.ExpectedOwnerJID, ProductID: "101", Name: pointer("Edited")}
	if _, e = planCatalogMutation("productUpdate", edit); e == nil {
		t.Fatal("unknown compliance accepted")
	}
	edit.OriginCountryCode = pointer("BR")
	p, e = planCatalogMutation("productUpdate", edit)
	if e != nil {
		t.Fatal(e)
	}
	existing := func(_ context.Context, id string) (whatsmeow.CatalogOwnerProductInfo, error) {
		if id != "101" {
			t.Fatal("wrong product")
		}
		return whatsmeow.CatalogOwnerProductInfo{Name: "Product", Description: "Keep desc", RetailerID: "KEEP", URL: "https://fixture.invalid", Currency: "BRL", Price: pointer("25990"), Media: whatsmeow.CatalogOwnerMedia{Image: []whatsmeow.CatalogOwnerImage{{URL: "https://mmg.whatsapp.net/existing"}}}}, nil
	}
	out, state, e = runModernCatalogMutation(context.Background(), p, f, nil, existing, current)
	if e != nil || state != "confirmed" || f.calls != 2 || f.op != "update" || f.info.RetailerID != "KEEP" || f.info.Description != "Keep desc" || len(f.info.Media.Image) != 1 || f.info.ComplianceInfo.CountryCodeOrigin != "BR" {
		t.Fatalf("modern edit=%v %s %v", out, state, e)
	}
	f.err = whatsmeow.ErrCatalogOwnerUnknown
	_, state, e = runModernCatalogMutation(context.Background(), p, f, nil, existing, current)
	if e == nil || state != "unknown" || f.calls != 3 {
		t.Fatal("ambiguous mutation was not unknown")
	}
	f.err = nil
	del := catalogMutationInput{RequestID: "modern-fixture-0003", Confirm: true, ExpectedOwnerJID: in.ExpectedOwnerJID, ProductID: "101"}
	p, e = planCatalogMutation("productDelete", del)
	if e != nil {
		t.Fatal(e)
	}
	out, state, e = runModernCatalogMutation(context.Background(), p, f, nil, nil, current)
	if e != nil || state != "confirmed" || intv(out, "deleted") != 1 || f.calls != 4 || f.op != "delete" {
		t.Fatal("delete not verified")
	}
}

type modernReaderFixture struct {
	owner  string
	calls  int
	repeat bool
}

func (f *modernReaderFixture) CatalogOwnerRead(_ context.Context, limit int, cursor string) (*whatsmeow.CatalogOwnerPage, error) {
	f.calls++
	id, name, next := f.owner+"01", "Produto sintético "+f.owner+"-first", "fixture-next"
	if cursor != "" {
		id, name, next = f.owner+"02", "Produto sintético "+f.owner+"-second", ""
	}
	if f.repeat {
		next = "fixture-next"
	}
	return &whatsmeow.CatalogOwnerPage{Products: []whatsmeow.CatalogOwnerProduct{{ID: id, Name: name, Description: "Synthetic", RetailerID: "SKU", Currency: "BRL", Price: json.RawMessage(`"25990"`), IsHidden: json.RawMessage("false"), Media: &whatsmeow.CatalogOwnerReadMedia{Images: []whatsmeow.CatalogOwnerReadImage{{OriginalImageURL: "https://mmg.whatsapp.net/fixture-image"}}}}}, NextPageCursor: next}, nil
}
func TestBusinessCatalogModernReadPagesAndVerifiedEditInput(t *testing.T) {
	own, _ := catalogOwner("5511999999999@s.whatsapp.net")
	f := &modernReaderFixture{owner: own.User}
	p := catalogPlan{limit: 10, pages: 2, owner: own}
	current := func() bool { return true }
	out, e := readModernCatalog(context.Background(), p, own, f, current)
	if e != nil || intv(out, "catalogLength") != 2 || str(out, "transport") != catalogModernTransport || f.calls != 2 {
		t.Fatalf("read result=%v err=%v", out, e)
	}
	info, e := findModernCatalogProduct(context.Background(), f, own.User+"02", current)
	if e != nil || info.RetailerID != "SKU" || info.IsHidden == nil || len(info.Media.Image) != 1 {
		t.Fatalf("edit source=%v err=%v", info, e)
	}
	f.repeat = true
	if _, e = readModernCatalog(context.Background(), p, own, f, current); e == nil {
		t.Fatal("repeated cursor accepted")
	}
}
