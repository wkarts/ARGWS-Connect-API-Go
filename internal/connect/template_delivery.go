package connect

import (
	"context"
	"strings"
)

func templateMediaFormat(format string) string {
	switch strings.ToUpper(format) {
	case "IMAGE", "VIDEO", "DOCUMENT":
		return strings.ToLower(format)
	default:
		return ""
	}
}
func templateExecution(t LocalTemplate) string {
	for _, c := range t.Components {
		if c.Type == "BUTTONS" {
			return "native_interactive"
		}
	}
	for _, c := range t.Components {
		if c.Type == "HEADER" && templateMediaFormat(c.Format) != "" {
			return "native_media"
		}
	}
	return "rendered_text"
}

// Both REST and the internal Cloud facade call the same compiler. It never
// silently turns a media template into text and never uses an external provider.
func (s *Server) templateDelivery(ctx context.Context, i Instance, t LocalTemplate, args []TemplateArguments, q Request) (string, Request, error) {
	if !t.Enabled || t.Deleted {
		return "", q, conflict("template unavailable")
	}
	if hasTemplateOTP(t.Components) {
		return compileAuthenticationDelivery(t, args, q)
	}
	kind := ""
	var buttons []TemplateButton
	hasButtons := false
	textual := t
	textual.Components = nil
	for _, c := range t.Components {
		if c.Type == "HEADER" && templateMediaFormat(c.Format) != "" {
			if kind != "" {
				return "", q, bad("duplicate media header")
			}
			kind = templateMediaFormat(c.Format)
		} else if c.Type == "BUTTONS" {
			if hasButtons || len(c.Buttons) == 0 {
				return "", q, bad("invalid stored buttons component")
			}
			hasButtons = true
			buttons = c.Buttons
		} else {
			textual.Components = append(textual.Components, c)
		}
	}
	var buttonArgs, componentArgs []TemplateArguments
	for _, a := range args {
		if strings.EqualFold(a.Type, "button") {
			buttonArgs = append(buttonArgs, a)
		} else {
			componentArgs = append(componentArgs, a)
		}
	}
	if len(buttons) == 0 && len(buttonArgs) > 0 {
		return "", q, bad("template has no buttons")
	}
	if len(buttons) > 0 {
		var e error
		q.Buttons, e = compileTemplateButtons(buttons, buttonArgs)
		if e != nil {
			return "", q, e
		}
	}
	args = componentArgs
	finish := func(parts []string) (string, Request, error) {
		if len(buttons) == 0 {
			if kind == "" {
				q.Text = strings.Join(parts, "\n\n")
				return "sendText", q, nil
			}
			q.Caption = strings.Join(parts, "\n\n")
			return "sendMedia", q, nil
		}
		q.TemplateLayout = &nativeTemplateLayout{}
		for n, c := range textual.Components {
			switch c.Type {
			case "HEADER":
				q.TemplateLayout.Header = parts[n]
			case "BODY":
				q.TemplateLayout.Body = parts[n]
			case "FOOTER":
				q.TemplateLayout.Footer = parts[n]
			}
		}
		q.Caption = "" // Body is native InteractiveMessage.Body, not a duplicate media caption.
		return "sendButtons", q, nil
	}
	if kind == "" {
		parts, e := renderTemplateParts(textual, args)
		if e != nil {
			return "", q, e
		}
		return finish(parts)
	}
	var media *TemplateMediaParameter
	var bodyArgs []TemplateArguments
	for _, a := range args {
		if strings.EqualFold(a.Type, "header") {
			if media != nil || len(a.Parameters) != 1 || a.Index != "" || a.SubType != "" {
				return "", q, bad("one media header parameter required")
			}
			p := a.Parameters[0]
			if p.Type != kind || p.Text != "" || p.Payload != "" || p.CouponCode != "" {
				return "", q, bad("media header parameter format mismatch")
			}
			switch kind {
			case "image":
				if p.Video == nil && p.Document == nil {
					media = p.Image
				}
			case "video":
				if p.Image == nil && p.Document == nil {
					media = p.Video
				}
			case "document":
				if p.Video == nil && p.Image == nil {
					media = p.Document
				}
			}
			if media == nil {
				return "", q, bad("matching media object required")
			}
		} else {
			bodyArgs = append(bodyArgs, a)
		}
	}
	if media == nil {
		return "", q, bad("media header required")
	}
	// All textual parameters are verified before materializing/downloading.
	parts, e := renderTemplateParts(textual, bodyArgs)
	if e != nil {
		return "", q, e
	}
	if (media.Link == "") == (media.ID == "") {
		return "", q, bad("provide exactly one media link or local media ID")
	}
	if len(media.ID) > 256 || len(media.Link) > 4096 || len(media.MIME) > 127 || len(media.Filename) > 255 || strings.ContainsAny(media.Filename, "/\\\x00\r\n") {
		return "", q, bad("invalid media header metadata")
	}
	q.MediaType = kind
	q.Caption = strings.Join(parts, "\n\n")
	q.MIME = media.MIME
	q.Filename = media.Filename
	q.Media = media.Link
	if media.ID != "" {
		if e = s.graphMediaFill(ctx, i, media.ID, &q); e != nil {
			return "", q, e
		}
	} else if e = validURL(media.Link); e != nil {
		return "", q, e
	}
	if e = s.resolveMedia(ctx, &q, "sendMedia"); e != nil {
		return "", q, e
	}
	if len(q.Bytes) == 0 || len(q.Bytes) > maxMedia || (kind != "document" && !strings.HasPrefix(strings.ToLower(q.MIME), kind+"/")) {
		return "", q, bad("media does not match template header")
	}
	if kind == "document" && (q.Filename == "" || strings.ContainsAny(q.Filename, "/\\\x00\r\n")) {
		return "", q, bad("document filename required")
	}
	return finish(parts)
}
