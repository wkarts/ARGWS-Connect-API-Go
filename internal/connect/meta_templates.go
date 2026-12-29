package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Official Meta components evolve. Preserve nested objects (including
// carousel, album, named variables, flows, authentication and buttons) and
// let the configured Graph API version validate product eligibility. Never
// reinterpret an official template as a plain or unapproved Web message.
func officialTemplateMutation(in Object, create bool) (Object, error) {
	payload := Object{}
	keys := []string{"category", "components", "allow_category_change", "message_send_ttl_seconds", "parameter_format", "library_template_name", "library_template_body_inputs", "library_template_button_inputs", "sub_category", "routing_entrypoint", "cta_url_link_tracking_opted_out", "disable_ios_autofill", "is_primary_device_delivery_only", "is_sms_fallback_enabled", "product_set_id"}
	if create {
		keys = append(keys, "name", "language")
	}
	for _, key := range keys {
		if x, ok := in[key]; ok && x != nil {
			payload[key] = x
		}
	}
	if x, ok := in["allowCategoryChange"]; ok {
		if _, valid := x.(bool); !valid {
			return nil, bad("allowCategoryChange must be boolean")
		}
		payload["allow_category_change"] = x
	}
	if x, ok := in["ttl"]; ok {
		// Keep existing REST alias semantics; native field is available too.
		if payload["message_send_ttl_seconds"] == nil {
			payload["time_to_live"] = x
		}
	}
	// Advertising-budget fields are not ordinary template operations and
	// must not be silently accepted or trigger spend.
	for _, key := range []string{"optimization_spec", "ad_account_id", "ad_campaign_id", "ad_adset_id", "creative_sourcing_spec"} {
		if in[key] != nil {
			return nil, bad("Advertising configuration is outside template operations")
		}
	}
	if create {
		if str(payload, "name") == "" || str(payload, "language") == "" {
			return nil, bad("Template name and language required")
		}
		if payload["components"] == nil && str(payload, "library_template_name") == "" {
			return nil, bad("Template components or library template required")
		}
	}
	if comp, ok := payload["components"]; ok {
		if _, ok := comp.([]any); !ok {
			return nil, bad("Template components must be an array")
		}
	}
	if len(payload) == 0 {
		return nil, bad("Template edit payload required")
	}
	return payload, nil
}
func templateListQuery(src url.Values) (string, error) {
	q := url.Values{}
	for _, key := range []string{"after", "before", "limit", "name", "name_or_content", "language", "category", "status", "fields"} {
		v := src.Get(key)
		if v == "" {
			continue
		}
		if len(v) > 1024 {
			return "", bad("Template query too long")
		}
		if key == "limit" {
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || n > 100 {
				return "", bad("Invalid template page size")
			}
		}
		q.Set(key, v)
	}
	// Restrict field projection to direct template properties. Graph fields
	// may otherwise traverse nested account/business/credential edges.
	if fields := q.Get("fields"); fields != "" {
		for _, f := range strings.Split(fields, ",") {
			switch f {
			case "id", "name", "language", "status", "category", "components", "quality_score", "rejected_reason", "parameter_format", "sub_category", "message_send_ttl_seconds", "library_template_name", "last_updated_time":
			default:
				return "", bad("Invalid template field")
			}
		}
	}
	if len(q) == 0 {
		return "", nil
	}
	return "?" + q.Encode(), nil
}

func (s *Server) sendOfficialTemplate(ctx context.Context, i Instance, recipient string, template Object, original Object) (Message, Object, error) {
	if recipient == "" || !phonePattern.MatchString(recipient) || str(template, "name") == "" || str(asObject(template["language"]), "code") == "" {
		return Message{}, nil, bad("Recipient, template and language required")
	}
	if components, exists := template["components"]; exists && components != nil {
		if _, ok := components.([]any); !ok {
			return Message{}, nil, bad("Template components must be an array")
		}
	}
	if e := s.verifyTemplateFlow(i, recipient, template); e != nil {
		return Message{}, nil, e
	}
	engine, e := s.engine(i)
	if e != nil {
		return Message{}, nil, e
	}
	m, ok := engine.(*MetaEngine)
	if !ok || i.Integration != metaProvider {
		return Message{}, nil, ErrUnsupported
	}
	payload := Object{"messaging_product": "whatsapp", "to": recipient, "type": "template", "template": template}
	for _, key := range []string{"recipient_type", "context", "biz_opaque_callback_data", "message_activity_sharing"} {
		if v, ok := original[key]; ok {
			payload[key] = v
		}
	}
	return m.sendPayloadResult(ctx, payload, recipient, "templateMessage", Object{"templateMessage": template})
}
func (s *Server) persistTemplateSend(i Instance, m Message) error {
	m.InstanceID = i.ID
	if e := s.store.SaveMessage(i.ID, m); e != nil {
		return e
	}
	// Provider acceptance is not delivery. Keep existing event channel and
	// native Message payload without claiming SERVER_ACK/DELIVERED prematurely.
	s.cwQueue(i, m)
	s.mediaQueue(i, m)
	s.enqueue(i, Event{Name: "send.message", Data: m, Message: &m})
	return nil
}
func (s *Server) graphTemplateOrFlow(w http.ResponseWriter, r *http.Request, i Instance, number string, body Object) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	typ := str(body, "type")
	var m Message
	var receipt Object
	var e error
	if i.Integration == metaProvider {
		if typ == "template" {
			m, receipt, e = s.sendOfficialTemplate(ctx, i, number, asObject(body["template"]), body)
		} else {
			// Official Flow component can be a separate interactive message,
			// including flow_id/name and flow_action_payload. Meta validates it.
			engine, err := s.engine(i)
			if err != nil {
				writeError(w, err)
				return
			}
			official, ok := engine.(*MetaEngine)
			if !ok {
				writeError(w, ErrUnsupported)
				return
			}
			interactive := asObject(body["interactive"])
			if str(interactive, "type") != "flow" || len(asObject(interactive["action"])) == 0 {
				writeError(w, bad("Flow interactive action required"))
				return
			}
			if e = s.verifyInteractiveFlow(i, number, interactive); e != nil {
				writeError(w, e)
				return
			}
			payload := Object{"messaging_product": "whatsapp", "to": number, "type": "interactive", "interactive": interactive}
			for _, key := range []string{"recipient_type", "context", "biz_opaque_callback_data"} {
				if v, ok := body[key]; ok {
					payload[key] = v
				}
			}
			m, receipt, e = official.sendPayloadResult(ctx, payload, number, "interactiveMessage", Object{"interactiveMessage": interactive})
		}
	} else {
		// Linked WhatsApp devices only execute a previously saved local
		// template. Official approved templates/Flows need Business binding.
		if i.Integration != "WHATSAPP-WHATSMEOW" || typ != "template" {
			writeError(w, ErrUnsupported)
			return
		}
		v := asObject(body["template"])
		name, lang := str(v, "name"), str(asObject(v["language"]), "code")
		if e = templateIdentity(name, lang); e != nil {
			writeError(w, e)
			return
		}
		t, err := s.store.Template(i.ID, name, lang)
		if err != nil {
			writeError(w, err)
			return
		}
		if ver := intv(v, "version"); ver > 0 && ver != t.Version {
			writeError(w, conflict("template version changed"))
			return
		}
		var args []TemplateArguments
		raw, _ := json.Marshal(v["components"])
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if e = dec.Decode(&args); e != nil {
			writeError(w, bad("invalid template arguments"))
			return
		}
		rendered, err := renderTemplate(t, args)
		if err != nil {
			writeError(w, err)
			return
		}
		engine, err := s.engine(i)
		if err != nil {
			writeError(w, err)
			return
		}
		m, e = engine.Send(ctx, "sendText", Request{Number: number, Text: rendered})
		receipt = Object{"messaging_product": "whatsapp", "contacts": []Object{{"input": number, "wa_id": number}}, "messages": []Object{{"id": str(m.Key, "id")}}}
	}
	if e != nil {
		writeError(w, e)
		return
	}
	if e = s.persistTemplateSend(i, m); e != nil {
		receipt["warning"] = "Provider accepted; local persistence failed; do not resend"
		write(w, 202, receipt)
		return
	}
	write(w, 200, receipt)
}
func (s *Server) graphTemplates(w http.ResponseWriter, r *http.Request) {
	i, e := s.graphAuthorizeScoped(r, true)
	if e != nil {
		writeError(w, e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if i.Integration == metaProvider {
		b, err := s.store.metaGet(i.ID)
		if err != nil || !b.Active {
			writeError(w, ErrDisconnected)
			return
		}
		q, err := templateListQuery(r.URL.Query())
		if err != nil {
			writeError(w, err)
			return
		}
		resp, err := s.metaJSON(ctx, "GET", "/"+b.BusinessID+"/message_templates"+q, b.Token, nil)
		if err != nil {
			writeError(w, err)
			return
		}
		resp = safeTemplatePage(resp, r)
		write(w, 200, resp)
		return
	}
	if i.Integration != "WHATSAPP-WHATSMEOW" {
		writeError(w, ErrUnsupported)
		return
	}
	limit := 50
	if n := r.URL.Query().Get("limit"); n != "" {
		v, e := strconv.Atoi(n)
		if e != nil || v < 1 || v > 100 {
			writeError(w, bad("Invalid template page size"))
			return
		}
		limit = v
	}
	after := r.URL.Query().Get("after")
	rows, e := s.store.TemplateList(i.ID, after, limit+1)
	if e != nil {
		writeError(w, e)
		return
	}
	data := []Object{}
	for j, t := range rows {
		if j >= limit {
			break
		}
		data = append(data, t.public())
	}
	res := Object{"data": data}
	if len(rows) > limit {
		cursor := rows[limit-1].ID
		q := url.Values{"after": {cursor}, "limit": {strconv.Itoa(limit)}}
		res["paging"] = Object{"cursors": Object{"after": cursor}, "next": r.URL.Path + "?" + q.Encode()}
	}
	write(w, 200, res)
}

func safeTemplatePage(resp Object, r *http.Request) Object {
	// Never expose Meta's upstream pagination URLs (which may include
	// provider access-token query params). Rebuild same facade cursor.
	if paging := asObject(resp["paging"]); len(paging) > 0 {
		p := Object{}
		cursors := asObject(paging["cursors"])
		if len(cursors) > 0 {
			p["cursors"] = cursors
		}
		for _, edge := range []string{"next", "previous"} {
			if str(paging, edge) == "" {
				continue
			}
			key := "after"
			if edge == "previous" {
				key = "before"
			}
			if cursor := str(cursors, key); cursor != "" {
				vals := r.URL.Query()
				vals.Del("access_token")
				vals.Del("after")
				vals.Del("before")
				vals.Set(key, cursor)
				qs, e := templateListQuery(vals)
				if e == nil {
					if r.URL.Query().Get("paginated") == "true" {
						if qs == "" {
							qs = "?paginated=true"
						} else {
							qs += "&paginated=true"
						}
					}
					p[edge] = r.URL.Path + qs
				}
			}
		}
		resp["paging"] = p
	}
	return resp
}
