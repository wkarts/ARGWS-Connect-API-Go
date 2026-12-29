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
	kind := ""
	textual := t
	textual.Components = nil
	for _, c := range t.Components {
		if c.Type == "HEADER" && templateMediaFormat(c.Format) != "" {
			if kind != "" {
				return "", q, bad("duplicate media header")
			}
			kind = templateMediaFormat(c.Format)
		} else {
			textual.Components = append(textual.Components, c)
		}
	}
	if kind == "" {
		v, e := renderTemplate(t, args)
		q.Text = v
		return "sendText", q, e
	}
	var media *TemplateMediaParameter
	var bodyArgs []TemplateArguments
	for _, a := range args {
		if strings.EqualFold(a.Type, "header") {
			if media != nil || len(a.Parameters) != 1 {
				return "", q, bad("one media header parameter required")
			}
			p := a.Parameters[0]
			if p.Type != kind || p.Text != "" {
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
	caption, e := renderTemplate(textual, bodyArgs)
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
	q.Caption = caption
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
	return "sendMedia", q, nil
}
