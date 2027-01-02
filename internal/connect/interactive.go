package connect

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
	"strconv"
	"strings"
)

func buildInteractive(ctx context.Context, c *whatsmeow.Client, r Request, ci *waE2E.ContextInfo) (*waE2E.Message, error) {
	if len(r.Buttons) < 1 || len(r.Buttons) > 10 {
		return nil, bad("invalid button count")
	}
	reply, pix, other := false, false, false
	buttons := []*waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{}
	for _, b := range r.Buttons {
		typ := str(b, "type")
		display := str(b, "displayText")
		if typ != "pix" && (strings.TrimSpace(display) == "" || len([]rune(display)) > 100) {
			return nil, bad("invalid displayText")
		}
		params := Object{"display_text": display}
		name := ""
		switch typ {
		case "reply":
			reply = true
			name = "quick_reply"
			if str(b, "id") == "" {
				return nil, bad("reply button id required")
			}
			params["id"] = str(b, "id")
		case "copy":
			other = true
			name = "cta_copy"
			if str(b, "copyCode") == "" {
				return nil, bad("copy code required")
			}
			params["copy_code"] = str(b, "copyCode")
		case "url":
			other = true
			name = "cta_url"
			url := str(b, "url")
			if e := validURL(url); e != nil {
				return nil, e
			}
			params["url"] = url
			params["merchant_url"] = url
		case "call":
			other = true
			name = "cta_call"
			phone := str(b, "phoneNumber")
			if !phonePattern.MatchString(phone) {
				return nil, bad("valid phone required")
			}
			params["phone_number"] = phone
		case "pix":
			pix = true
			name = "payment_info"
			keytype := map[string]string{"phone": "PHONE", "email": "EMAIL", "cpf": "CPF", "cnpj": "CNPJ", "random": "EVP"}[str(b, "keyType")]
			if keytype == "" || str(b, "currency") != "BRL" || str(b, "key") == "" || str(b, "name") == "" {
				return nil, bad("invalid PIX display information")
			}
			amount := Object{"value": 0, "offset": 100}
			params = Object{"currency": "BRL", "total_amount": amount, "reference_id": strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:11]), "type": "physical-goods", "order": Object{"status": "pending", "subtotal": amount, "order_type": "ORDER", "items": []Object{{"name": "", "amount": amount, "quantity": 0, "sale_amount": amount}}}, "payment_settings": []Object{{"type": "pix_static_code", "pix_static_code": Object{"merchant_name": str(b, "name"), "key": str(b, "key"), "key_type": keytype}}}, "share_payment_status": false}
		default:
			return nil, bad("unsupported button type")
		}
		raw, _ := json.Marshal(params)
		buttons = append(buttons, &waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{Name: &name, ButtonParamsJSON: proto.String(string(raw))})
	}
	if reply && (other || pix || len(buttons) > 3) || pix && (len(buttons) != 1 || other || reply) {
		return nil, bad("reply or PIX buttons cannot be mixed; max 3 replies, 1 PIX")
	}
	meta, _ := json.Marshal(Object{"from": "api", "templateId": uuid.NewString()})
	native := &waE2E.InteractiveMessage{InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{Buttons: buttons, MessageParamsJSON: proto.String(string(meta))}}, ContextInfo: ci}
	if !pix && r.TemplateLayout != nil {
		layout := r.TemplateLayout
		if strings.TrimSpace(layout.Body) == "" {
			return nil, bad("template body required")
		}
		native.Body = &waE2E.InteractiveMessage_Body{Text: &layout.Body}
		if layout.Footer != "" {
			native.Footer = &waE2E.InteractiveMessage_Footer{Text: &layout.Footer}
		}
		if len(r.Bytes) > 0 {
			if c == nil {
				return nil, bad("media header requires real provider")
			}
			if layout.Header != "" {
				return nil, bad("a template header cannot be both text and media")
			}
			msg, e := buildMedia(ctx, c, "sendMedia", r, nil)
			if e != nil {
				return nil, e
			}
			h, e := templateNativeMediaHeader(r.MediaType, msg)
			if e != nil {
				return nil, e
			}
			native.Header = h
		} else if layout.Header != "" {
			native.Header = &waE2E.InteractiveMessage_Header{Title: &layout.Header, HasMediaAttachment: proto.Bool(false)}
		}
	} else if !pix {
		if strings.TrimSpace(r.Title) == "" {
			return nil, bad("title required")
		}
		text := "*" + r.Title + "*"
		if r.Description != "" {
			text += "\n\n" + r.Description + "\n"
		}
		native.Body = &waE2E.InteractiveMessage_Body{Text: &text}
		native.Footer = &waE2E.InteractiveMessage_Footer{Text: &r.Footer}
		if len(r.Bytes) > 0 {
			if c == nil {
				return nil, bad("thumbnail requires real provider")
			}
			r.MediaType = "image"
			msg, e := buildMedia(ctx, c, "sendMedia", r, nil)
			if e != nil {
				return nil, e
			}
			native.Header = &waE2E.InteractiveMessage_Header{HasMediaAttachment: proto.Bool(true), Media: &waE2E.InteractiveMessage_Header_ImageMessage{ImageMessage: msg.ImageMessage}}
		}
	}
	return &waE2E.Message{ViewOnceMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{InteractiveMessage: native}}}, nil
}

