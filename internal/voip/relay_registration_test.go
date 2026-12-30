package voip

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"net"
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

func TestReferenceFNAAuthenticatedAllocateAndOptionalPID(t *testing.T) {
	c := RelayCandidate{Address: netip.MustParseAddrPort("192.0.2.1:3480"), FNA: true, token: "synthetic-raw-token", rawToken: []byte("synthetic-raw-token"), key: "synthetic-key-1234567890"}
	// The network-facing validator rejects documentation IPs, so construct
	// from a public fixture address but do not dial it.
	c.Address = netip.MustParseAddrPort("1.1.1.1:3480")
	cfg, e := registrationConfig(c, RelayAck{}, "")
	if e != nil || !cfg.fna || cfg.localUfrag != "" || cfg.selfPID != 0 || cfg.peerPID != 0 || cfg.advertised.Port() != 3478 {
		t.Fatal("reference FNA context or port", e)
	}
	frames, e := buildRegistrationFrames(cfg, RelayStreams{Self: []uint32{11}, Peer: []uint32{22}})
	if e != nil || len(frames) != 2 {
		t.Fatal("FNA must send unsigned v3 plus signed allocate v4", e)
	}
	binding, e := DecodeSTUN(frames[0].packet, frames[0].tx, nil)
	if e != nil || binding.Type != BindingRequest || findAttr(binding, AttrUsername) != nil || frames[0].authenticated {
		t.Fatal("FNA fabricated local ICE ufrag")
	}
	allocate, e := DecodeSTUN(frames[1].packet, frames[1].tx, cfg.hmacKey)
	if e != nil || allocate.Type != AllocateRequest || !frames[1].authenticated {
		t.Fatal("FNA missing authenticated allocation")
	}
	addr, _ := XORRelayAddress(netip.MustParseAddrPort("1.1.1.1:3478"))
	if !bytes.Equal(findAttr(allocate, AttrXORAddress), addr) || !bytes.Equal(findAttr(allocate, AttrSSRCList), SSRCSubscriptions([]uint32{11}, []uint32{22}, 0, 0)) {
		t.Fatal("FNA allocation differs from reference")
	}
	f := fakeRegistrationRelay()
	r, e := newRegisteredRelay(context.Background(), f, cfg, RelayStreams{Self: []uint32{11}, Peer: []uint32{22}})
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	var bindingTx, allocateTx Transaction
	for i := 0; i < 3; i++ {
		select {
		case p := <-f.sends:
			kind := binary.BigEndian.Uint16(p[:2])
			if kind == BindingRequest {
				copy(bindingTx[:], p[8:20])
			}
			if kind == AllocateRequest {
				copy(allocateTx[:], p[8:20])
			}
		case <-time.After(time.Second):
			t.Fatal("missing FNA control packet")
		}
	}
	reply, _ := EncodeSTUN(STUN{Type: BindingSuccess, Transaction: bindingTx}, nil, false)
	f.packets <- reply
	waitRegistration(t, r, func(v RegistrationView) bool { return v.Observed })
	if r.Registration().Authenticated {
		t.Fatal("unsigned FNA reply promoted")
	}
	reply, _ = EncodeSTUN(STUN{Type: AllocateSuccess, Transaction: allocateTx}, cfg.hmacKey, false)
	f.packets <- reply
	waitRegistration(t, r, func(v RegistrationView) bool { return v.Authenticated })
}

