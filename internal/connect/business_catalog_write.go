package connect

// Product mutation transport follows the exact Baileys v7.0.0-rc.9 dependency
// used by Connect API Node. Legacy IQ support is conditional. An IQ rejection,
// timeout or malformed acknowledgement is never confirmation of publication.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

const catalogImageLimit = 2 << 20
const catalogImageTotal = 8 << 20
const catalogImageCount = 5
const catalogMutationBodyLimit = 12 << 20
const catalogMutationLedgerLimit = 500
const catalogMutationBudget = 75 * time.Second

var catalogRequestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
var catalogPrice1000 = regexp.MustCompile(`^(0|[1-9][0-9]{0,14})$`)
var catalogCurrency = regexp.MustCompile(`^[A-Z]{3}$`)
var catalogCountry = regexp.MustCompile(`^[A-Z]{2}$`)

type catalogImageInput struct {
	MIME       string `json:"mime"`
	DataBase64 string `json:"dataBase64"`
}
type catalogMutationInput struct {
	Transport         string              `json:"transport,omitempty"`
	RequestID         string              `json:"requestId"`
	Confirm           bool                `json:"confirm"`
	ExpectedOwnerJID  string              `json:"expectedOwnerJid"`
	ProductID         string              `json:"productId"`
	Name              *string             `json:"name"`
	Description       *string             `json:"description"`
	RetailerID        *string             `json:"retailerId"`
	PriceAmount1000   *string             `json:"priceAmount1000"`
	Currency          *string             `json:"currency"`
	IsHidden          *bool               `json:"isHidden"`
	OriginCountryCode *string             `json:"originCountryCode"`
	CountryExempt     bool                `json:"countryExempt"`
	Images            []catalogImageInput `json:"images"`
}
type catalogMutationPlan struct {
	operation   string
	owner       types.JID
	input       catalogMutationInput
	images      [][]byte
	fingerprint string
}
type catalogMutationEngine interface {
	WriteBusinessCatalog(context.Context, catalogMutationPlan) (Object, string, error)
}
type catalogImageUpload func(context.Context, []byte) (string, error)

