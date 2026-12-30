package connect

import (
	"context"
	"encoding/json"
	"go.mau.fi/whatsmeow/types/events"
	"strings"
	"sync"
	"testing"
	"time"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

func TestNativeCallEventsOrderedAndRetired(t *testing.T) {
	// Hold the consumer to prove transitions themselves never wait on the sink.
	release := make(chan struct{})
	started := make(chan struct{})
	var events []Event
	q := newCallEventQueue(func(e Event) {
		if len(events) == 0 {
			close(started)
			<-release
		}
		events = append(events, e)
	})
	tracker := newWACallTracker()
	tracker.observeEvent = q.enqueue
	peer := types.NewADJID("50000", 0, 3)
	meta := types.BasicCallMeta{CallID: "ordered", From: peer, CallCreator: peer.ToNonAD(), Timestamp: time.Now()}
	offer := waBinary.Node{Tag: "offer", Attrs: waBinary.Attrs{"call-id": meta.CallID, "call-creator": meta.CallCreator}, Content: []waBinary.Node{{Tag: "enc", Content: []byte("private-fixture")}}}
	r, err := tracker.incoming(meta, &offer, types.EmptyJID)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err = tracker.incoming(meta, &offer, types.EmptyJID); err == nil {
		t.Fatal("duplicate accepted")
	}
	for _, step := range []string{"local-accepted", "authenticated-media", "mute", "mute", "unmute"} {
		if err = r.call.Transition(step, r.signal); err != nil {
			t.Fatal(err)
		}
	}
	tracker.retire()
	if _, err = tracker.incoming(meta, &offer, types.EmptyJID); err == nil {
		t.Fatal("retired generation accepted stale offer")
	}
	if err = r.call.Transition("authenticated-media", r.signal); err == nil {
		t.Fatal("retired call revived")
	}
	close(release)
	q.close()
	want := []string{"incoming", "state", "state", "state", "state", "ended"}
	states := []string{"incoming_ringing", "connecting", "active", "active", "active", "ended"}
	if len(events) != len(want) {
		t.Fatalf("event count %d", len(events))
	}
	for i, e := range events {
		data := e.Data.(Object)
		call := data["call"].(Object)
		if e.Name != "call" || data["action"] != want[i] || call["state"] != states[i] || call["callId"] != meta.CallID {
			t.Fatalf("event %d: %#v", i, data)
		}
		raw, _ := json.Marshal(data)
		if strings.Contains(string(raw), "private-fixture") {
			t.Fatal("private signaling leaked")
		}
	}
	last := events[len(events)-1].Data.(Object)["call"].(Object)
	if last["terminal"] != true || last["status"] != "failed" {
		t.Fatalf("terminal %#v", last)
	}
}

func TestNativeCALLHandlerSuppressesLegacyDuplicate(t *testing.T) {
	var mu sync.Mutex
	var received []Event
	emit := func(e Event) { mu.Lock(); defer mu.Unlock(); received = append(received, e) }
	q := newCallEventQueue(emit)
	tr := newWACallTracker()
	tr.observeEvent = q.enqueue
	w := &WA{ctx: context.Background(), generation: 1, voipCalls: tr, callEvents: q, calls: map[string]types.BasicCallMeta{}, emit: emit, settings: Object{}}
	peer := types.NewADJID("50001", 0, 3)
	m := types.BasicCallMeta{CallID: "native", From: peer, CallCreator: peer.ToNonAD(), Timestamp: time.Now()}
	frame := waBinary.Node{Tag: "offer", Attrs: waBinary.Attrs{"call-id": m.CallID, "call-creator": m.CallCreator}}
	offer := &events.CallOffer{BasicCallMeta: m, Data: &frame}
	w.handle(nil, 1, offer)
	w.handle(nil, 1, offer)
	end := &events.CallTerminate{BasicCallMeta: m, Reason: "hangup"}
	w.handle(nil, 1, end)
	w.handle(nil, 1, end)
	w.handle(nil, 1, offer) // stale repeated offer after termination
	tr.retire()
	q.close()
	public := []Event{}
	diagnostics := []Event{}
	for _, e := range received {
		if e.Name == "call" {
			public = append(public, e)
		} else if e.Name == "internal.call.diagnostic" {
			diagnostics = append(diagnostics, e)
		} else {
			t.Fatal("unexpected event")
		}
	}
	if len(public) != 2 || len(diagnostics) != 1 {
		t.Fatalf("expected two public events and one internal diagnostic; got %d/%d", len(public), len(diagnostics))
	}
	for n, action := range []string{"incoming", "ended"} {
		if public[n].Data.(Object)["action"] != action {
			t.Fatal("legacy or reordered event")
		}
	}
	record := diagnostics[0].Data.(Object)
	if record["phase"] != "remote-terminate" || record["reason"] != "hangup" {
		t.Fatal("missing sanitized termination reason")
	}

	// With native mode off, preserve the original flat signaling payload.
	received = nil
	w.callEvents = nil
	w.voipCalls = newWACallTracker()
	w.handle(nil, 1, offer)
	w.handle(nil, 1, end)
	w.voipCalls.retire()
	if len(received) != 2 || received[0].Data.(Object)["status"] != "offer" || received[1].Data.(Object)["status"] != "terminated" {
		t.Fatal("legacy behavior changed")
	}
}

func TestNativeCALLEventUsesExistingWebhookQueue(t *testing.T) {
	s, _ := setup(t)
	// Stop outbound processing before creating synthetic events: no network.
	s.cancel()
	s.wg.Wait()
	create(t, s, "native-calls", "native-fixture-token")
	i, err := s.store.Get("native-calls")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.store.SetWebhook(i.ID, Webhook{Enabled: true, URL: "https://fixture.invalid/webhooks", ByEvents: true, Events: []string{"CALL"}}); err != nil {
		t.Fatal(err)
	}
	q := newCallEventQueue(func(e Event) { s.event(i, e) })
	tr := newWACallTracker()
	tr.observeEvent = q.enqueue
	p := types.NewADJID("50002", 0, 3)
	m := types.BasicCallMeta{CallID: "fixture-call", From: p, CallCreator: p.ToNonAD(), Timestamp: time.Now()}
	f := waBinary.Node{Tag: "offer", Attrs: waBinary.Attrs{"call-id": m.CallID, "call-creator": m.CallCreator}}
	if _, err = tr.incoming(m, &f, types.EmptyJID); err != nil {
		t.Fatal(err)
	}
	if !tr.observe("terminate", m) {
		t.Fatal("terminate not applied")
	}
	tr.retire()
	q.close()
	rows, err := s.store.db.Query("SELECT payload FROM outbox WHERE url=? ORDER BY id", "https://fixture.invalid/webhooks/call")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var actions []string
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var payload Object
		if err = json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatal(err)
		}
		data := payload["data"].(map[string]any)
		if payload["event"] != "call" || payload["instance"] != "native-calls" || data["provider"] != "WHATSAPP-WHATSMEOW" {
			t.Fatal("mismatched event envelope")
		}
		actions = append(actions, data["action"].(string))
	}
	if len(actions) != 2 || actions[0] != "incoming" || actions[1] != "ended" || rows.Err() != nil {
		t.Fatalf("webhook order: %v", actions)
	}
}

