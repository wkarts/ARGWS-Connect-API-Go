package connect

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"connect-api-go/internal/voip"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

func incomingFixture(t *testing.T, complete bool) (*waCallTracker, *trackedVoIPCall, types.BasicCallMeta, waBinary.Node) {
	t.Helper()
	tracker := newWACallTracker()
	peer := types.NewADJID("50000", 0, 3)
	meta := types.BasicCallMeta{From: peer, CallCreator: peer.ToNonAD(), CallID: "incomingTest", Timestamp: time.Now()}
	relay := waBinary.Node{Tag: "relay", Attrs: waBinary.Attrs{"uuid": "synthetic", "self_pid": "42", "peer_pid": "43"}, Content: []waBinary.Node{
		{Tag: "key", Content: "fixture-ice-password-12345"},
		{Tag: "token", Attrs: waBinary.Attrs{"id": "0"}, Content: []byte("fixture-token")},
		{Tag: "te2", Attrs: waBinary.Attrs{"token_id": "0", "relay_name": "fixture", "relay_id": "1", "c2r_rtt": "20"}, Content: []byte{1, 1, 1, 1, 13, 150}},
	}}
	children := []waBinary.Node{{Tag: "audio", Attrs: waBinary.Attrs{"enc": "opus", "rate": "16000"}}, {Tag: "encopt", Attrs: waBinary.Attrs{"keygen": "2"}}, {Tag: "enc", Attrs: waBinary.Attrs{"type": "msg"}, Content: []byte{3, 4, 5}}}
	if complete {
		children = append(children, relay)
	}
	offer := waBinary.Node{Tag: "offer", Attrs: waBinary.Attrs{"call-id": meta.CallID, "call-creator": meta.CallCreator}, Content: children}
	r, err := tracker.incoming(meta, &offer, types.JID{})
	if err != nil {
		t.Fatal(err)
	}
	offer.GetChildren()[2].Content.([]byte)[0] = 99 // retained copy is protected
	return tracker, r, meta, relay
}
func TestIncomingClaimRequiresCompleteCorrelatedRelay(t *testing.T) {
	tracker, r, meta, relay := incomingFixture(t, false)
	defer tracker.reset()
	if _, err := tracker.takeIncomingMedia(context.Background(), meta.CallID); !errors.Is(err, voip.ErrRelayUnavailable) {
		t.Fatal("incomplete offer accepted")
	}
	frame := waBinary.Node{Tag: "relaylatency", Attrs: waBinary.Attrs{"call-id": meta.CallID, "call-creator": meta.CallCreator}, Content: []waBinary.Node{{Tag: "te", Content: []byte{1, 1, 1, 1, 13, 150}}}}
	if tracker.observeIncomingRelay(meta, &frame) {
		t.Fatal("latency treated as auth relay")
	}
	frame.Tag = "transport"
	frame.Content = []waBinary.Node{relay}
	wrong := meta
	wrong.From = types.NewADJID("50000", 0, 4)
	if tracker.observeIncomingRelay(wrong, &frame) {
		t.Fatal("wrong device controls relay")
	}
	if !tracker.observeIncomingRelay(meta, &frame) {
		t.Fatal("matching full relay not retained")
	}
	if tracker.observeIncomingRelay(meta, &frame) {
		t.Fatal("complete relay overwritten")
	}
	c, err := tracker.takeIncomingMedia(context.Background(), meta.CallID)
	if err != nil || c.peer != meta.From || c.offer.GetChildren()[2].Content.([]byte)[0] != 3 {
		t.Fatalf("claim: %v", err)
	}
	defer c.ack.ClearSecrets()
	if r.call.Snapshot().State != voip.IncomingRinging {
		t.Fatal("claim answered call")
	}
	if _, err = tracker.takeIncomingMedia(context.Background(), meta.CallID); !errors.Is(err, voip.ErrTransition) {
		t.Fatal("competing local accept")
	}
	if !tracker.observe("terminate", meta) {
		t.Fatal("matching terminate not accepted")
	}
	select {
	case <-c.ctx.Done():
	default:
		t.Fatal("incoming setup not cancelled")
	}
	if err = tracker.markIncomingAccepted(c); err == nil {
		t.Fatal("late accept revived call")
	}
}
func TestIncomingControlAcceptanceOnlyAfterWrite(t *testing.T) {
	tracker, r, meta, _ := incomingFixture(t, true)
	defer tracker.reset()
	c, err := tracker.takeIncomingMedia(context.Background(), meta.CallID)
	if err != nil {
		t.Fatal(err)
	}
	defer c.ack.ClearSecrets()
	if err = inspectIncomingMedia(c.offer, false); err != nil {
		t.Fatal(err)
	}
	route := c.signal
	route.Peer = c.peer
	own := types.NewADJID("70000", 0, 2)
	var sent []string
	fake := func(ctx context.Context, n waBinary.Node) error {
		children := n.GetChildren()
		if len(children) != 1 {
			t.Fatal("invalid frame")
		}
		tag := children[0].Tag
		sent = append(sent, tag)
		if tag == "accept" && r.call.Snapshot().State != voip.IncomingRinging {
			t.Fatal("local accepted before wire")
		}
		if tag == "accept" {
			return errors.New("fixture write failed")
		}
		return nil
	}
	err = sendIncomingControl(c.ctx, route, c.ack, own, false, func() bool { return tracker.incomingAvailable(c) }, func() error { return tracker.markIncomingAccepted(c) }, fake)
	if err == nil || r.call.Snapshot().State != voip.IncomingRinging {
		t.Fatal("failed write accepted")
	}
	if !reflect.DeepEqual(sent, []string{"preaccept", "relaylatency", "mute_v2", "transport", "accept"}) {
		t.Fatalf("wrong sequence: %v", sent)
	}
	if tracker.finishIncomingMedia(c, nil, err) {
		t.Fatal("failed accept marked ready")
	}
	if _, err = tracker.takeIncomingMedia(context.Background(), meta.CallID); err == nil {
		t.Fatal("uncertain accept retried")
	}
}
func TestIncomingAcceptanceAndCompanionCancel(t *testing.T) {
	tracker, r, meta, _ := incomingFixture(t, true)
	defer tracker.reset()
	c, err := tracker.takeIncomingMedia(context.Background(), meta.CallID)
	if err != nil {
		t.Fatal(err)
	}
	defer c.ack.ClearSecrets()
	route := c.signal
	route.Peer = c.peer
	own := types.NewADJID("70000", 0, 2)
	var sent []string
	err = sendIncomingControl(c.ctx, route, c.ack, own, false, func() bool { return tracker.incomingAvailable(c) }, func() error { return tracker.markIncomingAccepted(c) }, func(_ context.Context, n waBinary.Node) error {
		tag := n.GetChildren()[0].Tag
		sent = append(sent, tag)
		return nil
	})
	if err != nil || r.call.Snapshot().State != voip.Connecting {
		t.Fatal("write succeeded without Connecting")
	}
	if r.call.Snapshot().State == voip.Active {
		t.Fatal("accept alone marked active")
	}
	tracker.reset()
	tracker, r, meta, _ = incomingFixture(t, true)
	defer tracker.reset()
	c, err = tracker.takeIncomingMedia(context.Background(), meta.CallID)
	if err != nil {
		t.Fatal(err)
	}
	defer c.ack.ClearSecrets()
	other := meta
	other.From = types.NewADJID("70000", 0, 1)
	bad := other
	bad.From = types.NewADJID("80000", 0, 1)
	if tracker.observeOwnCompanionAccept(bad, own, types.JID{}) {
		t.Fatal("other account cancelled")
	}
	if !tracker.observeOwnCompanionAccept(other, own, types.JID{}) {
		t.Fatal("other own device accepted elsewhere not handled")
	}
	if r.call.Snapshot().State != voip.Ended || r.call.Snapshot().Reason != "answered-elsewhere" || c.ctx.Err() == nil {
		t.Fatal("companion not cancelled")
	}
	event := nativeCallEventData(r.signal, r.call.Snapshot(), false)
	call, ok := event["call"].(Object)
	if !ok || event["action"] != "ended" || event["provider"] != "WHATSAPP-WHATSMEOW" || call["status"] != "answered_elsewhere" || call["terminal"] != true {
		t.Fatal("canonical companion event mismatch")
	}
	if call["stateData"].(Object)["acceptedAt"] != nil {
		t.Fatal("companion accept fabricated a local acceptance")
	}
}
