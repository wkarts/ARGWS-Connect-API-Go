package connect

import (
	"context"
	"encoding/json"
	"errors"
	"go.mau.fi/whatsmeow/types"
	"net/url"
	"strings"

	"go.mau.fi/whatsmeow"
)

const catalogModernTransport = "whatsmeow-owner-graphql"

type catalogModernWriter interface {
	CatalogOwnerCreate(context.Context, whatsmeow.CatalogOwnerProductInfo) (*whatsmeow.CatalogOwnerProduct, error)
	CatalogOwnerUpdate(context.Context, string, whatsmeow.CatalogOwnerProductInfo) (*whatsmeow.CatalogOwnerProduct, error)
	CatalogOwnerDelete(context.Context, []string) (int, error)
}
type catalogModernExisting func(context.Context, string) (whatsmeow.CatalogOwnerProductInfo, error)

func modernCatalogFailure(e error) (string, error) {
	switch {
	case errors.Is(e, whatsmeow.ErrCatalogOwnerAuth):
		return "rejected", &ResponseError{502, "WhatsApp recusou a autorização comercial; reconecte a instância antes de uma nova operação."}
	case errors.Is(e, whatsmeow.ErrCatalogOwnerRecovery):
		return "not_submitted", &ResponseError{409, "WhatsApp exige recuperação comercial no aparelho principal; nenhuma solicitação de produto enviada."}
	case errors.Is(e, whatsmeow.ErrCatalogOwnerUnavailable), errors.Is(e, whatsmeow.ErrCatalogOwnerBusy), errors.Is(e, whatsmeow.ErrCatalogOwnerReconnect), errors.Is(e, whatsmeow.ErrCatalogOwnerInput), errors.Is(e, whatsmeow.ErrCatalogOwnerTimeout):
		return "not_submitted", &ResponseError{502, "WhatsApp não estabeleceu a sessão comercial necessária; nenhuma solicitação de produto enviada."}
	default:
		return "unknown", catalogMutationUnknown(502)
	}
}
func modernCatalogProduct(p *whatsmeow.CatalogOwnerProduct) (Object, error) {
	if p == nil || p.ID == "" || !catalogTextValid(p.ID, 256) || !catalogTextValid(p.Name, 4096) {
		return nil, catalogMutationUnknown(502)
	}
	out := Object{"id": p.ID, "name": p.Name}
	for key, v := range map[string]string{"description": p.Description, "url": p.URL, "retailerId": p.RetailerID, "currency": p.Currency} {
		if v != "" {
			if !catalogTextValid(v, 8192) {
				return nil, catalogMutationUnknown(502)
			}
			out[key] = v
		}
	}
	if len(p.Price) > 0 && string(p.Price) != "null" {
		var raw string
		if json.Unmarshal(p.Price, &raw) != nil {
			raw = string(p.Price)
		}
		if !catalogPrice1000.MatchString(raw) {
			return nil, catalogMutationUnknown(502)
		}
		out["priceRaw"] = raw
	}
	if len(p.IsHidden) > 0 && string(p.IsHidden) != "null" {
		var v bool
		if json.Unmarshal(p.IsHidden, &v) != nil {
			return nil, catalogMutationUnknown(502)
		}
		out["isHidden"] = v
	}
	if p.Media != nil && len(p.Media.Images) > 0 {
		image := p.Media.Images[0]
		urls := Object{}
		if image.OriginalImageURL != "" {
			if !catalogModernImageURL(image.OriginalImageURL) {
				return nil, catalogMutationUnknown(502)
			}
			urls["original"] = image.OriginalImageURL
		}
		if image.RequestImageURL != "" {
			if !catalogModernImageURL(image.RequestImageURL) {
				return nil, catalogMutationUnknown(502)
			}
			urls["requested"] = image.RequestImageURL
		}
		if len(urls) > 0 {
			out["imageUrls"] = urls
		}
	}
	if p.StatusInfo != nil && p.StatusInfo.Status != "" {
		if !catalogTextValid(p.StatusInfo.Status, 128) {
			return nil, catalogMutationUnknown(502)
		}
		out["reviewStatus"] = Object{"whatsapp": p.StatusInfo.Status}
	}
	return out, nil
}
func runModernCatalogMutation(ctx context.Context, p catalogMutationPlan, writer catalogModernWriter, upload catalogImageUpload, existing catalogModernExisting, current func() bool) (Object, string, error) {
	if writer == nil || current == nil || !current() {
		return nil, "not_submitted", ErrDisconnected
	}
	in := p.input
	out := Object{"mutationState": "confirmed", "operation": p.operation, "requestId": in.RequestID, "provider": "WHATSAPP-WHATSMEOW", "capability": catalogConditional, "transport": catalogModernTransport, "wuid": p.owner.String()}
	if p.operation == "productDelete" {
		n, e := writer.CatalogOwnerDelete(ctx, []string{in.ProductID})
		if e != nil {
			state, err := modernCatalogFailure(e)
			return nil, state, err
		}
		if !current() || n != 1 {
			if n == 0 && current() {
				return nil, "rejected", &ResponseError{409, "WhatsApp confirmou que nenhum produto foi excluído."}
			}
			return nil, "unknown", catalogMutationUnknown(502)
		}
		out["productId"] = in.ProductID
		out["deleted"] = n
		return out, "confirmed", nil
	}
	info := whatsmeow.CatalogOwnerProductInfo{}
	if p.operation == "productUpdate" {
		if existing == nil {
			return nil, "not_submitted", ErrUnsupported
		}
		var e error
		info, e = existing(ctx, in.ProductID)
		if e != nil || !current() {
			return nil, "not_submitted", &ResponseError{502, "WhatsApp não confirmou os dados atuais do produto; nenhuma alteração enviada."}
		}
	}
	if in.Name != nil {
		info.Name = *in.Name
	}
	if in.Description != nil {
		info.Description = *in.Description
	}
	if in.RetailerID != nil {
		info.RetailerID = *in.RetailerID
	}
	if in.IsHidden != nil {
		info.IsHidden = in.IsHidden
	}
	if in.PriceAmount1000 != nil {
		info.Price = in.PriceAmount1000
		info.Currency = *in.Currency
	}
	if in.OriginCountryCode != nil {
		info.ComplianceInfo = &whatsmeow.CatalogOwnerCompliance{CountryCodeOrigin: *in.OriginCountryCode}
	}
	if in.CountryExempt {
		info.ComplianceCategory = "COUNTRY_ORIGIN_EXEMPT"
	}
	if len(p.images) > 0 {
		info.Media.Image = nil
		for _, data := range p.images {
			if upload == nil || !current() {
				return nil, "not_submitted", ErrDisconnected
			}
			u, e := upload(ctx, data)
			if e != nil {
				return nil, "not_submitted", e
			}
			if !catalogImageURL(u) {
				return nil, "not_submitted", &ResponseError{502, "WhatsApp não confirmou a imagem; nenhuma alteração enviada."}
			}
			info.Media.Image = append(info.Media.Image, whatsmeow.CatalogOwnerImage{URL: u})
		}
	}
	if strings.TrimSpace(info.Name) == "" || len(info.Media.Image) == 0 || !current() {
		return nil, "not_submitted", &ResponseError{502, "Dados completos do produto não comprovados; nenhuma alteração enviada."}
	}
	var product *whatsmeow.CatalogOwnerProduct
	var e error
	if p.operation == "productCreate" {
		product, e = writer.CatalogOwnerCreate(ctx, info)
	} else {
		product, e = writer.CatalogOwnerUpdate(ctx, in.ProductID, info)
	}
	if e != nil {
		state, err := modernCatalogFailure(e)
		return nil, state, err
	}
	if !current() {
		return nil, "unknown", catalogMutationUnknown(502)
	}
	normalized, e := modernCatalogProduct(product)
	if e != nil || p.operation == "productUpdate" && str(normalized, "id") != in.ProductID {
		return nil, "unknown", catalogMutationUnknown(502)
	}
	// Match every field echoed by upstream. ID + explicit successful mutation
	// envelope proves acknowledgement; missing echo is never proof of visibility.
	for _, f := range []struct {
		key  string
		want *string
	}{{"name", in.Name}, {"description", in.Description}, {"retailerId", in.RetailerID}, {"priceRaw", in.PriceAmount1000}, {"currency", in.Currency}} {
		if value, present := normalized[f.key]; present && f.want != nil && value != *f.want {
			return nil, "unknown", catalogMutationUnknown(502)
		}
	}
	if v, present := normalized["isHidden"]; present && in.IsHidden != nil && v != *in.IsHidden {
		return nil, "unknown", catalogMutationUnknown(502)
	}
	out["productId"] = product.ID
	out["product"] = normalized
	out["visibilityVerified"] = false
	return out, "confirmed", nil
}

