package connect

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// loadEngine replaces only the external WhatsApp transport. The actual HTTP,
// instance authorization, SQLite message history, ACK and event path stay active.
type loadEngine struct {
	fakeEngine
	seq atomic.Uint64
}

func (f *loadEngine) Send(_ context.Context, _ string, r Request) (Message, error) {
	id := fmt.Sprintf("load-%d", f.seq.Add(1))
	payload, err := json.Marshal(Object{"conversation": r.Text})
	if err != nil {
		return Message{}, err
	}
	return Message{Key: Object{"id": id, "remoteJid": "123456789@s.whatsapp.net", "fromMe": true}, Message: payload, Timestamp: time.Now().Unix(), MessageType: "conversation"}, nil
}

func TestSyntheticConcurrentInstances(t *testing.T) {
	if os.Getenv("CONNECT_LOAD_TEST") != "1" {
		t.Skip("set CONNECT_LOAD_TEST=1; no WhatsApp traffic")
	}
	const perInstance = 20
	for _, instances := range []int{100, 200, 500} {
		t.Run(fmt.Sprint(instances), func(t *testing.T) {
			s, err := newContractTestServer(t, t.TempDir(), adminKey, "", func(i Instance, emit func(Event)) (Engine, error) {
				return &loadEngine{fakeEngine: fakeEngine{state: "open", emit: emit}}, nil
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			})
			for i := 0; i < instances; i++ {
				create(t, s, fmt.Sprintf("load-%d", i), fmt.Sprintf("synthetic-token-%d", i))
			}
			// Spawn exactly one concurrent producer per simulated instance.
			latencies := make([]time.Duration, instances*perInstance)
			var failures atomic.Int64
			var wg sync.WaitGroup
			start := make(chan struct{})
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for i := 0; i < instances; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					path := fmt.Sprintf("/message/sendText/load-%d", i)
					token := fmt.Sprintf("synthetic-token-%d", i)
					for j := 0; j < perInstance; j++ {
						one := time.Now()
						status, _ := request(t, s, "POST", path, token, `{"number":"123456789","text":"synthetic workload"}`)
						latencies[i*perInstance+j] = time.Since(one)
						if status != 201 {
							failures.Add(1)
						}
					}
				}(i)
			}
			began := time.Now()
			close(start)
			wg.Wait()
			elapsed := time.Since(began)
			runtime.ReadMemStats(&after)
			if failures.Load() != 0 {
				t.Fatalf("%d requests failed", failures.Load())
			}
			var messages, acks, groups int
			if err := s.store.db.QueryRow("SELECT count(*) FROM messages").Scan(&messages); err != nil {
				t.Fatal(err)
			}
			if err := s.store.db.QueryRow("SELECT count(*) FROM message_updates WHERE status='SERVER_ACK'").Scan(&acks); err != nil {
				t.Fatal(err)
			}
			if err := s.store.db.QueryRow("SELECT count(*) FROM (SELECT instance_id FROM messages GROUP BY instance_id HAVING count(*)=?)", perInstance).Scan(&groups); err != nil {
				t.Fatal(err)
			}
			if messages != instances*perInstance || acks != messages || groups != instances {
				t.Fatalf("history mismatch: messages=%d acks=%d groups=%d", messages, acks, groups)
			}
			sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
			pct := func(p int) time.Duration { return latencies[(len(latencies)-1)*p/100] }
			t.Logf("instances=%d requests=%d elapsed=%s requests_per_sec=%.2f p50=%s p95=%s p99=%s heap_before_MiB=%.2f heap_after_MiB=%.2f messages=%d acks=%d verified_groups=%d",
				instances, messages, elapsed, float64(messages)/elapsed.Seconds(), pct(50), pct(95), pct(99), float64(before.HeapAlloc)/(1<<20), float64(after.HeapAlloc)/(1<<20), messages, acks, groups)
		})
	}
}
