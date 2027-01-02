package connect

import (
	"fmt"
	"net/http"
)

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	if !s.managerAdmin(w, r) {
		return
	}
	counts := map[string]int64{}
	for name, q := range map[string]string{"instances": "SELECT count(*) FROM instances", "messages": "SELECT count(*) FROM messages", "webhook_pending": "SELECT count(*) FROM outbox WHERE attempts<5", "speech_queued": "SELECT count(*) FROM speech_jobs WHERE status='queued'", "speech_processing": "SELECT count(*) FROM speech_jobs WHERE status='processing'", "graph_media_count": "SELECT count(*) FROM graph_media", "graph_media_bytes": "SELECT coalesce(sum(size),0) FROM graph_media"} {
		var n int64
		if e := s.store.db.QueryRow(q).Scan(&n); e != nil {
			writeError(w, e)
			return
		}
		counts[name] = n
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	for _, name := range []string{"instances", "messages", "webhook_pending", "speech_queued", "speech_processing", "graph_media_count", "graph_media_bytes"} {
		fmt.Fprintf(w, "# TYPE connect_go_%s gauge\nconnect_go_%s %d\n", name, name, counts[name])
	}
}
