package connect

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"golang.org/x/net/html"
	"google.golang.org/protobuf/proto"
)

// Independent public-only network: media/webhook private-host allowlists and
// WhatsApp session proxies are intentionally not inherited.
var linkPreviewClient = NewNetwork(nil).Client
var previewURLPattern = regexp.MustCompile(`(?i)\bhttps?://\S+`)

const previewMaxHTML = 64 << 10
const previewMaxImage = 256 << 10

func previewPublicURL(u *url.URL) bool {
	if u == nil || validURL(u.String()) != nil || u.Opaque != "" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if ip := net.ParseIP(host); ip != nil {
		if !publicIP(ip) {
			return false
		}
	} else {
		if !strings.Contains(host, ".") {
			return false
		}
		for _, suffix := range []string{".localhost", ".local", ".internal", ".home.arpa", ".onion"} {
			if strings.HasSuffix(host, suffix) {
				return false
			}
		}
	}
	port := u.Port()
	return port == "" || u.Scheme == "http" && port == "80" || u.Scheme == "https" && port == "443"
}

func firstPreviewURL(text string) (string, *url.URL) {
	raw := previewURLPattern.FindString(text)
	for raw != "" {
		last := raw[len(raw)-1:]
		if strings.Contains(".,;:!?'\">", last) {
			raw = raw[:len(raw)-1]
			continue
		}
		opener := map[string]string{")": "(", "]": "[", "}": "{"}[last]
		if opener != "" && strings.Count(raw, last) > strings.Count(raw, opener) {
			raw = raw[:len(raw)-1]
			continue
		}
		break
	}
	raw = strings.TrimRight(raw, "»›")
	u, e := url.Parse(raw)
	if e != nil || !previewPublicURL(u) {
		return "", nil
	}
	return raw, u
}

func samePreviewOrigin(a, b *url.URL) bool {
	return a != nil && b != nil && strings.EqualFold(a.Host, b.Host) && !(a.Scheme == "https" && b.Scheme != "https")
}

func previewFetch(ctx context.Context, client *http.Client, u *url.URL, max int, wantHTML bool) ([]byte, *url.URL) {
	if !previewPublicURL(u) {
		return nil, nil
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if e != nil {
		return nil, nil
	}
	req.Header.Set("User-Agent", "Connect|API link preview")
	if wantHTML {
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
	} else {
		req.Header.Set("Accept", "image/jpeg,image/png")
	}
	resp, e := client.Do(req)
	if e != nil {
		return nil, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Request == nil || !previewPublicURL(resp.Request.URL) || !samePreviewOrigin(u, resp.Request.URL) {
		return nil, nil
	}
	kind, _, e := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if e != nil {
		return nil, nil
	}
	if wantHTML && kind != "text/html" && kind != "application/xhtml+xml" {
		return nil, nil
	}
	if !wantHTML && kind != "image/jpeg" && kind != "image/png" {
		return nil, nil
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, int64(max)+1))
	if e != nil || len(raw) > max {
		return nil, nil
	}
	return raw, resp.Request.URL
}

func cleanPreviewValue(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}

func parsePreviewHead(raw []byte) (title, desc, img string) {
	data := map[string]string{}
	z := html.NewTokenizer(bytes.NewReader(raw))
	titleTag := ""
	readingTitle := false
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		t := z.Token()
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			if t.Data == "body" {
				goto done
			}
			if t.Data == "title" {
				readingTitle = true
			}
			if t.Data == "meta" {
				key, val := "", ""
				for _, a := range t.Attr {
					switch a.Key {
					case "property", "name":
						if key == "" {
							key = strings.ToLower(a.Val)
						}
					case "content":
						val = a.Val
					}
				}
				if key != "" && data[key] == "" {
					data[key] = val
				}
			}
		case html.EndTagToken:
			if t.Data == "head" {
				goto done
			}
			if t.Data == "title" {
				readingTitle = false
			}
		case html.TextToken:
			if readingTitle {
				titleTag += t.Data
			}
		}
	}
done:
	pick := func(keys ...string) string {
		for _, k := range keys {
			if strings.TrimSpace(data[k]) != "" {
				return data[k]
			}
		}
		return ""
	}
	title = pick("og:title", "twitter:title")
	if title == "" {
		title = titleTag
	}
	return cleanPreviewValue(title, 256), cleanPreviewValue(pick("og:description", "twitter:description", "description"), 1024), pick("og:image:secure_url", "og:image:url", "og:image", "twitter:image")
}

// Only actual decoded metadata is used. An unavailable, disallowed, or
// malformed preview never prevents the first and only text send.
func buildPreviewText(ctx context.Context, r Request, ci *waE2E.ContextInfo, client *http.Client) *waE2E.Message {
	plain := func() *waE2E.Message {
		if ci == nil {
			return &waE2E.Message{Conversation: proto.String(r.Text)}
		}
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(r.Text), ContextInfo: ci}}
	}
	// Zapo and Baileys both infer a preview when the flag is omitted.
	if r.LinkPreview != nil && !*r.LinkPreview {
		return plain()
	}
	matched, u := firstPreviewURL(r.Text)
	if u == nil {
		return plain()
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	raw, final := previewFetch(ctx, client, u, previewMaxHTML, true)
	if raw == nil {
		return plain()
	}
	title, desc, img := parsePreviewHead(raw)
	if title == "" && desc == "" {
		return plain()
	}
	msg := &waE2E.ExtendedTextMessage{Text: proto.String(r.Text), MatchedText: proto.String(matched), ContextInfo: ci, PreviewType: waE2E.ExtendedTextMessage_NONE.Enum()}
	if title != "" {
		msg.Title = proto.String(title)
	}
	if desc != "" {
		msg.Description = proto.String(desc)
	}
	// Never follow cross-origin OG resources, HTML refresh, JS or video.
	if img != "" {
		if v, e := final.Parse(img); e == nil && samePreviewOrigin(final, v) && previewPublicURL(v) {
			b, _ := previewFetch(ctx, client, v, previewMaxImage, false)
			if len(b) > 0 {
				cfg, _, e := image.DecodeConfig(bytes.NewReader(b))
				if e == nil && cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 1024 && cfg.Height <= 1024 {
					if im, _, e := image.Decode(bytes.NewReader(b)); e == nil {
						var encoded bytes.Buffer
						if jpeg.Encode(&encoded, im, &jpeg.Options{Quality: 70}) == nil && encoded.Len() <= 64<<10 {
							msg.JPEGThumbnail = encoded.Bytes()
							msg.ThumbnailWidth = proto.Uint32(uint32(cfg.Width))
							msg.ThumbnailHeight = proto.Uint32(uint32(cfg.Height))
						}
					}
				}
			}
		}
	}
	return &waE2E.Message{ExtendedTextMessage: msg}
}
