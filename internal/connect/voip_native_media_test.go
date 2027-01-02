package connect

import (
	"context"
	"errors"
	"testing"
	"time"

	"connect-api-go/internal/voip"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

func outgoingFixture(t *testing.T) (*waCallTracker, *trackedVoIPCall, voip.SignalID, types.JID, types.JID) {
	t.Helper()
	tracker := newWACallTracker()
	own := types.NewJID("10000", types.DefaultUserServer)
	peer := types.NewJID("20000", types.DefaultUserServer)
	a, b := types.NewADJID("20000", 0, 1), types.NewADJID("20000", 0, 2)
	id := voip.SignalID{Call: "media1", Creator: own, Peer: peer}
	frame := waBinary.Node{Tag: "call", Attrs: waBinary.Attrs{"to": peer}, Content: []waBinary.Node{{Tag: "offer", Attrs: waBinary.Attrs{"call-id": id.Call, "call-creator": own}, Content: []waBinary.Node{{Tag: "destination", Content: []waBinary.Node{{Tag: "to", Attrs: waBinary.Attrs{"jid": a}}, {Tag: "to", Attrs: waBinary.Attrs{"jid": b}}}}}}}}
	r, e := tracker.outgoing(id, frame, false, types.JID{})
	if e != nil {
		t.Fatal(e)
	}
	return tracker, r, id, a, b
}
func TestNativeMediaClaimWaitsAcceptAndAck(t *testing.T) {
	tracker, r, id, a, b := outgoingFixture(t)
	key := [32]byte{5, 8, 9}
	if !tracker.bindOfferKey(id, key) || tracker.bindOfferKey(id, key) {
		t.Fatal("offer key ownership")
	}
	meta := func(from types.JID) types.BasicCallMeta {
		return types.BasicCallMeta{CallID: id.Call, CallCreator: id.Creator, From: from, Timestamp: time.Now()}
	}
	if _, ok := tracker.takeOutgoingMedia(context.Background(), id.Call); ok {
		t.Fatal("claimed before accept/ack")
	}
	wire, e := voip.BuildAccept(voip.SignalID{Call: id.Call, Creator: id.Creator, Peer: a}, false)
	if e != nil {
		t.Fatal(e)
	}
	n := wire.GetChildren()[0]
	n.Content = append(n.GetChildren(), waBinary.Node{Tag: "enc", Attrs: waBinary.Attrs{"type": "msg"}, Content: []byte{1, 2, 3}})
	if !tracker.observeAccept(meta(a), &n) {
		t.Fatal("accept before ack lost")
	}
	if tracker.observeAccept(meta(b), &n) {
		t.Fatal("other accept overwrote chosen device")
	}
	if tracker.observe("terminate", meta(b)) || tracker.observe("reject", meta(b)) {
		t.Fatal("unselected device interrupted deferred accept")
	}
	if _, ok := tracker.takeOutgoingMedia(context.Background(), id.Call); ok {
		t.Fatal("media before correlated ack")
	}
	// Retained node must not alias mutable event bytes.
	n.GetChildren()[len(n.GetChildren())-1].Content.([]byte)[0] = 99
	tracker.acknowledge(id.Call, voip.RelayAck{}, nil)
	claim, ok := tracker.takeOutgoingMedia(context.Background(), id.Call)
	if !ok || claim.peer != a || claim.key != key || r.hasOfferKey || r.offerKey != ([32]byte{}) || r.call.Snapshot().State != voip.Connecting {
		t.Fatal("claim incorrect")
	}
	if claim.accept.GetChildren()[len(claim.accept.GetChildren())-1].Content.([]byte)[0] != 1 {
		t.Fatal("accept bytes overwritten")
	}
	if _, ok = tracker.takeOutgoingMedia(context.Background(), id.Call); ok {
		t.Fatal("double media start")
	}
	if tracker.observe("terminate", meta(b)) {
		t.Fatal("wrong device terminated call")
	}
	if !tracker.observe("terminate", meta(a)) {
		t.Fatal("matching terminate not applied")
	}
	select {
	case <-claim.ctx.Done():
	default:
		t.Fatal("termination did not cancel setup")
	}
	if tracker.finishOutgoingMedia(claim, nil, errors.New("fixture failure")) {
		t.Fatal("late media accepted")
	}
	if r.call.Snapshot().State != voip.Ended {
		t.Fatal("terminated state overwritten")
	}
}
func TestUncertainOfferClearsMediaSecrets(t *testing.T) {
	tracker, r, id, a, _ := outgoingFixture(t)
	if !tracker.bindOfferKey(id, [32]byte{1}) {
		t.Fatal("key")
	}
	tracker.acknowledge(id.Call, voip.RelayAck{}, errors.New("timeout"))
	if r.hasOfferKey || r.offerKey != ([32]byte{}) {
		t.Fatal("uncertain offer key retained")
	}
	node, _ := voip.BuildAccept(voip.SignalID{Call: id.Call, Creator: id.Creator, Peer: a}, false)
	n := node.GetChildren()[0]
	if tracker.observeAccept(types.BasicCallMeta{From: a, CallCreator: id.Creator, CallID: id.Call}, &n) {
		t.Fatal("late accept of uncertain offer")
	}
}
func TestInspectMediaAcceptNoSilentKeyFallback(t *testing.T) {
	id := voip.SignalID{Call: "1", Creator: types.NewJID("1", types.DefaultUserServer), Peer: types.NewJID("2", types.DefaultUserServer)}
	wire, _ := voip.BuildAccept(id, true)
	n := wire.GetChildren()[0]
	if encrypted, e := inspectAcceptMedia(n, true); e != nil || encrypted {
		t.Fatal("v2 no separate key rejected")
	}
	cipher := waBinary.Node{Tag: "enc", Content: []byte{9}}
	target := waBinary.Node{Tag: "to", Content: []waBinary.Node{cipher}}
	n.Content = append(n.GetChildren(), waBinary.Node{Tag: "destination", Content: []waBinary.Node{target}})
	if encrypted, e := inspectAcceptMedia(n, true); e != nil || !encrypted {
		t.Fatal("encrypted envelope not detected")
	}
	n.Content = []waBinary.Node{{Tag: "audio", Attrs: waBinary.Attrs{"enc": "opus", "rate": "16000"}}}
	if _, e := inspectAcceptMedia(n, false); e == nil {
		t.Fatal("missing keygen accepted")
	}
}

func TestMediaOfferExpiryAndSelectedReject(t *testing.T) {
	tracker, r, id, a, _ := outgoingFixture(t)
	if !tracker.bindOfferKey(id, [32]byte{1}) {
		t.Fatal("key")
	}
	tracker.now = func() time.Time { return r.created.Add(voipOfferRetention + time.Second) }
	tracker.mu.Lock()
	tracker.prune()
	tracker.mu.Unlock()
	if r.hasOfferKey || r.offerKey != ([32]byte{}) || r.mediaExpiry != nil {
		t.Fatal("expired key retained")
	}
	tracker, r, id, a, _ = outgoingFixture(t)
	if !tracker.bindOfferKey(id, [32]byte{2}) {
		t.Fatal("key")
	}
	node, _ := voip.BuildAccept(voip.SignalID{Call: id.Call, Creator: id.Creator, Peer: a}, false)
	n := node.GetChildren()[0]
	meta := types.BasicCallMeta{CallID: id.Call, CallCreator: id.Creator, From: a, Timestamp: time.Now()}
	tracker.acknowledge(id.Call, voip.RelayAck{}, nil)
	if !tracker.observeAccept(meta, &n) {
		t.Fatal("accept")
	}
	claim, ok := tracker.takeOutgoingMedia(context.Background(), id.Call)
	if !ok {
		t.Fatal("claim")
	}
	if !tracker.observe("reject", meta) || r.call.Snapshot().State != voip.Ended {
		t.Fatal("reject after accept not ended")
	}
	select {
	case <-claim.ctx.Done():
	default:
		t.Fatal("dial not cancelled")
	}
}

func TestOutgoingEarlyRegistrationAndInitialClaim(t *testing.T) {
	tracker, r, id, a, _ := outgoingFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job, offered := tracker.reserveEarly(ctx, id.Call)
	if job == nil || len(offered) != 2 {
		t.Fatal("early relay not reserved")
	}
	if second, _ := tracker.reserveEarly(ctx, id.Call); second != nil {
		t.Fatal("duplicate early relay")
	}
	tracker.acknowledge(id.Call, voip.RelayAck{}, nil)
	meta := types.BasicCallMeta{From: a, CallCreator: id.Creator, CallID: id.Call}
	if !tracker.observe("preaccept", meta) {
		t.Fatal("preaccept not correlated")
	}
	if _, _, _, ok := tracker.takeInitialSignal(id.Call); !ok {
		t.Fatal("missing initial signaling")
	}
	if _, _, _, ok := tracker.takeInitialSignal(id.Call); ok {
		t.Fatal("initial signaling duplicate")
	}
	if r.call.Snapshot().State != voip.Ringing {
		t.Fatal("provisional relay declared media active")
	}
	if !tracker.observe("terminate", meta) {
		t.Fatal("termination not observed")
	}
	select {
	case <-job.ctx.Done():
	default:
		t.Fatal("relay not cancelled")
	}
}

// The reference Node driver handles a correlated accept based on the media
// type of its original offer; it does not require the answer to repeat video
// or all codec descriptors. Incoming offers still use the strict parser.
func TestOutgoingAcceptInheritsNegotiatedOffer(t *testing.T) {
	id := voip.SignalID{Call: "fixture", Creator: types.NewJID("1", types.DefaultUserServer), Peer: types.NewJID("2", types.DefaultUserServer)}
	wire, _ := voip.BuildAccept(id, false)
	answer := wire.GetChildren()[0]
	if encrypted, e := inspectOutgoingAcceptMedia(answer, true); e != nil || encrypted {
		t.Fatal("video offer accepted without repeated video node", e)
	}
	if _, e := inspectAcceptMedia(answer, true); e == nil {
		t.Fatal("incoming offer validator must stay strict")
	}
	bare := waBinary.Node{Tag: "accept", Attrs: answer.Attrs}
	if _, e := inspectOutgoingAcceptMedia(bare, true); e != nil {
		t.Fatal("authenticated correlated bare answer must retain offer", e)
	}
	partial := cloneCallNode(bare)
	partial.Content = []waBinary.Node{{Tag: "audio", Attrs: waBinary.Attrs{"enc": "opus"}}, {Tag: "video"}}
	if _, e := inspectOutgoingAcceptMedia(partial, true); e != nil {
		t.Fatal("partial answer must inherit offered format", e)
	}
	for _, enc := range []string{"h.264", "H264", "h264"} {
		n := cloneCallNode(answer)
		n.Content = append(n.GetChildren(), waBinary.Node{Tag: "video", Attrs: waBinary.Attrs{"enc": enc}})
		if _, e := inspectOutgoingAcceptMedia(n, true); e != nil {
			t.Fatal("supported H264 spelling", e)
		}
	}
	for _, c := range []struct {
		node waBinary.Node
		code string
	}{
		{waBinary.Node{Tag: "video", Attrs: waBinary.Attrs{"enc": "vp8"}}, "accept-video-codec"},
		{waBinary.Node{Tag: "audio", Attrs: waBinary.Attrs{"enc": "aac", "rate": "16000"}}, "accept-audio-codec"},
		{waBinary.Node{Tag: "encopt", Attrs: waBinary.Attrs{"keygen": "1"}}, "accept-keygen"},
	} {
		n := cloneCallNode(bare)
		n.Content = []waBinary.Node{c.node}
		_, e := inspectOutgoingAcceptMedia(n, true)
		if !errors.Is(e, voip.ErrSignal) || callFailureCode(e) != c.code {
			t.Fatal("explicit incompatible selection not rejected", c.code, e)
		}
	}
	// An encrypted node is always reported to the caller as such, and is
	// decrypted through the exact accepted device before deriving SRTP keys.
	bare.Content = []waBinary.Node{{Tag: "enc", Content: []byte{1, 2, 3}}}
	if encrypted, e := inspectOutgoingAcceptMedia(bare, true); e != nil || !encrypted {
		t.Fatal("encrypted answer fell back to offer", e)
	}
}
