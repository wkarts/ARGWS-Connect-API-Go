package connect

import (
	"connect-api-go/internal/voip"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"testing"
	"time"
)

func TestVerifiedCallAliasIsSameDeviceAndNotRejection(t *testing.T) {
	tracker, r, id, a, b := outgoingFixture(t)
	tracker.acknowledge(id.Call, voip.RelayAck{}, nil)
	pn := types.NewJID("15550001000", types.HiddenUserServer)
	aliasA := pn
	aliasA.Device = a.Device
	aliasB := pn
	aliasB.Device = b.Device
	wrong := pn
	wrong.Device = 99
	if tracker.bindVerifiedEventAlias(id.Call, wrong, a.ToNonAD()) {
		t.Fatal("unoffered device alias accepted")
	}
	if tracker.bindVerifiedEventAlias(id.Call, aliasA, types.NewJID("99999999", types.DefaultUserServer)) {
		t.Fatal("foreign account accepted")
	}
	if !tracker.bindVerifiedEventAlias(id.Call, aliasA, a.ToNonAD()) || !tracker.bindVerifiedEventAlias(id.Call, aliasB, b.ToNonAD()) {
		t.Fatal("verified account/device alias refused")
	}
	meta := func(d types.JID) types.BasicCallMeta {
		return types.BasicCallMeta{From: d, CallCreator: id.Creator, CallID: id.Call, Timestamp: time.Now()}
	}
	if !tracker.observe("reject-busy", meta(b)) || !tracker.observe("reject-busy", meta(aliasB)) || r.call.Snapshot().State != voip.Ringing {
		t.Fatal("same device reject counted twice")
	}
	accept := waBinary.Node{Tag: "accept", Attrs: waBinary.Attrs{"call-id": id.Call, "call-creator": id.Creator}}
	if !tracker.observeAccept(meta(aliasA), &accept) || r.call.Snapshot().State != voip.Connecting {
		t.Fatal("answer from provider alias lost")
	}
	if r.selectedDevice != aliasA {
		t.Fatal("actual encryption identity not preserved")
	}
	if tracker.observe("reject", meta(b)) || tracker.observe("terminate", meta(aliasB)) {
		t.Fatal("other device interrupted accepted call")
	}
	if !tracker.observe("terminate", meta(a)) || r.call.Snapshot().State != voip.Ended {
		t.Fatal("winner alias did not terminate")
	}
}
