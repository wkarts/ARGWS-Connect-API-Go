package connect

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"connect-api-go/internal/voip"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

func offerFixture(id string) waBinary.Node {
	return waBinary.Node{Tag: "call", Attrs: waBinary.Attrs{"id": id}, Content: []waBinary.Node{{Tag: "offer", Attrs: waBinary.Attrs{"call-id": "call1"}}}}
}
func responseFixture(id string) *waBinary.Node {
	return &waBinary.Node{Tag: "ack", Attrs: waBinary.Attrs{"id": id, "class": "call", "type": "offer", "call-id": "call1"}, Content: []waBinary.Node{{Tag: "relay", Content: []waBinary.Node{
		{Tag: "key", Content: "synthetic-relay-key-fixture-only"},
		{Tag: "token", Content: []byte("synthetic-relay-token")},
		{Tag: "te2", Content: []byte{1, 1, 1, 1, 13, 150}},
	}}}}
}
func waitGateEmpty(t *testing.T, g *offerAckGate) {
	t.Helper()
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		g.mu.Lock()
		n := len(g.outstanding)
		g.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("outstanding waiter not drained")
}
func TestOfferAckGateExactCorrelation(t *testing.T) {
	g := newOfferAckGate(context.Background(), 2)
	defer g.close()
	ch := make(chan *waBinary.Node, 1)
	waited, sent := false, 0
	wait := func(id string) <-chan *waBinary.Node {
		if id != "request1" {
			t.Fatal(id)
		}
		waited = true
		return ch
	}
	send := func(_ context.Context, node waBinary.Node) error {
		if !waited {
			t.Fatal("send before registration")
		}
		sent++
		ch <- responseFixture("request1")
		return nil
	}
	result, err := g.awaitOffer(context.Background(), offerFixture("request1"), "call1", wait, send)
	if err != nil || len(result.Candidates) != 1 || sent != 1 {
		t.Fatalf("correlation failed %v", err)
	}
	waitGateEmpty(t, g)
	badSend := func(context.Context, waBinary.Node) error { ch <- responseFixture("wrong"); return nil }
	if _, err = g.awaitOffer(context.Background(), offerFixture("request1"), "call1", wait, badSend); !errors.Is(err, voip.ErrRelayAck) {
		t.Fatal("mismatched ACK accepted")
	}
	waitGateEmpty(t, g)
}
func TestOfferAckGateLateAckAndBoundedNativeWaiters(t *testing.T) {
	g := newOfferAckGate(context.Background(), 2)
	defer g.close()
	var mu sync.Mutex
	chs := map[string]chan *waBinary.Node{}
	waits := 0
	wait := func(id string) <-chan *waBinary.Node {
		mu.Lock()
		defer mu.Unlock()
		waits++
		ch := make(chan *waBinary.Node, 1)
		chs[id] = ch
		return ch
	}
	for i := 0; i < 2; i++ {
		id := fmt.Sprintf("request%d", i)
		ctx, cancel := context.WithCancel(context.Background())
		_, err := g.awaitOffer(ctx, offerFixture(id), "call1", wait, func(context.Context, waBinary.Node) error { cancel(); return nil })
		if !errors.Is(err, errOfferUncertain) {
			t.Fatalf("expected uncertain: %v", err)
		}
	}
	if _, err := g.awaitOffer(context.Background(), offerFixture("request3"), "call1", wait, func(context.Context, waBinary.Node) error { t.Fatal("capacity still sent offer"); return nil }); !errors.Is(err, errOfferCapacity) {
		t.Fatal("limit failed")
	}
	if waits != 2 {
		t.Fatal("unexpected native registration")
	}
	// These late ACKs must be safely drained without a panic or a fabricated
	// result for the already timed-out caller.
	chs["request0"] <- responseFixture("request0")
	chs["request1"] <- &waBinary.Node{Tag: "xmlstreamend"}
	waitGateEmpty(t, g)
	_, err := g.awaitOffer(context.Background(), offerFixture("new"), "call1", wait, func(context.Context, waBinary.Node) error { return errors.New("write uncertain") })
	if !errors.Is(err, errOfferUncertain) {
		t.Fatal("send failure misclassified")
	}
	g.close()
	waitGateEmpty(t, g)
}
func TestOfferAckGateRejectDuplicate(t *testing.T) {
	g := newOfferAckGate(context.Background(), 2)
	defer g.close()
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan *waBinary.Node, 1)
	wait := func(string) <-chan *waBinary.Node { return ch }
	_, err := g.awaitOffer(ctx, offerFixture("request1"), "call1", wait, func(context.Context, waBinary.Node) error { cancel(); return nil })
	if !errors.Is(err, errOfferUncertain) {
		t.Fatal(err)
	}
	if _, err = g.awaitOffer(context.Background(), offerFixture("request1"), "call1", wait, func(context.Context, waBinary.Node) error { t.Fatal("duplicate sent"); return nil }); !errors.Is(err, voip.ErrSignal) {
		t.Fatal("duplicate request accepted")
	}
	ch <- responseFixture("request1")
	waitGateEmpty(t, g)
}

