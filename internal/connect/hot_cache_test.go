package connect

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestHotCacheBoundExpiryAndScopedNumbers(t *testing.T) {
	now := time.Unix(100, 0)
	c := newHotCache(func() time.Time { return now })
	loads := 0
	load := func() ([]int64, error) { loads++; return []int64{int64(loads)}, nil }
	k := c.key("message-count", "instance-one")
	if strings.Contains(k, "instance-one") {
		t.Fatal("cache key leaked identifier")
	}
	v, e := c.snapshot(context.Background(), k, 1, load)
	if e != nil || v[0] != 1 {
		t.Fatal("first load")
	}
	v[0] = 99
	v, e = c.snapshot(context.Background(), k, 1, load)
	if e != nil || v[0] != 1 || loads != 1 || c.hits.Load() != 1 {
		t.Fatal("cache hit or copy failed")
	}
	other := c.key("message-count", "instance-two")
	if k == other || k == newHotCache(time.Now).key("message-count", "instance-one") {
		t.Fatal("namespace collision")
	}
	if _, e = c.snapshot(context.Background(), other, 1, load); e != nil || loads != 2 {
		t.Fatal("cross-instance reuse")
	}
	now = now.Add(5 * time.Second)
	if _, e = c.snapshot(context.Background(), k, 1, load); e != nil || loads != 3 {
		t.Fatal("stale cache retained")
	}
	bad := c.key("metric", "fail")
	for range 2 {
		_, e = c.snapshot(context.Background(), bad, 1, func() ([]int64, error) { return nil, errors.New("synthetic SQL failure") })
		if e == nil {
			t.Fatal("cached SQL failure")
		}
	}
	small := newTTLCache[int](2, time.Second, func() time.Time { return now })
	small.put("1", 1, time.Second)
	small.put("2", 2, time.Second)
	small.get("1")
	small.put("3", 3, time.Second)
	if _, ok := small.get("2"); ok || len(small.entries) != 2 {
		t.Fatal("cache not bounded")
	}
	now = now.Add(time.Second)
	if _, ok := small.get("1"); ok {
		t.Fatal("expiry not enforced")
	}
}
func TestHotReceiptHintOnlyAfterSQLAndStatusExcluded(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	one, _ := s.store.Get("one")
	two, _ := s.store.Get("two")
	jid := "10001@s.whatsapp.net"
	if e := s.saveReceiptHint("nonexistent", "message", jid, "READ"); e == nil {
		t.Fatal("missing FK accepted")
	}
	if s.hot.receiptHits.Load() != 0 {
		t.Fatal("failed receipt cached")
	}
	for range 2 {
		if e := s.saveReceiptHint(one.ID, "message", jid, "READ"); e != nil {
			t.Fatal(e)
		}
	}
	if s.hot.receiptHits.Load() != 1 {
		t.Fatal("duplicate receipt should avoid only redundant SQL")
	}
	if e := s.saveReceiptHint(two.ID, "message", jid, "READ"); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		if e := s.saveReceiptHint(one.ID, "status", "status@broadcast", "READ"); e != nil {
			t.Fatal(e)
		}
	}
	if s.hot.receiptHits.Load() != 1 {
		t.Fatal("cross-tenant or cleanup-eligible status cached")
	}
	var count int
	if e := s.store.db.QueryRow("SELECT count(*) FROM message_updates").Scan(&count); e != nil || count != 3 {
		t.Fatal("authoritative SQL dedupe changed")
	}
	if b := want(t, s, "GET", "/metrics", adminKey, "", 200); !strings.Contains(string(b), "connect_go_cache_receipt_hits_total 1") {
		t.Fatal("cache metric missing")
	}
}
