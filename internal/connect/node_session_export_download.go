package connect

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"

	nodesessionexport "connect-api-go/tools/node-session-export"
)

func (s *Server) nodeSessionExportDownload(w http.ResponseWriter, r *http.Request) {
	if !s.managerAdmin(w, r) {
		return
	}
	raw, err := nodesessionexport.Archive()
	if err != nil {
		writeError(w, &ResponseError{503, "Utilitário de migração indisponível."})
		return
	}
	digest := sha256.Sum256(raw)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="Connect-Node-Session-Migration.zip"`)
	w.Header().Set("X-Content-SHA256", hex.EncodeToString(digest[:]))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "Connect-Node-Session-Migration.zip", time.Time{}, bytes.NewReader(raw))
}
