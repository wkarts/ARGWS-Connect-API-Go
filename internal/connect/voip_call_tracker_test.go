package connect

import (
	"testing"
	"time"

	"connect-api-go/internal/voip"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

func TestNativeCallTrackerMultideviceCorrelation(t *testing.T) {
	tracker := newWACallTracker()
	own := types.NewJID("10000", types.HiddenUserServer)
	ownPN := types.NewJID("10000", types.DefaultUserServer)
	peer := types.NewJID("20000", types.DefaultUserServer)
	a := types.NewADJID("20000", 0, 1)
	b := types.NewADJID("20000", 0, 2)
	other := types.NewADJID("30000", 0, 1)
	signal := voip.SignalID{Call: "call1", Creator: own, Peer: peer}
	frame := waBinary.Node{Tag: "call", Attrs: waBinary.Attrs{"to": peer}, Content: []waBinary.Node{{Tag: "offer", Attrs: waBinary.Attrs{"call-id": "call1", "call-creator": own}, Content: []waBinary.Node{{Tag: "destination", Content: []waBinary.Node{{Tag: "to", Attrs: waBinary.Attrs{"jid": a}}, {Tag: "to", Attrs: waBinary.Attrs{"jid": b}}}}}}}}
	r, err := tracker.outgoing(signal, frame, true, ownPN)
	if err != nil {
		t.Fatal(err)
	}
	meta := func(from, creator types.JID) types.BasicCallMeta {
		return types.BasicCallMeta{From: from, CallCreator: creator, CallID: "call1"}
	}
	if tracker.observe("preaccept", meta(other, own)) || tracker.observe("accept", meta(a, other)) {
		t.Fatal("unrelated account accepted")
	}
	if !tracker.observe("preaccept", meta(a, ownPN)) || r.call.Snapshot().State != voip.Initiating {
		t.Fatal("preaccept advanced state")
	}
	if !tracker.observe("accept", meta(b, own)) || r.call.Snapshot().State != voip.Initiating {
		t.Fatal("accept before ACK should wait")
	}
	tracker.acknowledge("call1", voip.RelayAck{}, nil)
	if r.call.Snapshot().State != voip.Connecting || r.selectedDevice != b {
		t.Fatal("accepted device not selected")
	}
	if tracker.observe("terminate", meta(a, own)) || tracker.observe("accept", meta(a, own)) {
		t.Fatal("other device took over")
	}
	if !tracker.observe("transport", meta(b, own)) || r.call.Snapshot().State != voip.Connecting {
		t.Fatal("transport alone reported active")
	}
	if !tracker.observe("terminate", meta(b, own)) || r.call.Snapshot().State != voip.Ended {
		t.Fatal("matching termination not applied")
	}
	tracker.reset()
	if len(tracker.calls) != 0 {
		t.Fatal("client generation did not clear call state")
	}
}
func TestNativeCallTrackerIncomingAliasAndGroup(t *testing.T) {
	tracker := newWACallTracker()
	pn := types.NewJID("50000", types.DefaultUserServer)
	lid := types.NewJID("60000", types.HiddenUserServer)
	offer := waBinary.Node{Tag: "offer", Attrs: waBinary.Attrs{"call-id": "i1", "call-creator": lid}, Content: []waBinary.Node{{Tag: "video"}}}
	meta := types.BasicCallMeta{From: pn, CallCreator: lid, CallCreatorAlt: pn, CallID: "i1"}
	if _, e := tracker.incoming(meta, &offer, types.JID{}); e == nil {
		t.Fatal("unchecked alias accepted")
	}
	meta.GroupJID = types.NewJID("123", types.GroupServer)
	if _, e := tracker.incoming(meta, &offer, pn); e == nil {
		t.Fatal("group call accepted as individual")
	}
	meta.GroupJID = types.JID{}
	r, e := tracker.incoming(meta, &offer, pn)
	if e != nil || r.call.Snapshot().State != voip.IncomingRinging || !r.call.Snapshot().Video {
		t.Fatalf("incoming not tracked: %v", e)
	}
	if tracker.observe("accept", meta) {
		t.Fatal("incoming peer event treated as local accept")
	}
	if _, e := tracker.incoming(meta, &offer, pn); e == nil {
		t.Fatal("duplicate accepted")
	}
	if !tracker.observe("terminate", meta) || r.call.Snapshot().State != voip.Ended {
		t.Fatal("matching incoming termination failed")
	}
}
func TestIncomingOfferBound(t *testing.T) {
	node := waBinary.Node{Tag: "offer", Content: make([]byte, (1<<20)+1)}
	if boundedOffer(node) {
		t.Fatal("large raw offer retained")
	}
	tracker := newWACallTracker()
	now := time.Unix(500, 0)
	tracker.now = func() time.Time { return now }
	peer := types.NewJID("50000", types.DefaultUserServer)
	meta := types.BasicCallMeta{From: peer, CallCreator: peer, CallID: "stale"}
	offer := waBinary.Node{Tag: "offer", Attrs: waBinary.Attrs{"call-id": "stale", "call-creator": peer}}
	if _, err := tracker.incoming(meta, &offer, types.JID{}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(voipOfferRetention + time.Second)
	tracker.mu.Lock()
	tracker.prune()
	n := len(tracker.calls)
	tracker.mu.Unlock()
	if n != 0 {
		t.Fatal("expired offer retained")
	}
}

func TestExplicitRemoteDeclineStopsRingingWhileBusyIsPerDevice(t *testing.T) {
	for _, event := range []string{"reject", "reject-busy", "reject-unavailable"} {
		t.Run(event, func(t *testing.T) {
			tracker, r, id, a, b := outgoingFixture(t)
			tracker.acknowledge(id.Call, voip.RelayAck{}, nil)
			meta := func(d types.JID) types.BasicCallMeta {
				return types.BasicCallMeta{From: d, CallCreator: id.Creator, CallID: id.Call}
			}
			if !tracker.observe(event, meta(a)) {
				t.Fatal("verified reject refused")
			}
			if event == "reject" {
				if r.call.Snapshot().State != voip.Ended || r.call.Snapshot().Reason != "rejected" {
					t.Fatal("explicit decline must stop ringing at once")
				}
				if tracker.observe("accept", meta(b)) {
					t.Fatal("late accept resurrected ended call")
				}
			} else {
				if r.call.Snapshot().State != voip.Ringing {
					t.Fatal("single companion's busy/unavailable must not end call")
				}
				if !tracker.observe(event, meta(b)) || r.call.Snapshot().State != voip.Ended {
					t.Fatal("all offered devices rejected, should be terminal")
				}
			}
		})
	}
}
