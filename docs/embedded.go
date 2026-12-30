// Package docs packages the canonical API contracts and the offline reference
// viewer once, directly into both the Windows and Docker Go binaries.
package docs

import (
	"embed"
	"net/http"
	"strings"
)

//go:embed openapi.json openapi-graph-compat.json openapi-meta-templates.json openapi-miniapps.json web/*
var files embed.FS

const Prefix = "/manager/docs/"

// Serve exposes only these explicitly packaged public reference assets.
func Serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; object-src 'none'; frame-ancestors 'self'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	w.Header().Set("Cache-Control", "no-cache")
	rel := strings.TrimPrefix(r.URL.Path, Prefix)
	switch rel {
	case "":
		rel = "web/index.html"
	case "index.html", "docs.css", "docs.js":
		rel = "web/" + rel
	case "openapi.json", "openapi-graph-compat.json", "openapi-meta-templates.json", "openapi-miniapps.json":
	default:
		http.NotFound(w, r)
		return
	}
	// Serve the exact allowlisted embedded asset, without SPA fallback.
	raw, err := files.ReadFile(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch {
	case strings.HasSuffix(rel, ".html"):
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case strings.HasSuffix(rel, ".css"):
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case strings.HasSuffix(rel, ".js"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case strings.HasSuffix(rel, ".json"):
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	_, _ = w.Write(raw)
}
