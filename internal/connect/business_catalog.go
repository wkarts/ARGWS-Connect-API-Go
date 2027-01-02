package connect

// Native, read-only commerce compatibility with the Connect API Node Zapo
// catalog plugin (w:biz:catalog). This is not Meta Cloud or a local catalog.
// WhatsApp can retire this IQ for particular accounts; a timeout, rejection,
// or incomplete response must never be represented as a successful empty list.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

const catalogTransport = "whatsmeow-w:biz:catalog"
const catalogConditional = "experimental"
const catalogTimeout = 15 * time.Second
const catalogBudget = 60 * time.Second
const catalogResultBudget = 4 * 1024 * 1024

var catalogUser = regexp.MustCompile(`^[0-9]{1,32}(?::[0-9]{1,5})?@(s\.whatsapp\.net|lid)$`)
var catalogPrice = regexp.MustCompile(`^-?(0|[1-9][0-9]{0,29})(\.[0-9]{1,20})?$`)

type catalogInput struct {
	Number    string `json:"number"`
	Transport string `json:"transport,omitempty"`
	Limit     *int   `json:"limit"`
	Cursor    string `json:"cursor"`
	MaxPages  *int   `json:"maxPages"`
}
type catalogPlan struct {
	owner        types.JID
	limit, pages int
	cursor       string
	collections  bool
	transport    string
}
type nativeCatalogEngine interface {
	ReadBusinessCatalog(context.Context, catalogPlan) (Object, error)
}
type catalogIQ func(context.Context, whatsmeow.DangerousInfoQuery) (*waBinary.Node, error)