func TestEndAckExactCorrelationAndNoAutomaticReplay(t *testing.T) {
	id := voip.SignalID{Call: "end-fixture", Creator: types.NewJID("1", types.DefaultUserServer), Peer: types.NewJID("2", types.DefaultUserServer)}
	for _, kind := range []string{"valid", "without-type", "wrong", "error", "timeout"} {
		g := newOfferAckGate(context.Background(), 2)
		frame, e := voip.BuildNormalTerminate(id, nil)
		if e != nil {
			t.Fatal(e)
		}
		requestID := frame.Attrs["id"]
		native := make(chan *waBinary.Node, 1)
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		sent := 0
		e = g.awaitEnd(ctx, frame, func(s string) <-chan *waBinary.Node {
			if s != requestID {
				t.Fatal("wrong waiter")
			}
			return native
		}, func(_ context.Context, _ waBinary.Node) error {
			sent++
			n := waBinary.Node{Tag: "ack", Attrs: waBinary.Attrs{"id": requestID, "class": "call", "type": "terminate", "call-id": id.Call}}
			switch kind {
			case "without-type":
				delete(n.Attrs, "type")
			case "wrong":
				n.Attrs["type"] = "offer"
			case "error":
				n.Attrs["error"] = "500"
			case "timeout":
				return nil
			}
			native <- &n
			return nil
		})
		cancel()
		if sent != 1 || ((kind == "valid" || kind == "without-type") && e != nil) || ((kind != "valid" && kind != "without-type") && !errors.Is(e, errEndUnconfirmed)) {
			t.Fatalf("%s sent=%d err=%v", kind, sent, e)
		}
		if kind == "timeout" {
			native <- &waBinary.Node{Tag: "ack", Attrs: waBinary.Attrs{"id": requestID, "class": "call", "type": "terminate"}}
		}
		waitGateEmpty(t, g)
		g.close()
	}
}

func TestEndDoesNotSuppressWriteWhenAckBudgetIsFull(t *testing.T) {
	g := newOfferAckGate(context.Background(), 1)
	defer g.close()
	g.outstanding["previous-offer"] = struct{}{}
	id := voip.SignalID{Call: "end-fixture", Creator: types.NewJID("1", types.DefaultUserServer), Peer: types.NewJID("2", types.DefaultUserServer)}
	frame, _ := voip.BuildNormalTerminate(id, nil)
	sent := 0
	err := g.awaitEnd(context.Background(), frame, func(string) <-chan *waBinary.Node { t.Fatal("reserved beyond budget"); return nil }, func(context.Context, waBinary.Node) error { sent++; return nil })
	if sent != 1 || !errors.Is(err, errEndUnconfirmed) {
		t.Fatalf("critical end suppressed: %d %v", sent, err)
	}
}
