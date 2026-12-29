package connect

import (
	"connect-api-go/internal/voip"
	"context"
	"errors"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"reflect"
	"testing"
)

func TestNativeEndTargetsExactDevicesAndNoReplay(t *testing.T) {
	tracker, r, id, a, b := outgoingFixture(t)
	defer tracker.reset()
	if !tracker.bindOfferKey(id, [32]byte{1}) {
		t.Fatal("key")
	}
	claim, e := tracker.beginNativeEnd(id.Call, false)
	if e != nil || r.call.Snapshot().State != voip.Ended || len(claim.targets) != 2 || r.hasOfferKey {
		t.Fatal("end did not tear down")
	}
	var targets []types.JID
	e = sendNativeEnd(context.Background(), claim, "hangup", func(_ context.Context, n waBinary.Node) error {
		to, ok := n.Attrs["to"].(types.JID)
		if !ok || n.GetChildren()[0].Tag != "terminate" {
			t.Fatal("invalid termination")
		}
		targets = append(targets, to)
		if to == a {
			return errors.New("fixture network failure")
		}
		return nil
	})
	if e == nil || !reflect.DeepEqual(targets, []types.JID{a, b}) {
		t.Fatalf("failed/duplicate target: %v %v", targets, e)
	}
	if _, e = tracker.beginNativeEnd(id.Call, false); e == nil {
		t.Fatal("end replay permitted")
	}
}
func TestNativeDeclineAndSelectedEnd(t *testing.T) {
	tracker, r, meta, _ := incomingFixture(t, true)
	defer tracker.reset()
	claim, e := tracker.beginNativeEnd(meta.CallID, true)
	if e != nil || !claim.reject || r.call.Snapshot().State != voip.Ended {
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
	ot, _, id, a, _ := outgoingFixture(t)
	defer ot.reset()
	ot.acknowledge(id.Call, voip.RelayAck{}, nil)
	if !ot.observe("accept", types.BasicCallMeta{CallID: id.Call, CallCreator: id.Creator, From: a}) {
		t.Fatal("selected")
	}
	selected, e := ot.beginNativeEnd(id.Call, false)
	if e != nil || !reflect.DeepEqual(selected.targets, []types.JID{a}) {
		t.Fatal("ended wrong device")
	}
}