func validatedCatalogImage(in catalogImageInput) ([]byte, error) {
	if len(in.DataBase64) > base64.StdEncoding.EncodedLen(catalogImageLimit) || len(in.DataBase64) == 0 || strings.ContainsAny(in.DataBase64, "\r\n\t ") {
		return nil, bad("Imagem inválida ou acima de 2 MiB.")
	}
	raw, e := base64.StdEncoding.Strict().DecodeString(in.DataBase64)
	if e != nil || len(raw) == 0 || len(raw) > catalogImageLimit {
		return nil, bad("Imagem inválida ou acima de 2 MiB.")
	}
	cfg, format, e := image.DecodeConfig(bytes.NewReader(raw))
	if e != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 || int64(cfg.Width)*int64(cfg.Height) > 12_000_000 {
		return nil, bad("Imagem inválida ou dimensões acima do limite seguro.")
	}
	if format != "png" && format != "jpeg" || in.MIME != "image/"+format {
		return nil, bad("Use imagem PNG ou JPEG válida.")
	}
	img, decoded, e := image.Decode(bytes.NewReader(raw))
	if e != nil || decoded != format {
		return nil, bad("Imagem inválida.")
	}
	// Canonical re-encoding removes metadata and trailing bytes before publication.
	var out bytes.Buffer
	if format == "png" {
		e = png.Encode(&out, img)
	} else {
		e = jpeg.Encode(&out, img, &jpeg.Options{Quality: 90})
	}
	if e != nil || out.Len() == 0 || out.Len() > catalogImageLimit {
		return nil, bad("Imagem processada acima de 2 MiB; reduza as dimensões.")
	}
	return out.Bytes(), nil
}
func planCatalogMutation(op string, in catalogMutationInput) (catalogMutationPlan, error) {
	if in.Transport == "" {
		in.Transport = "modern"
	}
	p := catalogMutationPlan{operation: op, input: in}
	if in.Transport != "modern" && in.Transport != "legacy" {
		return p, bad("Transporte de catálogo inválido.")
	}
	var e error
	if !in.Confirm || !catalogRequestIDPattern.MatchString(in.RequestID) {
		return p, bad("Confirme a operação e forneça requestId único.")
	}
	p.owner, e = catalogOwner(in.ExpectedOwnerJID)
	if e != nil || p.owner.IsEmpty() || !strings.Contains(in.ExpectedOwnerJID, "@") {
		return p, bad("Confirme o JID da própria conta WhatsApp conectada.")
	}
	if op != "productCreate" && op != "productUpdate" && op != "productDelete" {
		return p, ErrUnsupported
	}
	if op == "productCreate" && in.ProductID != "" || op != "productCreate" && (in.ProductID == "" || !catalogTextValid(in.ProductID, 256) || strings.TrimSpace(in.ProductID) != in.ProductID || strings.ContainsAny(in.ProductID, "\r\n\t ")) {
		return p, bad("ID de produto inválido para esta operação.")
	}
	hasFields := in.Name != nil || in.Description != nil || in.RetailerID != nil || in.PriceAmount1000 != nil || in.Currency != nil || in.IsHidden != nil || in.OriginCountryCode != nil || in.CountryExempt || in.Images != nil
	if op == "productDelete" && hasFields {
		return p, bad("Exclusão aceita somente ID do produto e confirmação.")
	}
	if op == "productUpdate" && !hasFields {
		return p, bad("Informe pelo menos uma alteração.")
	}
	if op == "productCreate" && (in.Name == nil || strings.TrimSpace(*in.Name) == "" || len(in.Images) == 0) {
		return p, bad("Novo produto exige nome e pelo menos uma imagem.")
	}
	for _, f := range []struct {
		v        *string
		max      int
		nonempty bool
	}{{in.Name, 256, true}, {in.Description, 4096, false}, {in.RetailerID, 256, false}} {
		if f.v != nil && (!catalogTextValid(*f.v, f.max) || f.nonempty && strings.TrimSpace(*f.v) == "") {
			return p, bad("Nome, descrição ou SKU inválido.")
		}
	}
	if (in.PriceAmount1000 == nil) != (in.Currency == nil) || in.PriceAmount1000 != nil && (!catalogPrice1000.MatchString(*in.PriceAmount1000) || !catalogCurrency.MatchString(*in.Currency)) {
		return p, bad("Informe preço inteiro em milésimos da moeda e código ISO de três letras juntos.")
	}
	if in.OriginCountryCode != nil && (!catalogCountry.MatchString(*in.OriginCountryCode) || in.CountryExempt) || (op == "productDelete" || op == "productUpdate" && in.Transport == "legacy") && (in.OriginCountryCode != nil || in.CountryExempt) {
		return p, bad("Origem do produto inválida para este transporte.")
	}
	if in.Transport == "modern" && op == "productUpdate" {
		if in.OriginCountryCode == nil && !in.CountryExempt {
			return p, bad("Edição moderna requer confirmação do país de origem ou da isenção; o WhatsApp não informa esse campo na consulta.")
		}
		if in.Description != nil && *in.Description == "" || in.RetailerID != nil && *in.RetailerID == "" {
			return p, bad("A exclusão de descrição ou SKU pelo protocolo moderno não está comprovada.")
		}
	}
	if in.Images != nil && (len(in.Images) < 1 || len(in.Images) > catalogImageCount) {
		return p, bad("Informe de 1 a 5 imagens; omita o campo para preservar imagens existentes.")
	}
	total := 0
	hashes := make([]string, 0, len(in.Images))
	for _, item := range in.Images {
		data, e := validatedCatalogImage(item)
		if e != nil {
			return p, e
		}
		total += len(data)
		if total > catalogImageTotal {
			return p, bad("Imagens excedem 8 MiB no total.")
		}
		h := sha256.Sum256(data)
		hashes = append(hashes, fmt.Sprintf("%x", h))
		p.images = append(p.images, data)
	}
	p.input.Images = nil
	p.input.ExpectedOwnerJID = p.owner.String()
	p.input.RequestID = ""
	p.input.Confirm = true
	raw, e := json.Marshal(struct {
		Operation string
		Input     catalogMutationInput
		Images    []string
	}{op, p.input, hashes})
	if e != nil {
		return p, bad("Dados de catálogo inválidos.")
	}
	p.fingerprint = digest(string(raw))
	p.input.RequestID = in.RequestID
	return p, nil
}
func catalogMutationIQ(p catalogMutationPlan, urls []string) whatsmeow.DangerousInfoQuery {
	fields := []waBinary.Node{}
	attrs := waBinary.Attrs{}
	if p.input.ProductID != "" {
		fields = append(fields, catalogValue("id", p.input.ProductID))
	}
	if p.operation != "productDelete" {
		for _, f := range []struct {
			tag string
			v   *string
		}{{"name", p.input.Name}, {"description", p.input.Description}, {"retailer_id", p.input.RetailerID}} {
			if f.v != nil {
				fields = append(fields, catalogValue(f.tag, *f.v))
			}
		}
		if len(urls) > 0 {
			imgs := make([]waBinary.Node, 0, len(urls))
			for _, u := range urls {
				imgs = append(imgs, waBinary.Node{Tag: "image", Content: []waBinary.Node{catalogValue("url", u)}})
			}
			fields = append(fields, waBinary.Node{Tag: "media", Content: imgs})
		}
		if p.input.PriceAmount1000 != nil {
			fields = append(fields, catalogValue("price", *p.input.PriceAmount1000), catalogValue("currency", *p.input.Currency))
		}
		if p.input.OriginCountryCode != nil {
			fields = append(fields, waBinary.Node{Tag: "compliance_info", Content: []waBinary.Node{catalogValue("country_code_origin", *p.input.OriginCountryCode)}})
		} else if p.input.CountryExempt {
			attrs["compliance_category"] = "COUNTRY_ORIGIN_EXEMPT"
		}
		if p.input.IsHidden != nil {
			attrs["is_hidden"] = strconv.FormatBool(*p.input.IsHidden)
		} else if p.operation == "productCreate" {
			attrs["is_hidden"] = "false"
		}
	}
	tag := map[string]string{"productCreate": "product_catalog_add", "productUpdate": "product_catalog_edit", "productDelete": "product_catalog_delete"}[p.operation]
	children := []waBinary.Node{{Tag: "product", Attrs: attrs, Content: fields}}
	if p.operation != "productDelete" {
		children = append(children, catalogValue("width", "100"), catalogValue("height", "100"))
	}
	return whatsmeow.DangerousInfoQuery{Namespace: "w:biz:catalog", Type: "set", To: types.ServerJID, Timeout: catalogTimeout, NoRetry: true, Content: []waBinary.Node{{Tag: tag, Attrs: waBinary.Attrs{"v": "1"}, Content: children}}}
}
func catalogMutationUnknown(code int) error {
	return &ResponseError{code, "O WhatsApp não confirmou o resultado da publicação/alteração. Não repita a operação: consulte o catálogo antes de decidir."}
}
func catalogMutationRefusal(code int) error {
	return &ResponseError{502, fmt.Sprintf("WhatsApp recusou a operação de catálogo (IQ %d). A publicação não foi confirmada; protocolo experimental sujeito à conta.", code)}
}
func runCatalogMutation(ctx context.Context, p catalogMutationPlan, send catalogIQ, upload catalogImageUpload) (Object, string, error) {
	urls := make([]string, 0, len(p.images))
	for _, img := range p.images {
		if upload == nil {
			return nil, "not_submitted", ErrUnsupported
		}
		u, e := upload(ctx, img)
		if e != nil {
			return nil, "not_submitted", e
		}
		if !catalogImageURL(u) {
			return nil, "not_submitted", &ResponseError{502, "WhatsApp não confirmou a imagem; nenhuma alteração de produto foi enviada."}
		}
		urls = append(urls, u)
	}
	resp, e := send(ctx, catalogMutationIQ(p, urls))
	if e != nil {
		var iq *whatsmeow.IQError
		if errors.As(e, &iq) && iq.Code >= 400 && iq.Code < 500 {
			return nil, "rejected", catalogMutationRefusal(iq.Code)
		}
		if errors.Is(e, whatsmeow.ErrIQTimedOut) || errors.Is(e, context.DeadlineExceeded) {
			return nil, "unknown", catalogMutationUnknown(504)
		}
		return nil, "unknown", catalogMutationUnknown(502)
	}
	tag := map[string]string{"productCreate": "product_catalog_add", "productUpdate": "product_catalog_edit", "productDelete": "product_catalog_delete"}[p.operation]
	// Do not use the read root helper: a delete acknowledgement legitimately has no child nodes.
	if resp == nil || resp.Tag != "iq" || resp.Attrs["type"] != "result" {
		return nil, "unknown", catalogMutationUnknown(502)
	}
	if node, ok := resp.GetOptionalChildByTag("error"); ok {
		code, _ := strconv.Atoi(fmt.Sprint(node.Attrs["code"]))
		if code >= 400 && code < 500 {
			return nil, "rejected", catalogMutationRefusal(code)
		}
		return nil, "unknown", catalogMutationUnknown(502)
	}
	roots := resp.GetChildrenByTag(tag)
	if len(roots) != 1 {
		return nil, "unknown", catalogMutationUnknown(502)
	}
	root := roots[0]
	out := Object{"mutationState": "confirmed", "operation": p.operation, "requestId": p.input.RequestID, "provider": "WHATSAPP-WHATSMEOW", "transport": catalogTransport, "capability": catalogConditional, "wuid": p.owner.String()}
	if p.operation == "productDelete" {
		count, ok := root.Attrs["deleted_count"]
		if !ok {
			return nil, "unknown", catalogMutationUnknown(502)
		}
		n, e := strconv.Atoi(fmt.Sprint(count))
		if e != nil || n < 0 || n > 1 {
			return nil, "unknown", catalogMutationUnknown(502)
		}
		if n == 0 {
			return nil, "rejected", &ResponseError{409, "WhatsApp confirmou que nenhum produto foi excluído."}
		}
		out["deleted"] = n
		out["productId"] = p.input.ProductID
		return out, "confirmed", nil
	}
	products := root.GetChildrenByTag("product")
	if len(products) != 1 {
		return nil, "unknown", catalogMutationUnknown(502)
	}
	product, e := catalogProduct(products[0])
	if e != nil || p.operation == "productUpdate" && str(product, "id") != p.input.ProductID {
		return nil, "unknown", catalogMutationUnknown(502)
	}
	// Confirm only fields provided by the caller. Provider may return review/visibility
	// states independently; acknowledgement is not proof of public visibility.
	for _, f := range []struct {
		key string
		v   *string
	}{{"name", p.input.Name}, {"description", p.input.Description}, {"retailerId", p.input.RetailerID}, {"priceRaw", p.input.PriceAmount1000}, {"currency", p.input.Currency}} {
		if f.v != nil && str(product, f.key) != *f.v {
			return nil, "unknown", catalogMutationUnknown(502)
		}
	}
	if p.input.IsHidden != nil {
		if v, ok := product["isHidden"].(bool); !ok || v != *p.input.IsHidden {
			return nil, "unknown", catalogMutationUnknown(502)
		}
	}
	if len(urls) > 0 {
		if images, ok := product["imageUrls"].(Object); !ok || len(images) == 0 {
			return nil, "unknown", catalogMutationUnknown(502)
		}
	}
	out["product"] = product
	out["productId"] = str(product, "id")
	return out, "confirmed", nil
}
func catalogImageURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && u.Fragment == "" && (u.Hostname() == "mmg.whatsapp.net" || strings.HasSuffix(u.Hostname(), ".whatsapp.net")) && len(raw) <= 4096
}
func catalogMediaHost(host string) bool {
	h := strings.ToLower(host)
	return h == "mmg.whatsapp.net" || strings.HasSuffix(h, ".whatsapp.net") && !strings.ContainsAny(h, ":/@\\ \t\r\n")
}
func catalogMediaPath(raw string) (string, error) {
	if len(raw) > 4096 || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "\\\r\n\t") {
		return "", &ResponseError{502, "WhatsApp retornou destino de imagem inválido."}
	}
	u, e := url.Parse(raw)
	if e != nil || u.IsAbs() || u.Host != "" || u.Fragment != "" || strings.Contains(u.Path, "..") || !strings.HasPrefix(u.Path, "/") {
		return "", &ResponseError{502, "WhatsApp retornou destino de imagem inválido."}
	}
	u.Scheme = "https"
	u.Host = "mmg.whatsapp.net"
	return u.String(), nil
}
func catalogMediaHTTP(proxyAddr string, configured bool) (*http.Client, func(), error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if configured {
		tr.Proxy = nil
		if proxyAddr != "" {
			u, e := url.Parse(proxyAddr)
			if e != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5") {
				return nil, nil, bad("Proxy configurado inválido para imagens de catálogo.")
			}
			tr.Proxy = http.ProxyURL(u)
		}
	}
	return &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, tr.CloseIdleConnections, nil
}
func sendCatalogImage(ctx context.Context, client *http.Client, host, auth string, data []byte) (string, error) {
	if client == nil || !catalogMediaHost(host) || auth == "" || len(auth) > 4096 || len(data) == 0 || len(data) > catalogImageLimit {
		return "", &ResponseError{502, "Conexão de mídia do WhatsApp não comprovada."}
	}
	hash := sha256.Sum256(data)
	token := base64.RawURLEncoding.EncodeToString(hash[:])
	query := url.Values{"auth": {auth}, "token": {token}}
	u := url.URL{Scheme: "https", Host: host, Path: "/product/image/" + token, RawQuery: query.Encode()}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(data))
	if e != nil {
		return "", &ResponseError{502, "Solicitação de imagem do WhatsApp inválida."}
	}
	req.GetBody = nil // never replay the native media POST
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Origin", "https://web.whatsapp.com")
	req.Header.Set("Referer", "https://web.whatsapp.com/")
	response, e := client.Do(req)
	if e != nil {
		return "", &ResponseError{502, "WhatsApp não confirmou o envio da imagem; nenhuma alteração de produto foi enviada."}
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return "", &ResponseError{502, "WhatsApp recusou a imagem; nenhuma alteração de produto foi enviada."}
	}
	raw, e := io.ReadAll(io.LimitReader(response.Body, 64*1024+1))
	var result struct {
		DirectPath string `json:"direct_path"`
	}
	if e != nil || len(raw) > 64*1024 || json.Unmarshal(raw, &result) != nil || result.DirectPath == "" {
		return "", &ResponseError{502, "WhatsApp não confirmou o destino da imagem."}
	}
	return catalogMediaPath(result.DirectPath)
}
func (w *WA) WriteBusinessCatalog(ctx context.Context, p catalogMutationPlan) (Object, string, error) {
	if !w.op.TryLock() {
		return nil, "not_submitted", conflict("Instância ocupada; nenhuma operação de catálogo foi enviada.")
	}
	defer w.op.Unlock()
	w.mu.RLock()
	c := w.client
	gen := w.generation
	w.mu.RUnlock()
	if c == nil || c.Store.ID == nil || c.Store.ID.ToNonAD() != p.owner || w.State() != "open" {
		return nil, "not_submitted", ErrDisconnected
	}
	ctx, cancel := context.WithTimeout(ctx, catalogMutationBudget)
	defer cancel()
	stop := context.AfterFunc(w.ctx, cancel)
	defer stop()
	current := func() bool {
		w.mu.RLock()
		defer w.mu.RUnlock()
		return !w.closed && w.state == "open" && w.client == c && w.generation == gen && c.Store.ID != nil && c.Store.ID.ToNonAD() == p.owner && c.IsLoggedIn() && c.IsConnected()
	}
	if !current() {
		return nil, "not_submitted", ErrDisconnected
	}
	var upload catalogImageUpload
	if len(p.images) > 0 {
		client, closeIdle, e := catalogMediaHTTP(w.catalogAppliedProxy, w.catalogAppliedProxyConfigured)
		if e != nil {
			return nil, "not_submitted", e
		}
		defer closeIdle()
		// The SDK obtains the native media_conn auth under this authenticated socket.
		// Never use the pending proxy, arbitrary URL, external login or a raw SDK error.
		media, e := c.DangerousInternals().QueryMediaConn(ctx)
		if e != nil || media == nil || media.Auth == "" || !current() {
			return nil, "not_submitted", &ResponseError{502, "Conexão de mídia do WhatsApp não confirmada; produto não enviado."}
		}
		host := ""
		for _, h := range media.Hosts {
			if catalogMediaHost(h.Hostname) {
				host = h.Hostname
				break
			}
		}
		if host == "" {
			return nil, "not_submitted", &ResponseError{502, "WhatsApp não forneceu destino de mídia permitido."}
		}
		upload = func(ctx context.Context, data []byte) (string, error) {
			if !current() {
				return "", ErrDisconnected
			}
			u, e := sendCatalogImage(ctx, client, host, media.Auth, data)
			if !current() {
				return "", ErrDisconnected
			}
			return u, e
		}
	}
	send := func(ctx context.Context, q whatsmeow.DangerousInfoQuery) (*waBinary.Node, error) {
		if !current() {
			return nil, ErrDisconnected
		}
		resp, e := c.DangerousInternals().SendIQ(ctx, q)
		if !current() {
			return nil, ErrDisconnected
		}
		return resp, e
	}
	if p.input.Transport == "legacy" {
		return runCatalogMutation(ctx, p, send, upload)
	}
	return runModernCatalogMutation(ctx, p, c, upload, func(ctx context.Context, id string) (whatsmeow.CatalogOwnerProductInfo, error) {
		return findModernCatalogProduct(ctx, c, id, current)
	}, current)
}

