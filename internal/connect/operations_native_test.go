package connect

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestNativeOperationsDefaultRealMetrics(t *testing.T) {
	t.Setenv("OPERATIONS_AGENT_URL", "")
	t.Setenv("OPERATIONS_AGENT_TOKEN", "")
	s, _ := setup(t)
	create(t, s, "fixture-operations", "token-operations")
	want(t, s, "GET", "/operations/snapshot", "token-operations", "", 403)
	// Record measured real HTTP traffic, plus a known failed request.
	want(t, s, "GET", "/health", "", "", 200)
	s.operationsNative.observe(503, 35*time.Millisecond)
	date := time.Now().In(s.operationsNative.loc).Format("2006-01-02")
	raw := want(t, s, "GET", "/operations/snapshot", adminKey, "", 200)
	if !bytes.Contains(raw, []byte(`"native":true`)) {
		t.Fatal(string(raw))
	}
	stats := want(t, s, "GET", "/operations/statistics?from="+date+"&to="+date, adminKey, "", 200)
	var value Object
	if json.Unmarshal(stats, &value) != nil {
		t.Fatal("invalid stats")
	}
	totals := value["totals"].(map[string]any)
	if totals["requests"].(float64) < 2 || totals["errors"].(float64) < 1 {
		t.Fatal("actual request samples not measured")
	}
	series := value["series"].([]any)
	if len(series) != 24 {
		t.Fatal("hourly buckets")
	}
	empty := 0
	for _, v := range series {
		b := v.(map[string]any)
		if b["samples"].(float64) == 0 && b["requests"] == nil {
			empty++
		}
	}
	if empty == 0 {
		t.Fatal("missing hours fabricated as zero")
	}
	want(t, s, "GET", "/operations/history?from="+date+"&to="+date+"&limit=1", adminKey, "", 200)
	archives := want(t, s, "GET", "/operations/archives", adminKey, "", 200)
	if !bytes.Contains(archives, []byte(date)) {
		t.Fatal("missing actual daily records")
	}
	data := want(t, s, "GET", "/operations/export?day="+date+"&format=log", adminKey, "", 200)
	z, e := gzip.NewReader(bytes.NewReader(data))
	if e != nil {
		t.Fatal(e)
	}
	defer z.Close()
	body, e := io.ReadAll(z)
	if e != nil || !strings.Contains(string(body), "http.summary") || strings.Contains(string(body), "fixture-operations") || strings.Contains(string(body), "token-operations") {
		t.Fatal("invalid export")
	}
	want(t, s, "GET", "/operations/statistics?from=2026-01-01&to=2026-03-01", adminKey, "", 400)
	s.operationsNative.flush(true)
	rows, e := s.operationsNative.rows(context.Background(), time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if e != nil || len(rows) == 0 {
		t.Fatal("stored samples not persisted", e)
	}
}