// Modern owner read returns the provider page directly. It never falls back
// to IQ, which would make opaque cursors and observed state ambiguous.
type catalogModernReader interface {
	CatalogOwnerRead(context.Context, int, string) (*whatsmeow.CatalogOwnerPage, error)
}

func catalogModernImageURL(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" || len(raw) > 4096 {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "whatsapp.net" || strings.HasSuffix(h, ".whatsapp.net") || h == "fbcdn.net" || strings.HasSuffix(h, ".fbcdn.net")
}
func modernCatalogReadFailure(e error) error {
	if errors.Is(e, whatsmeow.ErrCatalogOwnerTimeout) || errors.Is(e, context.DeadlineExceeded) {
		return &ResponseError{504, "WhatsApp não confirmou a consulta moderna de catálogo no prazo."}
	}
	return &ResponseError{502, "WhatsApp não confirmou a consulta moderna de catálogo; verifique a sessão e o suporte comercial."}
}
func readModernCatalog(ctx context.Context, p catalogPlan, own types.JID, reader catalogModernReader, current func() bool) (Object, error) {
	if reader == nil || !current() {
		return nil, ErrDisconnected
	}
	seenID := map[string]bool{}
	seenCursor := map[string]bool{}
	cursor := p.cursor
	if cursor != "" {
		seenCursor[cursor] = true
	}
	items := make([]Object, 0)
	size := 0
	for n := 0; n < p.pages; n++ {
		if !current() {
			return nil, ErrDisconnected
		}
		page, e := reader.CatalogOwnerRead(ctx, p.limit, cursor)
		if e != nil {
			return nil, modernCatalogReadFailure(e)
		}
		if page == nil || len(page.Products) > p.limit || !current() {
			return nil, catalogMalformed()
		}
		for i := range page.Products {
			product, e := modernCatalogProduct(&page.Products[i])
			if e != nil || str(product, "name") == "" || seenID[str(product, "id")] {
				return nil, catalogMalformed()
			}
			seenID[str(product, "id")] = true
			raw, _ := json.Marshal(product)
			size += len(raw)
			if size > catalogResultBudget {
				return nil, catalogMalformed()
			}
			items = append(items, product)
		}
		cursor = page.NextPageCursor
		if cursor == "" {
			break
		}
		if seenCursor[cursor] || !catalogTextValid(cursor, 4096) || strings.ContainsAny(cursor, "\r\n\t") {
			return nil, catalogMalformed()
		}
		seenCursor[cursor] = true
	}
	return Object{"wuid": own.String(), "provider": "WHATSAPP-WHATSMEOW", "transport": catalogModernTransport, "capability": catalogConditional, "pageSize": p.limit, "catalog": items, "catalogLength": len(items), "hasMore": cursor != "", "nextPageCursor": cursor, "isBusiness": true, "numberExists": true}, nil
}
func findModernCatalogProduct(ctx context.Context, reader catalogModernReader, id string, current func() bool) (whatsmeow.CatalogOwnerProductInfo, error) {
	var out whatsmeow.CatalogOwnerProductInfo
	seen := map[string]bool{}
	seenIDs := map[string]bool{}
	cursor := ""
	for pageCount := 0; pageCount < 20; pageCount++ {
		if !current() {
			return out, ErrDisconnected
		}
		page, e := reader.CatalogOwnerRead(ctx, 100, cursor)
		if e != nil || page == nil || !current() {
			return out, modernCatalogReadFailure(e)
		}
		for _, p := range page.Products {
			if seenIDs[p.ID] {
				return out, catalogMalformed()
			}
			seenIDs[p.ID] = true
			if p.ID != id {
				continue
			}
			if _, e := modernCatalogProduct(&p); e != nil || p.Name == "" || p.Media == nil || len(p.Media.Images) == 0 || len(p.Media.Images) > 10 {
				return out, catalogMalformed()
			}
			out.Name = p.Name
			out.Description = p.Description
			out.RetailerID = p.RetailerID
			out.URL = p.URL
			if len(p.Price) > 0 && string(p.Price) != "null" {
				var v string
				if json.Unmarshal(p.Price, &v) != nil {
					v = string(p.Price)
				}
				if !catalogPrice1000.MatchString(v) || !catalogCurrency.MatchString(p.Currency) {
					return out, catalogMalformed()
				}
				out.Price = &v
				out.Currency = p.Currency
			}
			if len(p.IsHidden) > 0 && string(p.IsHidden) != "null" {
				var v bool
				if json.Unmarshal(p.IsHidden, &v) != nil {
					return out, catalogMalformed()
				}
				out.IsHidden = &v
			} else {
				return out, catalogMalformed()
			}
			for _, im := range p.Media.Images {
				if im.OriginalImageURL == "" || !catalogModernImageURL(im.OriginalImageURL) {
					return out, catalogMalformed()
				}
				out.Media.Image = append(out.Media.Image, whatsmeow.CatalogOwnerImage{URL: im.OriginalImageURL})
			}
			return out, nil
		}
		cursor = page.NextPageCursor
		if cursor == "" {
			break
		}
		if seen[cursor] {
			return out, catalogMalformed()
		}
		seen[cursor] = true
	}
	return out, &ResponseError{409, "Produto não localizado no catálogo próprio verificado; nenhuma edição enviada."}
}
