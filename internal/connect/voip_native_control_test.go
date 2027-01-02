package connect

import (
	"connect-api-go/internal/voip"
	"context"
	"errors"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"
)

func TestNativeEndTargetsExactDevicesAndNoReplay(t *testing.T) {
	tracker, r, id, a, b := outgoingFixture(t)
	defer tracker.reset()
	if !tracker.bindOfferKey(id, [32]byte{1}) {
		t.Fatal("key")
	}
	claim, e := tracker.beginNativeEnd(id.Call, false)
	if e != nil || r.call.Snapshot().State == voip.Ended || len(claim.targets) != 3 || !r.ending {
		t.Fatal("end did not reserve exact targets before cleanup")
	}
	var targets []types.JID
	var mu sync.Mutex
	e = sendNativeEnd(context.Background(), claim, "hangup", func(_ context.Context, n waBinary.Node) error {
		to, ok := n.Attrs["to"].(types.JID)
		if !ok || n.GetChildren()[0].Tag != "terminate" {
			t.Fatal("invalid termination")
		}
		if _, hasReason := n.GetChildren()[0].Attrs["reason"]; hasReason {
			t.Error("normal termination carries invented reason")
		}
		mu.Lock()
		targets = append(targets, to)
		mu.Unlock()
		if to == a {
			return errors.New("fixture network failure")
		}
		return nil
	})
	sort.Slice(targets, func(i, j int) bool { return targets[i].String() < targets[j].String() })
	expected := []types.JID{a, b, id.Peer}
	sort.Slice(expected, func(i, j int) bool { return expected[i].String() < expected[j].String() })
	if !errors.Is(e, errEndUnconfirmed) || !reflect.DeepEqual(targets, expected) {
		t.Fatalf("failed/duplicate target: %v %v", targets, e)
	}
	if _, e = tracker.beginNativeEnd(id.Call, false); e == nil {
		t.Fatal("concurrent end replay permitted")
	}
	tracker.finishNativeEnd(claim, false)
	if r.call.Snapshot().State != voip.Ended || r.call.Snapshot().Reason != "termination-unconfirmed" || r.hasOfferKey {
		t.Fatal("local cleanup must follow signaling attempt")
	}
	if _, e = tracker.beginNativeEnd(id.Call, false); e == nil {
		t.Fatal("end replay permitted")
	}
}
func TestNativeDeclineAndSelectedEnd(t *testing.T) {
	tracker, r, meta, _ := incomingFixture(t, true)
	defer tracker.reset()
	claim, e := tracker.beginNativeEnd(meta.CallID, true)
	if e != nil || !claim.reject || r.call.Snapshot().State == voip.Ended {
		t.Fatal("ringing decline")
	}
	calls := 0
	e = sendNativeEnd(context.Background(), claim, "rejected", func(_ context.Context, n waBinary.Node) error {
		calls++
		if n.GetChildren()[0].Tag != "reject" || n.Attrs["to"] != meta.From.ToNonAD() {
			t.Fatal("incorrect reject route")
		}
		return nil
	})
	if e != nil || calls != 1 {
		t.Fatal("decline duplicate")
	}
	tracker.finishNativeEnd(claim, true)
	if r.call.Snapshot().State != voip.Ended {
		t.Fatal("decline cleanup")
	}

	ot, active, id, a, _ := outgoingFixture(t)
	defer ot.reset()
	ot.acknowledge(id.Call, voip.RelayAck{}, nil)
	if !ot.observe("accept", types.BasicCallMeta{CallID: id.Call, CallCreator: id.Creator, From: a}) {
		t.Fatal("selected")
	}
	if e = active.call.Transition("authenticated-media", id); e != nil {
		t.Fatal(e)
	}
	ot.now = func() time.Time { return active.call.Snapshot().ConnectedAt.Add(42 * time.Second) }
	selected, e := ot.beginNativeEnd(id.Call, false)
	if e != nil || !reflect.DeepEqual(selected.targets, []types.JID{a}) {
		t.Fatal("ended wrong device")
	}
	if e = sendNativeEnd(context.Background(), selected, "hangup", func(_ context.Context, n waBinary.Node) error {
		c := n.GetChildren()[0]
		if c.Attrs["duration"] != "42000" || c.Attrs["audio_duration"] != "42000" || c.Attrs["reason"] != nil {
			return errors.New("wrong termination wire")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	ot.finishNativeEnd(selected, true)
}
