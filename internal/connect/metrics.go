package connect

import (
	"fmt"
	"net/http"
)

var metricCounts = []struct{ name, q string }{
	{"instances", "SELECT count(*) FROM instances"},
	{"messages", "SELECT count(*) FROM messages"},
	{"webhook_pending", "SELECT count(*) FROM outbox WHERE attempts<5"},
	{"speech_queued", "SELECT count(*) FROM speech_jobs WHERE status='queued'"},
	{"speech_processing", "SELECT count(*) FROM speech_jobs WHERE status='processing'"},
	{"graph_media_count", "SELECT count(*) FROM graph_media"},
	{"graph_media_bytes", "SELECT coalesce(sum(size),0) FROM graph_media"},
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	if !s.managerAdmin(w, r) {
		return
	}
	load := func() ([]int64, error) {
		values := make([]int64, len(metricCounts))
		for j, metric := range metricCounts {
			if e := s.store.db.QueryRow(metric.q).Scan(&values[j]); e != nil {
				return nil, e
			}
		}
		return values, nil
	}
	key := ""
	if s.hot != nil {
		key = s.hot.key("metrics")
	}
	v, e := s.hot.snapshot(r.Context(), key, len(metricCounts), load)
	if e != nil {
		writeError(w, e)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	for j, metric := range metricCounts {
		fmt.Fprintf(w, "# TYPE connect_go_%s gauge\nconnect_go_%s %d\n", metric.name, metric.name, v[j])
	}
	fmt.Fprint(w, s.hot.metrics())
}
