package voip

import (
	"context"
	"errors"
	"go.mau.fi/whatsmeow/types"
	"testing"
	"time"
)

func TestSecureStreamSSRCReference(t *testing.T) {
	own := types.NewJID("55000001", types.DefaultUserServer)
	peer := types.NewJID("55000002", types.HiddenUserServer)
	peer.Device = 3
	for _, v := range []struct {
		device     types.JID
		slot, want uint32
	}{{own, 0, 0x444c5415}, {peer, 2, 0x06fbc9a2}, {peer, 3, 0x7d60c28b}} {
		got, e := DeriveStreamSSRC("fixture123", v.device, v.slot)
		if e != nil || got != v.want {
			t.Fatalf("SSRC %x, want %x, %v", got, v.want, e)
		}
	}
	pn := types.NewJID("55000003", types.DefaultUserServer)
	signal := SignalID{Call: "fixture123", Creator: own, Peer: pn}
	if _, _, e := PlanMedia(signal, own, peer, types.JID{}, [32]byte{1}, [32]byte{2}, true); e == nil {
		t.Fatal("unverified alias accepted")
	}
	cfg, streams, e := PlanMedia(signal, own, peer, pn, [32]byte{1}, [32]byte{2}, true)
	if e != nil || cfg.SelfAudio != 0x444c5415 || cfg.PeerVideo != 0x06fbc9a2 || cfg.PeerRTX != 0x7d60c28b || len(streams.Self) != 9 || len(streams.Peer) != 9 || streams.Peer[0] != cfg.PeerAudio {
		t.Fatalf("incorrect plan: %v", e)
	}
	if _, _, e := PlanMedia(signal, own, peer, pn, [32]byte{}, [32]byte{2}, false); e == nil {
		t.Fatal("zero call key accepted")
	}
}
func TestRegistrationWaitDoesNotAcceptUnsigned(t *testing.T) {
	raw := fakeRegistrationRelay()
	cfg := registrationFixture()
	r, e := newRegisteredRelay(context.Background(), raw, cfg, RelayStreams{Self: []uint32{42}})
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	req := getRequests(t, raw)
	p, _ := EncodeSTUN(STUN{Type: BindingSuccess, Transaction: req[BindingRequest][0]}, nil, false)
	raw.packets <- p
	waitRegistration(t, r, func(v RegistrationView) bool { return v.Observed })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if e = r.WaitAuthenticatedRegistration(ctx); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal("unsigned accepted or timeout absent")
	}
	p, _ = EncodeSTUN(STUN{Type: AllocateSuccess, Transaction: req[AllocateRequest][0]}, cfg.hmacKey, false)
	raw.packets <- p
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if e = r.WaitAuthenticatedRegistration(ctx2); e != nil {
		t.Fatal(e)
	}
}

func TestRelayAckCloneAndErase(t *testing.T) {
	pid := uint32(3)
	a := RelayAck{SelfPID: &pid, hbhKey: []byte{1, 2, 3}, Candidates: []RelayCandidate{{rawToken: []byte{4, 5}, rawAuthToken: []byte{6}, key: "fixture"}}}
	b := a.Clone()
	b.ClearSecrets()
	if a.hbhKey[0] != 1 || a.Candidates[0].rawToken[0] != 4 || a.Candidates[0].key != "fixture" {
		t.Fatal("erasure affected callback ownership")
	}
	if b.hbhKey != nil || b.Candidates != nil {
		t.Fatal("owned secrets retained")
	}
}