func TestRaceAuthenticatedRelayCandidatesRetainsWinnerCancelsLosers(t *testing.T) {
	candidate := func(ip string, fna bool) RelayCandidate {
		return RelayCandidate{Address: netip.MustParseAddrPort(ip + ":3480"), FNA: fna, token: "synthetic-token", rawToken: []byte("synthetic-token"), key: "synthetic-key-1234567890"}
	}
	ack := RelayAck{Candidates: []RelayCandidate{candidate("1.1.1.1", false), candidate("8.8.8.8", true)}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	loserCancelled := make(chan struct{})
	streams := RelayStreams{Self: []uint32{11}}
	r, e := dialBestRegisteredRelay(ctx, ack, streams, nil, func(callctx context.Context, c RelayCandidate, _ RelayAck, s RelayStreams) (*RegisteredRelay, error) {
		if !c.FNA {
			<-callctx.Done()
			close(loserCancelled)
			return nil, callctx.Err()
		}
		f := fakeRegistrationRelay()
		cfg := registrationFixture()
		native, e := newRegisteredRelay(callctx, f, cfg, s)
		if e != nil {
			return nil, e
		}
		// The authenticated-registration unit test separately verifies MI. Here
		// model only the candidate race, winner retention and cancellation.
		native.mu.Lock()
		native.status.Authenticated = true
		native.mu.Unlock()
		return native, nil
	})
	if e != nil || r == nil || !r.Registration().Authenticated {
		t.Fatal("no authenticated winner", e)
	}
	defer r.Close()
	select {
	case <-loserCancelled:
	case <-time.After(time.Second):
		t.Fatal("loser not cancelled")
	}
	select {
	case <-r.Done():
		t.Fatal("winner immediately cancelled")
	default:
	}
}

func TestFNARealUDPFixtureRequiresAuthenticatedAllocation(t *testing.T) {
	peer, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer peer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, e := dialUDP(ctx, peer.LocalAddr().(*net.UDPAddr).AddrPort())
	if e != nil {
		t.Fatal(e)
	}
	cfg := registrationFixture()
	cfg.fna = true
	cfg.localUfrag = ""
	cfg.selfPID = 0
	cfg.peerPID = 0
	relay, e := newRegisteredRelay(ctx, raw, cfg, RelayStreams{Self: []uint32{11}, Peer: []uint32{22}})
	if e != nil {
		t.Fatal(e)
	}
	defer relay.Close()
	buf := make([]byte, 1500)
	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	gotAllocate := false
	for i := 0; i < 8; i++ {
		n, from, e := peer.ReadFromUDP(buf)
		if e != nil {
			t.Fatal(e)
		}
		if n < 20 {
			continue
		}
		var tx Transaction
		copy(tx[:], buf[8:20])
		switch binary.BigEndian.Uint16(buf[:2]) {
		case BindingRequest:
			packet, _ := EncodeSTUN(STUN{Type: BindingSuccess, Transaction: tx}, nil, false)
			_, _ = peer.WriteToUDP(packet, from)
		case AllocateRequest:
			if _, e = DecodeSTUN(buf[:n], tx, cfg.hmacKey); e != nil {
				t.Fatal("allocate not authenticated")
			}
			packet, _ := EncodeSTUN(STUN{Type: AllocateSuccess, Transaction: tx}, cfg.hmacKey, false)
			_, _ = peer.WriteToUDP(packet, from)
			gotAllocate = true
		}
		if gotAllocate {
			break
		}
	}
	if !gotAllocate {
		t.Fatal("no FNA allocate")
	}
	if e = relay.WaitAuthenticatedRegistration(ctx); e != nil {
		t.Fatal(e)
	}
}

// A relay ACK can carry both an ICE auth token and a long opaque token.
// The old registration-context check rejected both otherwise valid modes
// before sending any registration, exactly the failing stage in 0.6.11.
func TestLongOpaqueRelayTokenDoesNotUseSDPLimit(t *testing.T) {
	for _, size := range []int{512, 1100} {
		for _, fna := range []bool{false, true} {
			raw := bytes.Repeat([]byte{0xA7}, size)
			candidate := RelayCandidate{Address: netip.MustParseAddrPort("1.1.1.1:3480"), FNA: fna, authToken: "synthetic-ice-ufrag", token: base64.StdEncoding.EncodeToString(raw), rawToken: raw, key: "synthetic-key-1234567890"}
			local := "synthetic-local-ice"
			if fna {
				local = ""
			}
			cfg, err := registrationConfig(candidate, RelayAck{}, local)
			if err != nil {
				t.Fatalf("opaque token %d fna=%t: %v", size, fna, err)
			}
			frames, err := buildRegistrationFrames(cfg, RelayStreams{Self: []uint32{11}, Peer: []uint32{22}})
			if err != nil {
				t.Fatal(err)
			}
			want := 4
			if fna {
				want = 2
			} else if size == 1100 {
				want = 3
			}
			if len(frames) != want {
				t.Fatalf("size=%d fna=%t got %d frames want %d", size, fna, len(frames), want)
			}
			allocate := frames[len(frames)-1]
			decoded, err := DecodeSTUN(allocate.packet, allocate.tx, cfg.hmacKey)
			if err != nil || decoded.Type != AllocateRequest || !bytes.Equal(findAttr(decoded, AttrSubscriptions), raw) || !allocate.authenticated {
				t.Fatal("signed raw token allocation missing", err)
			}
			if !fna {
				first, err := DecodeSTUN(frames[0].packet, frames[0].tx, cfg.hmacKey)
				if err != nil || string(findAttr(first, AttrUsername)) != candidate.authToken+":"+local {
					t.Fatal("ICE auth token corrupted", err)
				}
			}
			for _, frame := range frames {
				if len(frame.packet) > maxRelayPacket {
					t.Fatal("wire cap exceeded")
				}
			}
		}
	}
	// Preserve the SDP/ICE grammar and credential bounds independently.
	candidate := RelayCandidate{Address: netip.MustParseAddrPort("1.1.1.1:3480"), FNA: true, token: "valid", rawToken: []byte("raw"), authToken: string(bytes.Repeat([]byte{'a'}, 257)), key: "synthetic-key-1234567890"}
	if _, err := registrationConfig(candidate, RelayAck{}, ""); err == nil {
		t.Fatal("oversized ICE credential accepted")
	}
	candidate.authToken = "valid-ice"
	candidate.rawToken = bytes.Repeat([]byte{1}, 4097)
	if _, err := registrationConfig(candidate, RelayAck{}, ""); err == nil {
		t.Fatal("oversized raw token accepted")
	}
}
