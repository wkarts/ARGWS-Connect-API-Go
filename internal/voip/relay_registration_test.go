package voip

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/netip"
	"sync"
	"testing"
	"time"
)

func registrationFixture() relayRegistrationConfig {
	return relayRegistrationConfig{advertised: netip.MustParseAddrPort("1.1.1.1:3479"), localUfrag: "local-test-ufrag", remoteUfrag: "auth-test-ufrag", token: "token-test-ufrag", hmacKey: []byte("synthetic-fixture-relay-key"), rawToken: []byte("fixture-raw-token"), selfPID: 12, peerPID: 34}
}
func findAttr(v STUN, typ uint16) []byte {
	for _, a := range v.Attributes {
		if a.Type == typ {
			return a.Value
		}
	}
	return nil
}
func TestNativeRegistrationFrames(t *testing.T) {
	c := registrationFixture()
	frames, err := buildRegistrationFrames(c, RelayStreams{Self: []uint32{12, 13}, Peer: []uint32{14}})
	if err != nil || len(frames) != 4 {
		t.Fatalf("registration variants: %v", err)
	}
	seen := map[Transaction]bool{}
	for i, f := range frames {
		if seen[f.tx] {
			t.Fatal("duplicate transaction")
		}
		seen[f.tx] = true
		key := c.hmacKey
		if i == 2 {
			key = nil
		}
		v, err := DecodeSTUN(f.packet, f.tx, key)
		if err != nil {
			t.Fatal(err)
		}
		switch i {
		case 0, 1:
			expected := c.remoteUfrag
			if i == 1 {
				expected = c.token
			}
			if string(findAttr(v, AttrUsername)) != expected+":"+c.localUfrag || !bytes.Equal(findAttr(v, AttrSubscriptions), SenderSubscriptions(14)) || len(findAttr(v, AttrICEControlling)) != 8 || v.Type != BindingRequest {
				t.Fatal("signed binding fields incorrect")
			}
		case 2:
			if findAttr(v, AttrUsername) != nil || findAttr(v, AttrICEControlling) != nil || v.Type != BindingRequest {
				t.Fatal("unsigned binding fields incorrect")
			}
		case 3:
			addr, _ := XORRelayAddress(c.advertised)
			if v.Type != AllocateRequest || !bytes.Equal(findAttr(v, AttrSubscriptions), c.rawToken) || !bytes.Equal(findAttr(v, AttrSSRCList), SSRCSubscriptions([]uint32{12, 13}, []uint32{14}, 12, 34)) || !bytes.Equal(findAttr(v, AttrXORAddress), addr) {
				t.Fatal("allocate fields incorrect")
			}
		}
	}
	if _, err := buildRegistrationFrames(c, RelayStreams{Self: []uint32{0}}); err == nil {
		t.Fatal("zero SSRC accepted")
	}
	if _, err := buildRegistrationFrames(c, RelayStreams{Self: []uint32{5}, Peer: []uint32{5}}); err == nil {
		t.Fatal("duplicate SSRC accepted")
	}
}

type relayFixture struct {
	packets   chan []byte
	done      chan struct{}
	sends     chan []byte
	closeOnce sync.Once
}

func fakeRegistrationRelay() *relayFixture {
	return &relayFixture{packets: make(chan []byte, 100), done: make(chan struct{}), sends: make(chan []byte, 100)}
}
func (f *relayFixture) Send(p []byte) error {
	select {
	case <-f.done:
		return ErrRelayClosed
	case f.sends <- append([]byte{}, p...):
		return nil
	default:
		return ErrRelayBackpressure
	}
}
func (f *relayFixture) Packets() <-chan []byte { return f.packets }
func (f *relayFixture) Done() <-chan struct{}  { return f.done }
func (f *relayFixture) Close() error           { f.closeOnce.Do(func() { close(f.done) }); return nil }
func getRequests(t *testing.T, f *relayFixture) map[uint16][]Transaction {
	t.Helper()
	out := map[uint16][]Transaction{}
	timeout := time.After(time.Second)
	for i := 0; i < 5; i++ {
		select {
		case p := <-f.sends:
			var tx Transaction
			copy(tx[:], p[8:20])
			kind := binary.BigEndian.Uint16(p[:2])
			out[kind] = append(out[kind], tx)
		case <-timeout:
			t.Fatal("registration or ping missing")
		}
	}
	return out
}
func waitRegistration(t *testing.T, r *registeredRelay, predicate func(RegistrationView) bool) {
	t.Helper()
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		if predicate(r.Registration()) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("registration state did not advance")
}
func TestRelayRegistrationDemuxAndAuth(t *testing.T) {
	f := fakeRegistrationRelay()
	c := registrationFixture()
	r, err := newRegisteredRelay(context.Background(), f, c, RelayStreams{Self: []uint32{10}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	req := getRequests(t, f)
	if len(req[BindingRequest]) != 3 || len(req[AllocateRequest]) != 1 || len(req[RelayPing]) != 1 {
		t.Fatal("unexpected registration count")
	}
	route := make([]byte, 8)
	binary.BigEndian.PutUint64(route, 123456)
	reply, err := EncodeSTUN(STUN{Type: BindingSuccess, Transaction: req[BindingRequest][0], Attributes: []Attribute{{AttrStableRoutingConnID, route}}}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	f.packets <- reply
	waitRegistration(t, r, func(s RegistrationView) bool { return s.Observed })
	if r.Registration().Authenticated || r.Registration().StableRoutingID != 0 {
		t.Fatal("unsigned response promoted to authenticated")
	}
	// Forged key cannot be treated as unsigned fallback.
	reply, _ = EncodeSTUN(STUN{Type: AllocateSuccess, Transaction: req[AllocateRequest][0], Attributes: []Attribute{{AttrStableRoutingConnID, route}}}, []byte("wrong-key"), false)
	f.packets <- reply
	time.Sleep(5 * time.Millisecond)
	if r.Registration().Authenticated {
		t.Fatal("invalid MI accepted")
	}
	reply, _ = EncodeSTUN(STUN{Type: AllocateSuccess, Transaction: req[AllocateRequest][0], Attributes: []Attribute{{AttrStableRoutingConnID, route}}}, c.hmacKey, false)
	f.packets <- reply
	waitRegistration(t, r, func(s RegistrationView) bool { return s.Authenticated && s.StableRoutingID == 123456 })
	pong, _ := EncodeSTUN(STUN{Type: RelayPong, Transaction: req[RelayPing][0]}, nil, false)
	f.packets <- pong
	waitRegistration(t, r, func(s RegistrationView) bool { return !s.LastPong.IsZero() })
	media := []byte{0x80, 0x60, 0x12, 0x34, 0, 0, 0, 1, 0, 0, 0, 10}
	f.packets <- media
	select {
	case p := <-r.Packets():
		if !bytes.Equal(p, media) {
			t.Fatal("media altered")
		}
	case <-time.After(time.Second):
		t.Fatal("media not demultiplexed")
	}
	if r.Send([]byte{0x00, 0x01}) != ErrPacket {
		t.Fatal("arbitrary control accepted as media")
	}
	r.Close()
	select {
	case <-r.Done():
	default:
		t.Fatal("registration loop not closed")
	}
}
