package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const flowMetadataFields = "id,name,status,categories,validation_errors,json_version,data_api_version,endpoint_uri,health_status"

func flowQuery(src url.Values) (url.Values, error) {
	out := url.Values{"fields": {flowMetadataFields}}
	for _, key := range []string{"after", "before", "limit"} {
		v := src.Get(key)
		if v == "" {
			continue
		}
		if len(v) > 1024 {
			return nil, bad("Flow cursor too long")
		}
		if key == "limit" {
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || n > 100 {
				return nil, bad("Invalid Flow page size")
			}
		}
		out.Set(key, v)
	}
	if v := src.Get("fields"); v != "" {
		for _, field := range strings.Split(v, ",") {
			switch field {
			case "id", "name", "status", "categories", "validation_errors", "json_version", "data_api_version", "endpoint_uri", "health_status", "whatsapp_business_account", "application":
			default:
				return nil, bad("Unsupported Flow field projection")
			}
		}
		out.Set("fields", v)
	}
	return out, nil
}

// WABA ownership is proven via its authenticated list, not a caller-supplied ID
// or the fact that the system token happens to access a different WABA.
func (s *Server) ownsFlow(ctx context.Context, b metaBinding, id string) error {
	if !metaObjectID.MatchString(id) {
		return bad("Invalid Flow ID")
	}
	var after string
	seen := map[string]bool{}
	for page := 0; page < 20; page++ {
		q := url.Values{"fields": {"id"}, "limit": {"100"}}
		if after != "" {
			q.Set("after", after)
		}
		v, e := s.metaJSON(ctx, "GET", "/"+b.BusinessID+"/flows?"+q.Encode(), b.Token, nil)
		if e != nil {
			return e
		}
		for _, item := range objectArray(v["data"]) {
			if str(asObject(item), "id") == id {
				return nil
			}
		}
		paging := asObject(v["paging"])
		if str(paging, "next") == "" {
			break
		}
		next := str(asObject(paging["cursors"]), "after")
		if next == "" || seen[next] || len(next) > 1024 {
			break
		}
		seen[next] = true
		after = next
	}
	return &ResponseError{404, "Flow not verified in configured WABA"}
}
func validFlowJSON(v any) ([]byte, error) {
	var raw []byte
	var e error
	switch x := v.(type) {
	case string:
		raw = []byte(x)
	case map[string]any:
		raw, e = json.Marshal(x)
	default:
		return nil, bad("Flow JSON required")
	}
	if e != nil || len(raw) == 0 || len(raw) > 2<<20 || !json.Valid(raw) {
		return nil, bad("Invalid Flow JSON")
	}
	var x Object
	if e = json.Unmarshal(raw, &x); e != nil || str(x, "version") == "" || len(objectArray(x["screens"])) == 0 {
		return nil, bad("Flow JSON version and screens required")
	}
	return raw, nil
}
func flowDefinition(in Object, create bool) (Object, error) {
	out := Object{}
	for _, key := range []string{"name", "categories", "endpoint_uri"} {
		if v, ok := in[key]; ok {
			out[key] = v
		}
	}
	if name, ok := out["name"]; ok {
		v, ok := name.(string)
		if !ok || strings.TrimSpace(v) == "" || len(v) > 200 {
			return nil, bad("Invalid Flow name")
		}
	}
	if categories, ok := out["categories"]; ok {
		cats := objectArray(categories)
		if len(cats) == 0 || len(cats) > 16 {
			return nil, bad("Invalid Flow categories")
		}
		for _, c := range cats {
			if v, ok := c.(string); !ok || v == "" || len(v) > 64 {
				return nil, bad("Invalid Flow category")
			}
		}
	}
	if ep, ok := out["endpoint_uri"]; ok {
		v, ok := ep.(string)
		if !ok {
			return nil, bad("Invalid Flow endpoint")
		}
		if v != "" {
			u, e := url.Parse(v)
			if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
				return nil, bad("Flow endpoint must be HTTPS")
			}
		}
	}
	if create {
		if str(out, "name") == "" || len(objectArray(out["categories"])) == 0 {
			return nil, bad("Flow name and categories required")
		}
		if id := str(in, "clone_flow_id"); id != "" {
			if !metaObjectID.MatchString(id) {
				return nil, bad("Invalid Flow clone ID")
			}
			out["clone_flow_id"] = id
		}
		if def, ok := in["flow_json"]; ok {
			raw, e := validFlowJSON(def)
			if e != nil {
				return nil, e
			}
			out["flow_json"] = string(raw)
		}
		if v, exists := in["publish"]; exists {
			flag, ok := v.(bool)
			if !ok {
				return nil, bad("Flow publish must be boolean")
			}
			// Keep publication as explicit separate action, no accidental
			// irreversible transition during creation.
			if flag {
				return nil, bad("Create draft then explicitly publish Flow")
			}
		}
	}
	if len(out) == 0 {
		return nil, bad("No Flow changes")
	}
	return out, nil
}
func flowPage(resp Object, r *http.Request) Object {
	if p := asObject(resp["paging"]); len(p) > 0 {
		safe := Object{}
		c := asObject(p["cursors"])
		if len(c) > 0 {
			safe["cursors"] = c
		}
		for _, edge := range []string{"next", "previous"} {
			k := "after"
			if edge == "previous" {
				k = "before"
			}
			if str(p, edge) != "" && str(c, k) != "" {
				q, e := flowQuery(r.URL.Query())
				if e != nil {
					continue
				}
				q.Del("after")
				q.Del("before")
				q.Set(k, str(c, k))
				safe[edge] = r.URL.Path + "?" + q.Encode()
			}
		}
		resp["paging"] = safe
	}
	return resp
}
func (s *Server) metaFlowREST(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	s.metaFlowAction(w, r, i, r.PathValue("flowAction"), r.PathValue("flowId"))
}
func (s *Server) metaFlowGraph(w http.ResponseWriter, r *http.Request) {
	i, e := s.graphAuthorizeScoped(r, true)
	if e != nil {
		writeError(w, e)
		return
	}
	action := "find"
	if r.Method == "POST" {
		action = "create"
	}
	s.metaFlowAction(w, r, i, action, "")
}
func (s *Server) metaFlowAction(w http.ResponseWriter, r *http.Request, i Instance, op, id string) {
	if i.Integration != metaProvider {
		writeError(w, ErrUnsupported)
		return
	}
	b, e := s.store.metaGet(i.ID)
	if e != nil || !b.Active {
		writeError(w, ErrDisconnected)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	root := "/" + b.BusinessID + "/flows"
	if op == "find" {
		if r.Method != "GET" {
			writeError(w, bad("Invalid Flow method"))
			return
		}
		q, e := flowQuery(r.URL.Query())
		if e != nil {
			writeError(w, e)
			return
		}
		v, e := s.metaJSON(ctx, "GET", root+"?"+q.Encode(), b.Token, nil)
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, flowPage(v, r))
		return
	}
	if op == "create" {
		if r.Method != "POST" {
			writeError(w, bad("Invalid Flow method"))
			return
		}
		var in Object
		if e = decode(w, r, &in); e != nil {
			writeError(w, e)
			return
		}
		p, e := flowDefinition(in, true)
		if e != nil {
			writeError(w, e)
			return
		}
		if clone := str(p, "clone_flow_id"); clone != "" {
			if e = s.ownsFlow(ctx, b, clone); e != nil {
				writeError(w, e)
				return
			}
		}
		v, e := s.metaJSON(ctx, "POST", root, b.Token, p)
		if e != nil {
			writeError(w, e)
			return
		}
		write(w, 201, v)
		return
	}
	if op == "send" {
		if r.Method != "POST" {
			writeError(w, bad("Invalid Flow method"))
			return
		}
		var in Object
		if e = decode(w, r, &in); e != nil {
			writeError(w, e)
			return
		}
		number := digitsPhone(str(in, "number"))
		interactive := asObject(in["interactive"])
		if number == "" || str(interactive, "type") != "flow" || len(asObject(interactive["action"])) == 0 {
			writeError(w, bad("Recipient and Flow interactive action required"))
			return
		}
		engine, e := s.engine(i)
		if e != nil {
			writeError(w, e)
			return
		}
		official, ok := engine.(*MetaEngine)
		if !ok {
			writeError(w, ErrUnsupported)
			return
		}
		if e = s.verifyInteractiveFlow(i, number, interactive); e != nil {
			writeError(w, e)
			return
		}
		payload := Object{"messaging_product": "whatsapp", "to": number, "type": "interactive", "interactive": interactive}
		m, _, e := official.sendPayloadResult(ctx, payload, number, "interactiveMessage", Object{"interactiveMessage": interactive})
		if e != nil {
			writeError(w, e)
			return
		}
		if e = s.persistTemplateSend(i, m); e != nil {
			write(w, 202, Object{"key": m.Key, "warning": "Provider accepted; local persistence failed; do not resend"})
			return
		}
		write(w, 201, m)
		return
	}
	// All further operations are only on an ID proven to be in this WABA.
	if e = s.ownsFlow(ctx, b, id); e != nil {
		writeError(w, e)
		return
	}
	path := "/" + id
	method := ""
	var payload Object
	switch op {
	case "get":
		if r.Method == "GET" {
			method = "GET"
			path += "?" + url.Values{"fields": {flowMetadataFields}}.Encode()
		}
	case "edit":
		if r.Method == "PUT" || r.Method == "POST" {
			method = "POST"
			var in Object
			if e = decode(w, r, &in); e == nil {
				payload, e = flowDefinition(in, false)
			}
		}
	case "assets":
		if r.Method == "POST" {
			var in Object
			if e = decode(w, r, &in); e != nil {
				writeError(w, e)
				return
			}
			raw, e := validFlowJSON(in["flow_json"])
			if e != nil {
				writeError(w, e)
				return
			}
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			if e = form.WriteField("name", "flow.json"); e == nil {
				e = form.WriteField("asset_type", "FLOW_JSON")
			}
			if e == nil {
				var part interface{ Write([]byte) (int, error) }
				part, e = form.CreateFormFile("file", "flow.json")
				if e == nil {
					_, e = part.Write(raw)
				}
			}
			if e == nil {
				e = form.Close()
			}
			if e != nil {
				writeError(w, e)
				return
			}
			v, e := s.metaRequest(ctx, "POST", path+"/assets", b.Token, form.FormDataContentType(), &body)
			if e != nil {
				writeError(w, e)
				return
			}
			write(w, 200, v)
			return
		}
	case "publish", "deprecate":
		if r.Method == "POST" {
			var in Object
			if e = decode(w, r, &in); e != nil {
				writeError(w, e)
				return
			}
			if !boolv(in, "confirm") {
				writeError(w, bad("Explicit Flow transition confirmation required"))
				return
			}
			method = "POST"
			path += "/" + op
		}
	case "delete":
		if r.Method == "DELETE" {
			var in Object
			if e = decode(w, r, &in); e != nil {
				writeError(w, e)
				return
			}
			if !boolv(in, "confirm") {
				writeError(w, bad("Explicit Flow deletion confirmation required"))
				return
			}
			method = "DELETE"
		}
	}
	if e != nil {
		writeError(w, e)
		return
	}
	if method == "" {
		writeError(w, bad("Invalid Flow operation or method"))
		return
	}
	v, e := s.metaJSON(ctx, method, path, b.Token, payload)
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, v)
}
