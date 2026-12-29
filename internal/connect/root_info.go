package connect

import (
	"net/http"
	"net/url"
	"strings"

	waStore "go.mau.fi/whatsmeow/store"
)

const connectClientName = "🅲🅾🅽🅽🅴🅲🆃|🅰🅿🅸"

// This URL is informational only. Prefer the operator's configured public
// origin; never use this request-derived fallback for redirects, tokens,
// signing, delivery of media, or other security-sensitive operations.
func managerDisplayURL(configured string, r *http.Request) string {
	base := strings.TrimSpace(configured)
	if base == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	u, e := url.Parse(base)
	if e != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		strings.ContainsAny(u.Host, "/\\\r\n\t ") || u.Opaque != "" {
		return "/manager"
	}
	return strings.TrimRight(u.String(), "/") + "/manager"
}

func (s *Server) rootInfo(r *http.Request) Object {
	return Object{
		"status":             200,
		"message":            "Welcome to the Connect API, it is working!",
		"version":            Version,
		"clientName":         connectClientName,
		"manager":            managerDisplayURL(s.serverURL, r),
		"whatsappWebVersion": waStore.GetWAVersion().String(),
		"provider":           "WHATSAPP-WHATSMEOW",
	}
}