func TestCallDiagnosticIsLocalAndSanitized(t *testing.T) {
	s, _ := setup(t)
	create(t, s, "diag-call", "token-diag-call")
	i, e := s.store.Get("diag-call")
	if e != nil {
		t.Fatal(e)
	}
	s.event(i, Event{Name: "internal.call.diagnostic", Data: Object{"callId": "fixture-call", "phase": "remote-terminate", "outcome": "ok", "reason": "hangup", "raw": "private-protocol-payload"}})
	var n int
	if e = s.store.db.QueryRow("SELECT count(*) FROM diagnostic_events WHERE code=?", "call.remote-terminate").Scan(&n); e != nil || n != 1 {
		t.Fatal("no local diagnostic", e)
	}
	var body string
	if e = s.store.db.QueryRow("SELECT body FROM diagnostic_events WHERE code=?", "call.remote-terminate").Scan(&body); e != nil || strings.Contains(body, "private-protocol-payload") || !strings.Contains(body, "hangup") {
		t.Fatal("unsafe or empty diagnostic")
	}
	s.event(i, Event{Name: "internal.call.diagnostic", Data: Object{"callId": "fixture-call", "phase": "media-initialization", "outcome": "failed", "video": true, "failureCode": "accept-video-codec", "raw": "private-protocol-payload"}})
	if e = s.store.db.QueryRow("SELECT body FROM diagnostic_events WHERE code=?", "call.media-initialization").Scan(&body); e != nil || !strings.Contains(body, `"video":true`) || !strings.Contains(body, "accept-video-codec") || strings.Contains(body, "private-protocol-payload") {
		t.Fatal("media modality diagnostic not sanitized", e)
	}
	if e = s.store.db.QueryRow("SELECT count(*) FROM outbox").Scan(&n); e != nil || n != 0 {
		t.Fatal("internal event escaped to webhook")
	}
}