// Existing manager_settings storage is used for a bounded, durable mutation
// admission journal. No images, price/name/credentials or raw payload stored.
// A crash after submission leaves pending (unknown); never replay an IQ.
type catalogMutationRecord struct {
	Fingerprint string `json:"fingerprint"`
	OwnerDigest string `json:"ownerDigest"`
	State       string `json:"state"`
	Operation   string `json:"operation"`
	ProductID   string `json:"productId,omitempty"`
	Deleted     int    `json:"deleted,omitempty"`
	StartedAt   string `json:"startedAt"`
	FinishedAt  string `json:"finishedAt,omitempty"`
}

func catalogJournalPrefix(instanceID string) string {
	return "catalog-write:" + digest(instanceID) + ":"
}
func catalogJournalKey(instanceID, requestID string) string {
	return catalogJournalPrefix(instanceID) + digest(requestID)
}
func (s *Store) catalogMutationStatus(id, requestID string) (catalogMutationRecord, error) {
	var row catalogMutationRecord
	var raw string
	e := s.db.QueryRow("SELECT body FROM manager_settings WHERE key=?", catalogJournalKey(id, requestID)).Scan(&raw)
	if e != nil {
		return row, e
	}
	e = json.Unmarshal([]byte(raw), &row)
	if e != nil || row.Fingerprint == "" || row.OwnerDigest == "" || row.State == "" {
		return row, errors.New("catalog journal unavailable")
	}
	return row, nil
}
func (s *Store) claimCatalogMutation(id string, p catalogMutationPlan) (catalogMutationRecord, bool, error) {
	prior, e := s.catalogMutationStatus(id, p.input.RequestID)
	if e == nil {
		if prior.Fingerprint != p.fingerprint {
			return prior, false, conflict("requestId já utilizado para outra operação de catálogo.")
		}
		return prior, false, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return prior, false, &ResponseError{503, "Registro de publicação indisponível; operação não enviada."}
	}
	var count int
	if e = s.db.QueryRow("SELECT COUNT(*) FROM manager_settings WHERE key LIKE ?", catalogJournalPrefix(id)+"%").Scan(&count); e != nil || count >= catalogMutationLedgerLimit {
		return prior, false, &ResponseError{429, "Limite do registro de publicações atingido; procure o administrador. Operação não enviada."}
	}
	row := catalogMutationRecord{Fingerprint: p.fingerprint, OwnerDigest: digest(p.owner.String()), State: "pending", Operation: p.operation, StartedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	raw, _ := json.Marshal(row)
	result, e := s.db.Exec("INSERT INTO manager_settings(key,version,body) SELECT ?,?,? WHERE EXISTS (SELECT 1 FROM instances WHERE id=?)", catalogJournalKey(id, p.input.RequestID), 1, string(raw), id)
	if e == nil {
		if n, check := result.RowsAffected(); check != nil || n != 1 {
			return row, false, conflict("Instância mudou; publicação não enviada.")
		}
	}
	if e != nil {
		prior, e = s.catalogMutationStatus(id, p.input.RequestID)
		if e == nil && prior.Fingerprint == p.fingerprint {
			return prior, false, nil
		}
		return prior, false, conflict("Não foi possível reservar a publicação; nenhuma nova operação foi enviada.")
	}
	return row, true, nil
}
func (s *Store) finishCatalogMutation(id, requestID string, row catalogMutationRecord) error {
	row.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	raw, _ := json.Marshal(row)
	r, e := s.db.Exec("UPDATE manager_settings SET body=?,version=2 WHERE key=? AND version=1", string(raw), catalogJournalKey(id, requestID))
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil || n != 1 {
		return errors.New("catalog journal changed")
	}
	return nil
}
func catalogJournalResult(row catalogMutationRecord, requestID string, replayed bool) Object {
	return Object{"requestId": requestID, "operation": row.Operation, "mutationState": row.State, "productId": row.ProductID, "deleted": row.Deleted, "replayed": replayed, "source": "local-mutation-journal"}
}
func (s *Server) businessCatalogMutation(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if i.Integration != "WHATSAPP-WHATSMEOW" {
		writeError(w, ErrUnsupported)
		return
	}
	op := r.PathValue("catalogOp")
	if op == "mutationStatus" && r.Method == "GET" {
		id := r.URL.Query().Get("requestId")
		if !catalogRequestIDPattern.MatchString(id) {
			writeError(w, bad("requestId inválido."))
			return
		}
		row, e := s.store.catalogMutationStatus(i.ID, id)
		if e != nil {
			if errors.Is(e, sql.ErrNoRows) {
				writeError(w, &ResponseError{404, "Operação não encontrada nesta instância."})
			} else {
				writeError(w, &ResponseError{503, "Registro de publicação indisponível."})
			}
			return
		}
		expected, identityErr := catalogOwner(r.URL.Query().Get("expectedOwnerJid"))
		if identityErr != nil || expected.IsEmpty() || digest(expected.String()) != row.OwnerDigest {
			writeError(w, unauthorized())
			return
		}
		s.mu.Lock()
		active := s.engines[i.ID]
		s.mu.Unlock()
		if active != nil && active.State() == "open" {
			raw, _ := active.Identity()
			current, err := catalogOwner(raw)
			if err != nil || current != expected {
				writeError(w, unauthorized())
				return
			}
		}
		write(w, 200, catalogJournalResult(row, id, false))
		return
	}
	if r.Method != "POST" {
		writeError(w, ErrUnsupported)
		return
	}
	var in catalogMutationInput
	r.Body = http.MaxBytesReader(w, r.Body, catalogMutationBodyLimit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
		writeError(w, bad("Dados da operação de catálogo inválidos."))
		return
	}
	plan, e := planCatalogMutation(op, in)
	if e != nil {
		writeError(w, e)
		return
	}
	engine, e := s.engine(i)
	if e != nil {
		writeError(w, e)
		return
	}
	writer, ok := engine.(catalogMutationEngine)
	if !ok {
		writeError(w, ErrUnsupported)
		return
	}
	owner, _ := engine.Identity()
	jid, e := catalogOwner(owner)
	if e != nil || jid.IsEmpty() || jid != plan.owner || engine.State() != "open" {
		writeError(w, conflict("Conta própria conectada diverge da confirmação; nenhuma operação enviada."))
		return
	}
	row, claimed, e := s.store.claimCatalogMutation(i.ID, plan)
	if e != nil {
		writeError(w, e)
		return
	}
	if !claimed {
		if row.State == "confirmed" {
			write(w, 200, catalogJournalResult(row, in.RequestID, true))
		} else {
			writeError(w, conflict("requestId já reservado; consulte a situação e o catálogo antes de repetir."))
		}
		return
	}
	out, state, e := writer.WriteBusinessCatalog(r.Context(), plan)
	if state != "confirmed" && state != "unknown" && state != "rejected" && state != "not_submitted" {
		state = "unknown"
	}
	if e != nil && state == "confirmed" {
		state = "unknown"
	}
	row.State = state
	if state == "confirmed" {
		row.ProductID = str(out, "productId")
		row.Deleted = intv(out, "deleted")
	}
	if err := s.store.finishCatalogMutation(i.ID, in.RequestID, row); err != nil {
		writeError(w, &ResponseError{502, "Registro local não pôde confirmar a operação. Não repita; consulte o catálogo."})
		return
	}
	if e != nil {
		writeError(w, e)
		return
	}
	if state != "confirmed" || out == nil {
		writeError(w, catalogMutationUnknown(502))
		return
	}
	write(w, 200, out)
}