func catalogOwner(raw string) (types.JID, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return types.EmptyJID, nil
	}
	if phonePattern.MatchString(raw) {
		return types.NewJID(strings.TrimPrefix(raw, "+"), types.DefaultUserServer), nil
	}
	if !catalogUser.MatchString(raw) {
		return types.EmptyJID, bad("Informe um número individual ou JID PN/LID válido para o catálogo.")
	}
	j, e := types.ParseJID(raw)
	if e != nil || j.User == "" || (j.Server != types.DefaultUserServer && j.Server != types.HiddenUserServer) {
		return types.EmptyJID, bad("JID individual inválido para o catálogo.")
	}
	return j.ToNonAD(), nil
}
func planCatalog(in catalogInput, collections bool) (catalogPlan, error) {
	p := catalogPlan{limit: 10, pages: 5, cursor: in.Cursor, collections: collections, transport: in.Transport}
	var e error
	if in.Transport != "" && in.Transport != "modern" && in.Transport != "legacy" {
		return p, bad("Transporte de catálogo inválido.")
	}
	if collections && in.Transport == "modern" {
		return p, bad("Coleções usam somente consulta IQ legada nesta versão.")
	}
	p.owner, e = catalogOwner(in.Number)
	if e != nil {
		return p, e
	}
	if collections {
		p.limit = 20
		p.pages = 1
		if in.Cursor != "" || in.MaxPages != nil {
			return p, bad("Coleções não suportam cursor ou maxPages nesta versão.")
		}
	}
	if in.Limit != nil {
		p.limit = *in.Limit
	}
	if in.Cursor != "" {
		p.pages = 1
	}
	if in.MaxPages != nil {
		p.pages = *in.MaxPages
	}
	if p.limit < 1 || p.limit > 100 || p.pages < 1 || p.pages > 20 {
		return p, bad("Limites do catálogo: limit 1..100, maxPages 1..20.")
	}
	if !catalogTextValid(in.Cursor, 4096) || strings.ContainsAny(in.Cursor, "\r\n\t") {
		return p, bad("Cursor do catálogo inválido.")
	}
	return p, nil
}
func catalogTextValid(v string, max int) bool {
	if !utf8.ValidString(v) || len(v) > max {
		return false
	}
	for _, c := range v {
		if c == 0 || c < 32 && c != '\n' && c != '\r' && c != '\t' || c == 127 {
			return false
		}
	}
	return true
}
func catalogUnavailable(code int) error {
	switch code {
	case 429:
		return &ResponseError{429, "WhatsApp limitou as consultas de catálogo. Aguarde antes de consultar novamente."}
	case 400, 401, 403, 404, 405, 406, 410, 419, 423, 500, 503, 530:
		return &ResponseError{502, fmt.Sprintf("WhatsApp recusou a consulta de catálogo (IQ %d). O protocolo experimental pode não estar disponível para esta conta; consulte o catálogo no aplicativo WhatsApp Business.", code)}
	default:
		return &ResponseError{502, "WhatsApp não confirmou a consulta de catálogo. O protocolo experimental pode não estar disponível para esta conta."}
	}
}
func catalogError(e error) error {
	if e == nil {
		return nil
	}
	if errors.Is(e, context.DeadlineExceeded) || errors.Is(e, whatsmeow.ErrIQTimedOut) {
		return &ResponseError{504, "WhatsApp não respondeu à consulta de catálogo no prazo. O protocolo experimental pode não estar disponível para esta conta. Nenhum resultado confirmado."}
	}
	if errors.Is(e, context.Canceled) || errors.Is(e, ErrDisconnected) || errors.Is(e, whatsmeow.ErrNotConnected) || errors.Is(e, whatsmeow.ErrIQDisconnected) {
		return ErrDisconnected
	}
	var iq *whatsmeow.IQError
	if errors.As(e, &iq) {
		return catalogUnavailable(iq.Code)
	}
	return catalogUnavailable(0)
}
func catalogMalformed() error {
	return &ResponseError{502, "Resposta de catálogo do WhatsApp incompleta ou inválida; nenhum resultado confirmado."}
}
func catalogTag(node waBinary.Node, tag string, max int) (string, bool, error) {
	c, ok := node.GetOptionalChildByTag(tag)
	if !ok {
		return "", false, nil
	}
	var v string
	switch x := c.Content.(type) {
	case []byte:
		v = string(x)
	case string:
		v = x
	default:
		return "", false, catalogMalformed()
	}
	if !catalogTextValid(v, max) {
		return "", false, catalogMalformed()
	}
	return v, true, nil
}
func catalogValue(tag, value string) waBinary.Node {
	return waBinary.Node{Tag: tag, Content: []byte(value)}
}
func catalogRequest(p catalogPlan, owner types.JID, cursor string) whatsmeow.DangerousInfoQuery {
	n := strconv.Itoa(p.limit)
	q := whatsmeow.DangerousInfoQuery{Namespace: "w:biz:catalog", Type: "get", To: types.ServerJID, Timeout: catalogTimeout, NoRetry: true}
	if p.collections {
		q.SMaxID = "35"
		q.Content = []waBinary.Node{{Tag: "collections", Attrs: waBinary.Attrs{"biz_jid": owner.String()}, Content: []waBinary.Node{catalogValue("collection_limit", n), catalogValue("item_limit", n), catalogValue("width", "100"), catalogValue("height", "100")}}}
	} else {
		values := []waBinary.Node{catalogValue("limit", n), catalogValue("width", "100"), catalogValue("height", "100")}
		if cursor != "" {
			values = append(values, catalogValue("after", cursor))
		}
		q.Content = []waBinary.Node{{Tag: "product_catalog", Attrs: waBinary.Attrs{"jid": owner.String(), "allow_shop_source": "true"}, Content: values}}
	}
	return q
}
func catalogRoot(resp *waBinary.Node, tag string) (waBinary.Node, error) {
	if resp == nil || resp.Tag != "iq" {
		return waBinary.Node{}, catalogMalformed()
	}
	if e, ok := resp.GetOptionalChildByTag("error"); ok {
		code, _ := strconv.Atoi(fmt.Sprint(e.Attrs["code"]))
		return waBinary.Node{}, catalogUnavailable(code)
	}
	if resp.Attrs["type"] != "result" {
		return waBinary.Node{}, catalogMalformed()
	}
	nodes := resp.GetChildrenByTag(tag)
	if len(nodes) != 1 {
		return waBinary.Node{}, catalogMalformed()
	}
	n := nodes[0]
	if n.Content != nil {
		children, ok := n.Content.([]waBinary.Node)
		if !ok {
			return waBinary.Node{}, catalogMalformed()
		}
		known := false
		dataTag := "product"
		if tag == "collections" {
			dataTag = "collection"
		}
		for _, item := range children {
			if item.Tag == dataTag || item.Tag == "paging" {
				known = true
			}
		}
		if len(children) > 0 && !known {
			return waBinary.Node{}, catalogMalformed()
		}
	}
	return n, nil
}
func catalogHTTPS(raw string) string {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return ""
	}
	return raw
}
func catalogProduct(n waBinary.Node) (Object, error) {
	out := Object{}
	for _, f := range []struct {
		tag, key string
		max      int
		required bool
	}{
		{"id", "id", 256, true}, {"name", "name", 1024, true}, {"description", "description", 8192, false}, {"retailer_id", "retailerId", 1024, false}, {"url", "url", 4096, false}, {"currency", "currency", 16, false}, {"availability", "availability", 128, false},
	} {
		v, ok, e := catalogTag(n, f.tag, f.max)
		if e != nil || f.required && (!ok || strings.TrimSpace(v) == "") {
			return nil, catalogMalformed()
		}
		if ok {
			if f.key == "url" {
				v = catalogHTTPS(v)
				if v == "" {
					continue
				}
			}
			out[f.key] = v
		}
	}
	if raw, ok, e := catalogTag(n, "price", 64); e != nil {
		return nil, e
	} else if ok {
		if !catalogPrice.MatchString(raw) {
			return nil, catalogMalformed()
		}
		out["price"] = json.Number(raw)
		out["priceRaw"] = raw
	}
	if h, ok := n.Attrs["is_hidden"]; ok {
		switch fmt.Sprint(h) {
		case "true", "TRUE", "ISHIDDEN_TRUE":
			out["isHidden"] = true
		case "false", "FALSE", "ISHIDDEN_FALSE":
			out["isHidden"] = false
		}
	}
	if media, ok := n.GetOptionalChildByTag("media", "image"); ok {
		images := Object{}
		for _, f := range []struct{ tag, key string }{{"request_image_url", "requested"}, {"original_image_url", "original"}} {
			v, ok, e := catalogTag(media, f.tag, 4096)
			if e != nil {
				return nil, e
			}
			if ok && catalogHTTPS(v) != "" {
				images[f.key] = v
			}
		}
		if len(images) > 0 {
			out["imageUrls"] = images
		}
	}
	if status, ok := n.GetOptionalChildByTag("status_info"); ok {
		v, present, e := catalogTag(status, "status", 128)
		if e != nil {
			return nil, e
		}
		if present {
			out["reviewStatus"] = Object{"whatsapp": v}
		}
	}
	return out, nil
}
func catalogProducts(n waBinary.Node, limit int) ([]Object, error) {
	raw := n.GetChildrenByTag("product")
	if len(raw) > limit {
		return nil, catalogMalformed()
	}
	out := make([]Object, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		p, e := catalogProduct(item)
		if e != nil {
			return nil, e
		}
		id := str(p, "id")
		if seen[id] {
			return nil, catalogMalformed()
		}
		seen[id] = true
		out = append(out, p)
	}
	return out, nil
}
func readNativeCatalog(ctx context.Context, p catalogPlan, owner types.JID, send catalogIQ) (Object, error) {
	if owner.IsEmpty() || send == nil {
		return nil, ErrDisconnected
	}
	used := 0
	bounded := func(v Object) error {
		raw, e := json.Marshal(v)
		if e != nil {
			return catalogMalformed()
		}
		used += len(raw)
		if used > catalogResultBudget {
			return &ResponseError{502, "Resposta de catálogo acima do limite seguro; consulte com limite menor."}
		}
		return nil
	}
	out := Object{"wuid": owner.String(), "provider": "WHATSAPP-WHATSMEOW", "transport": catalogTransport, "capability": catalogConditional, "pageSize": p.limit, "isBusiness": nil, "numberExists": nil}
	if p.collections {
		resp, e := send(ctx, catalogRequest(p, owner, ""))
		if e != nil {
			return nil, catalogError(e)
		}
		root, e := catalogRoot(resp, "collections")
		if e != nil {
			return nil, e
		}
		nodes := root.GetChildrenByTag("collection")
		if len(nodes) > p.limit {
			return nil, catalogMalformed()
		}
		items := make([]Object, 0, len(nodes))
		seen := map[string]bool{}
		for _, n := range nodes {
			id, ok, e := catalogTag(n, "id", 256)
			if e != nil || !ok || id == "" || seen[id] {
				return nil, catalogMalformed()
			}
			seen[id] = true
			name, ok, e := catalogTag(n, "name", 1024)
			if e != nil || !ok || name == "" {
				return nil, catalogMalformed()
			}
			products, e := catalogProducts(n, p.limit)
			if e != nil {
				return nil, e
			}
			item := Object{"id": id, "name": name, "products": products}
			if st, ok := n.GetOptionalChildByTag("status_info"); ok {
				status := Object{}
				v, present, e := catalogTag(st, "status", 128)
				if e != nil {
					return nil, e
				}
				if present {
					status["status"] = v
				}
				v, present, e = catalogTag(st, "can_appeal", 16)
				if e != nil {
					return nil, e
				}
				if present && (v == "true" || v == "false") {
					status["canAppeal"] = v == "true"
				}
				if len(status) > 0 {
					item["status"] = status
				}
			}
			if e := bounded(item); e != nil {
				return nil, e
			}
			items = append(items, item)
		}
		out["collections"] = items
		out["collectionsLength"] = len(items)
		if len(items) > 0 {
			out["isBusiness"] = true
			out["numberExists"] = true
		}
		return out, nil
	}
	items := make([]Object, 0)
	seenID := map[string]bool{}
	seenCursor := map[string]bool{}
	cursor := p.cursor
	if cursor != "" {
		seenCursor[cursor] = true
	}
	for page := 0; page < p.pages; page++ {
		resp, e := send(ctx, catalogRequest(p, owner, cursor))
		if e != nil {
			return nil, catalogError(e)
		}
		root, e := catalogRoot(resp, "product_catalog")
		if e != nil {
			return nil, e
		}
		products, e := catalogProducts(root, p.limit)
		if e != nil {
			return nil, e
		}
		for _, v := range products {
			id := str(v, "id")
			if seenID[id] {
				return nil, catalogMalformed()
			}
			seenID[id] = true
			if e := bounded(v); e != nil {
				return nil, e
			}
			items = append(items, v)
		}
		cursor = ""
		if paging, ok := root.GetOptionalChildByTag("paging"); ok {
			cursor, _, e = catalogTag(paging, "after", 4096)
			if e != nil {
				return nil, e
			}
		}
		if cursor == "" {
			break
		}
		if seenCursor[cursor] {
			return nil, catalogMalformed()
		}
		seenCursor[cursor] = true
	}
	out["catalog"] = items
	out["catalogLength"] = len(items)
	out["hasMore"] = cursor != ""
	out["nextPageCursor"] = cursor
	if len(items) > 0 {
		out["isBusiness"] = true
		out["numberExists"] = true
	}
	return out, nil
}
func (w *WA) ReadBusinessCatalog(ctx context.Context, p catalogPlan) (Object, error) {
	w.mu.Lock()
	c := w.client
	gen := w.generation
	if w.closed || w.state != "open" || c == nil || c.Store.ID == nil || !c.IsLoggedIn() || !c.IsConnected() {
		w.mu.Unlock()
		return nil, ErrDisconnected
	}
	if w.catalogInFlight >= 4 {
		w.mu.Unlock()
		return nil, &ResponseError{429, "Muitas consultas simultâneas de catálogo nesta instância."}
	}
	own := c.Store.ID.ToNonAD()
	w.catalogInFlight++
	w.mu.Unlock()
	defer func() { w.mu.Lock(); w.catalogInFlight--; w.mu.Unlock() }()
	owner := p.owner
	if owner.IsEmpty() {
		owner = own
	}
	// Ensure a well-formed own identity too; never convert LID into a phone.
	owner, e := catalogOwner(owner.String())
	if e != nil || owner.IsEmpty() {
		return nil, ErrDisconnected
	}
	ctx, cancel := context.WithTimeout(ctx, catalogBudget)
	defer cancel()
	stop := context.AfterFunc(w.ctx, cancel)
	defer stop()
	current := func() bool {
		w.mu.RLock()
		defer w.mu.RUnlock()
		return !w.closed && w.state == "open" && w.client == c && w.generation == gen && c.Store.ID != nil && c.Store.ID.ToNonAD() == own && c.IsLoggedIn() && c.IsConnected()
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
	if !p.collections && (p.transport == "modern" || p.transport == "" && owner == own) {
		if owner != own {
			return nil, bad("Consulta moderna exige a própria conta da instância.")
		}
		return readModernCatalog(ctx, p, own, c, current)
	}
	out, e := readNativeCatalog(ctx, p, owner, send)
	if e != nil {
		return nil, e
	}
	if !current() {
		return nil, ErrDisconnected
	}
	if owner == own {
		out["numberExists"] = true
	}
	return out, nil
}
func (s *Server) businessCatalog(w http.ResponseWriter, r *http.Request) {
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
	if op == "capabilities" && r.Method == "GET" {
		s.mu.Lock()
		active := s.engines[i.ID]
		s.mu.Unlock()
		owner := ""
		if _, ok := active.(catalogMutationEngine); ok && active.State() == "open" {
			if raw, _ := active.Identity(); raw != "" {
				if j, err := catalogOwner(raw); err == nil && !j.IsEmpty() {
					owner = j.String()
				}
			}
		}
		write(w, 200, Object{"status": catalogConditional, "provider": "WHATSAPP-WHATSMEOW", "transport": catalogModernTransport, "readTransports": []string{"modern", "legacy"}, "writeTransports": []string{"modern", "legacy"}, "readCatalog": true, "readCollections": true, "writeCatalog": true, "writeStatus": catalogConditional, "writeOwnerJid": owner, "writeReady": owner != "", "writeCollections": false, "requiresConnectedInstance": true, "reason": "Consulta e publicação nativas experimentais; disponibilidade depende da conta e do protocolo WhatsApp. Não usa Meta Cloud."})
		return
	}
	if r.Method != "POST" || (op != "getCatalog" && op != "getCollections") {
		writeError(w, ErrUnsupported)
		return
	}
	var in catalogInput
	if r.ContentLength != 0 {
		r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
			writeError(w, bad("Parâmetros de catálogo JSON inválidos."))
			return
		}
	}
	p, e := planCatalog(in, op == "getCollections")
	if e != nil {
		writeError(w, e)
		return
	}
	engine, e := s.engine(i)
	if e != nil {
		writeError(w, e)
		return
	}
	reader, ok := engine.(nativeCatalogEngine)
	if !ok {
		writeError(w, ErrUnsupported)
		return
	}
	out, e := reader.ReadBusinessCatalog(r.Context(), p)
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, out)
}