// Map only the matching typed media message from the native upload. No image
// fallback for a video/document; the template's body stays separate.
func templateNativeMediaHeader(kind string, m *waE2E.Message) (*waE2E.InteractiveMessage_Header, error) {
	if m == nil {
		return nil, bad("template media unavailable")
	}
	h := &waE2E.InteractiveMessage_Header{HasMediaAttachment: proto.Bool(true)}
	switch kind {
	case "image":
		if m.ImageMessage == nil {
			return nil, bad("image header mismatch")
		}
		h.Media = &waE2E.InteractiveMessage_Header_ImageMessage{ImageMessage: m.ImageMessage}
	case "video":
		if m.VideoMessage == nil {
			return nil, bad("video header mismatch")
		}
		h.Media = &waE2E.InteractiveMessage_Header_VideoMessage{VideoMessage: m.VideoMessage}
	case "document":
		if m.DocumentMessage == nil {
			return nil, bad("document header mismatch")
		}
		h.Media = &waE2E.InteractiveMessage_Header_DocumentMessage{DocumentMessage: m.DocumentMessage}
	default:
		return nil, bad("unsupported template media header")
	}
	return h, nil
}

func buildList(r Request, ci *waE2E.ContextInfo) (*waE2E.Message, error) {
	if strings.TrimSpace(r.Title) == "" || strings.TrimSpace(r.ButtonText) == "" || len(r.Sections) < 1 || len(r.Sections) > 10 {
		return nil, bad("invalid list title, button or sections")
	}
	sections := []*waE2E.ListMessage_Section{}
	total := 0
	seen := map[string]bool{}
	for _, s := range r.Sections {
		rows, _ := s["rows"].([]any)
		if len(rows) == 0 {
			return nil, bad("section rows required")
		}
		v := &waE2E.ListMessage_Section{Title: proto.String(str(s, "title"))}
		for _, raw := range rows {
			row, ok := raw.(map[string]any)
			if !ok {
				return nil, bad("invalid list row")
			}
			id := str(row, "rowId")
			title := str(row, "title")
			if id == "" || title == "" || seen[id] {
				return nil, bad("rowId and title required; unique row ids")
			}
			seen[id] = true
			total++
			if total > 10 {
				return nil, bad("at most 10 rows")
			}
			v.Rows = append(v.Rows, &waE2E.ListMessage_Row{RowID: &id, Title: &title, Description: proto.String(str(row, "description"))})
		}
		sections = append(sections, v)
	}
	typ := waE2E.ListMessage_SINGLE_SELECT
	return &waE2E.Message{ListMessage: &waE2E.ListMessage{Title: &r.Title, Description: &r.Description, ButtonText: &r.ButtonText, FooterText: &r.FooterText, Sections: sections, ListType: &typ, ContextInfo: ci}}, nil
}
func buildStatus(ctx context.Context, c *whatsmeow.Client, r Request) (*waE2E.Message, error) {
	// Provider uses device's status privacy; never broaden a targeted status to all contacts.
	if !r.AllContacts || len(r.StatusJIDs) > 0 {
		return nil, ErrUnsupported
	}
	if r.StatusType == "text" {
		if strings.TrimSpace(r.Content) == "" {
			return nil, bad("status content required")
		}
		text := &waE2E.ExtendedTextMessage{Text: &r.Content}
		if r.BackgroundColor != "" {
			s := strings.TrimPrefix(r.BackgroundColor, "#")
			if len(s) != 6 && len(s) != 8 {
				return nil, bad("background color must be RGB or ARGB hex")
			}
			n, e := strconv.ParseUint(s, 16, 32)
			if e != nil {
				return nil, bad("invalid background color")
			}
			if len(s) == 6 {
				n |= 0xff000000
			}
			text.BackgroundArgb = proto.Uint32(uint32(n))
		}
		if r.Font != nil {
			if _, ok := waE2E.ExtendedTextMessage_FontType_name[*r.Font]; !ok {
				return nil, bad("unsupported status font")
			}
			f := waE2E.ExtendedTextMessage_FontType(*r.Font)
			text.Font = &f
		}
		return &waE2E.Message{ExtendedTextMessage: text}, nil
	}
	switch r.StatusType {
	case "image", "video", "audio":
		r.MediaType = r.StatusType
		return buildMedia(ctx, c, "sendMedia", r, nil)
	default:
		return nil, bad("invalid status type")
	}
}
