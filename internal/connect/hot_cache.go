package connect

import (
	clist "container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// TTLCache is a process-local, bounded hot cache. It is never a source of
// truth for authentication, instance ownership, credentials or durable jobs.
type ttlItem[T any] struct {
	key     string
	value   T
	expires time.Time
}

type ttlCache[T any] struct {
	mu      sync.Mutex
	cap     int
	ttl     time.Duration
	now     func() time.Time
	entries map[string]*clist.Element
	lru     *clist.List
}

func newTTLCache[T any](max int, ttl time.Duration, now func() time.Time) *ttlCache[T] {
	return &ttlCache[T]{cap: max, ttl: ttl, now: now, entries: map[string]*clist.Element{}, lru: clist.New()}
}

func (c *ttlCache[T]) get(key string) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var zero T
	el, ok := c.entries[key]
	if !ok {
		return zero, false
	}
	v := el.Value.(ttlItem[T])
	if !c.now().Before(v.expires) {
		c.remove(el)
		return zero, false
	}
	c.lru.MoveToFront(el)
	return v.value, true
}
func (c *ttlCache[T]) put(key string, value T, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ttl <= 0 || ttl > c.ttl {
		ttl = c.ttl
	}
	if old := c.entries[key]; old != nil {
		c.remove(old)
	}
	for len(c.entries) >= c.cap {
		c.remove(c.lru.Back())
	}
	c.entries[key] = c.lru.PushFront(ttlItem[T]{key, value, c.now().Add(ttl)})
}
func (c *ttlCache[T]) remove(el *clist.Element) {
	if el == nil {
		return
	}
	delete(c.entries, el.Value.(ttlItem[T]).key)
	c.lru.Remove(el)
}

const countsTTL = 5 * time.Second
const receiptTTL = 30 * time.Minute

type statSnapshot struct {
	Values []int64
	Until  int64
}

type hotCache struct {
	counts      *ttlCache[statSnapshot]
	receipts    *ttlCache[bool]
	namespace   string
	now         func() time.Time
	hits        atomic.Uint64
	misses      atomic.Uint64
	receiptHits atomic.Uint64
}

func newHotCache(now func() time.Time) *hotCache {
	return &hotCache{counts: newTTLCache[statSnapshot](2048, countsTTL, now), receipts: newTTLCache[bool](8192, receiptTTL, now), namespace: uuid.NewString(), now: now}
}
func (c *hotCache) key(kind string, parts ...string) string {
	// Never expose instance IDs, phone numbers or message keys in cache
	// names: random per-runtime namespace and salted hash of the tuple.
	raw, _ := json.Marshal(parts)
	return "connect-api-go:" + c.namespace + ":" + kind + ":" + digest(c.namespace+string(raw))
}
func (c *hotCache) snapshot(_ context.Context, key string, n int, load func() ([]int64, error)) ([]int64, error) {
	if c == nil {
		return load()
	}
	if v, ok := c.counts.get(key); ok && c.now().UnixMilli() < v.Until {
		c.hits.Add(1)
		return append([]int64(nil), v.Values...), nil
	}
	c.misses.Add(1)
	values, e := load()
	if e != nil {
		return nil, e
	}
	if len(values) != n {
		return nil, errors.New("unexpected numeric snapshot size")
	}
	for _, v := range values {
		if v < 0 {
			return nil, errors.New("invalid negative count")
		}
	}
	snap := statSnapshot{Values: append([]int64(nil), values...), Until: c.now().Add(countsTTL).UnixMilli()}
	c.counts.put(key, snap, countsTTL)
	return values, nil
}
func (s *Server) cachedMessageCount(ctx context.Context, i string) int {
	load := func() ([]int64, error) {
		var n int64
		e := s.store.db.QueryRow("SELECT count(*) FROM messages WHERE instance_id=?", i).Scan(&n)
		return []int64{n}, e
	}
	key := ""
	if s.hot != nil {
		key = s.hot.key("message-count", i)
	}
	v, e := s.hot.snapshot(ctx, key, 1, load)
	if e != nil {
		return 0
	} // retain the legacy Count error contract; never cache failure
	return int(v[0])
}
func (s *Server) saveReceiptHint(instance, id, jid, status string) error {
	// A confirmed SQL insert/unique-key no-op allows avoiding identical
	// redundant persistence ONLY for the process lifetime, not event delivery.
	// Status cleanup can delete these rows; status/broadcast must stay SQL.
	if s.hot == nil || jid == "status@broadcast" || id == "" || jid == "" || status == "" {
		return s.store.SaveUpdate(instance, id, jid, status)
	}
	key := s.hot.key("receipt", instance, id, jid, status)
	if _, ok := s.hot.receipts.get(key); ok {
		s.hot.receiptHits.Add(1)
		return nil
	}
	if e := s.store.SaveUpdate(instance, id, jid, status); e != nil {
		return e
	}
	s.hot.receipts.put(key, true, receiptTTL)
	return nil
}
func (c *hotCache) metrics() string {
	if c == nil {
		return ""
	}
	return fmt.Sprintf("# TYPE connect_go_cache_hits_total counter\nconnect_go_cache_hits_total %d\n# TYPE connect_go_cache_misses_total counter\nconnect_go_cache_misses_total %d\n# TYPE connect_go_cache_receipt_hits_total counter\nconnect_go_cache_receipt_hits_total %d\n", c.hits.Load(), c.misses.Load(), c.receiptHits.Load())
}
