package voip

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"time"
)

const AttrStableRoutingConnID uint16 = 0x4033

var errRelayRegistration = errors.New("voip: invalid relay registration context")

// The ACK's raw token is an opaque routing/allocation credential, not an
// ICE ufrag. A separately supplied auth_token remains bounded by the SDP
// grammar in TransportConfig; the base64 token may be substantially longer.
// Never log either credential; enforce wire sizes when building each frame.
func relayOpaqueToken(token string, raw []byte) bool {
	return len(raw) > 0 && len(raw) <= 4096 && sdpToken(token, 4, 5464)
}

// Native registration follows the existing Zapo WaSctpRelay.js / stun.js
// variants. Credentials are obtained solely from the exact acknowledged
// relay and the local ICE ufrag of the pinned-DTLS Pion session.
type relayRegistrationConfig struct {
	advertised                     netip.AddrPort
	localUfrag, remoteUfrag, token string
	hmacKey, rawToken              []byte
	selfPID, peerPID               uint32
	fna                            bool
}
type RelayStreams struct {
	Self, Peer []uint32
}
type RegistrationView struct {
	// A correlated unsigned success on the DTLS relay is merely observed.
	// Authenticated requires a valid MESSAGE-INTEGRITY; neither is media.
	Observed, Authenticated bool
	StableRoutingID         uint64
	LastPong                time.Time
}
type registrationFrame struct {
	packet        []byte
	tx            Transaction
	response      uint16
	authenticated bool
}

func registrationConfig(candidate RelayCandidate, ack RelayAck, localUfrag string) (relayRegistrationConfig, error) {
	var out relayRegistrationConfig
	if candidate.Protocol != 0 || !dialableRelayAddress(candidate.Address) {
		return out, relayDialFailure("registration-address", errRelayRegistration)
	}
	if (!candidate.FNA && !sdpToken(localUfrag, 4, 256)) || (candidate.FNA && localUfrag != "") {
		return out, relayDialFailure("registration-local-ice", errRelayRegistration)
	}
	cfg, err := candidate.TransportConfig()
	if err != nil {
		return out, relayDialFailure("registration-auth-context", err)
	}
	if !relayOpaqueToken(candidate.token, candidate.rawToken) {
		return out, relayDialFailure("registration-opaque-token", errRelayRegistration)
	}
	// WaSctpRelay.setParticipantIds uses zero when the provider omits a
	// participant ID. This is a protocol sentinel, not an identity or key.
	var selfPID, peerPID uint32
	if ack.SelfPID != nil {
		selfPID = *ack.SelfPID
	}
	if ack.PeerPID != nil {
		peerPID = *ack.PeerPID
	}
	out = relayRegistrationConfig{advertised: cfg.Address, fna: candidate.FNA, localUfrag: localUfrag, remoteUfrag: cfg.AuthToken, token: candidate.token, hmacKey: []byte(cfg.ICEPassword), rawToken: append([]byte{}, candidate.rawToken...), selfPID: selfPID, peerPID: peerPID}
	return out, nil
}
func checkedStreams(streams RelayStreams) (RelayStreams, error) {
	if len(streams.Self) == 0 || len(streams.Self) > 16 || len(streams.Peer) > 16 || streams.Self[0] == 0 {
		return RelayStreams{}, errRelayRegistration
	}
	seen := map[uint32]bool{}
	for _, ids := range [][]uint32{streams.Self, streams.Peer} {
		for _, v := range ids {
			if v == 0 || seen[v] {
				return RelayStreams{}, errRelayRegistration
			}
			seen[v] = true
		}
	}
	return RelayStreams{Self: append([]uint32{}, streams.Self...), Peer: append([]uint32{}, streams.Peer...)}, nil
}
func buildRegistrationFrames(c relayRegistrationConfig, streams RelayStreams) ([]registrationFrame, error) {
	streams, err := checkedStreams(streams)
	if err != nil {
		return nil, err
	}
	if (!c.fna && !sdpToken(c.localUfrag, 4, 256)) || (c.fna && c.localUfrag != "") || !sdpToken(c.remoteUfrag, 4, 256) || !relayOpaqueToken(c.token, c.rawToken) || len(c.hmacKey) == 0 || !dialableRelayAddress(c.advertised) {
		return nil, errRelayRegistration
	}
	var frames []registrationFrame
	ssrc := streams.Self[0]
	if len(streams.Peer) > 0 {
		ssrc = streams.Peer[0]
	}
	subscriptions := SenderSubscriptions(ssrc)
	add := func(kind, reply uint16, attrs []Attribute, key []byte, fp bool) error {
		tx, e := NewTransaction()
		if e != nil {
			return e
		}
		p, e := EncodeSTUN(STUN{Type: kind, Transaction: tx, Attributes: attrs}, key, fp)
		if e != nil {
			return e
		}
		if len(p) > maxRelayPacket {
			return errRelayRegistration
		}
		frames = append(frames, registrationFrame{p, tx, reply, len(key) > 0})
		return nil
	}
	// Original v1/v2: signed Binding, priority 16777215, controlling
	// tiebreaker and protobuf subscription. v2 only if token differs.
	if !c.fna {
		for _, ufrag := range []string{c.remoteUfrag, c.token} {
			if len(frames) > 0 && ufrag == c.remoteUfrag {
				continue
			}
			// v1 uses the negotiated ICE auth token. v2 may contain the opaque
			// relay token: do not let an oversized optional username suppress
			// v1 or the authenticated binary v4 Allocate. The final packet cap
			// remains enforced below: padded attributes, integrity and fingerprint.
			usernameLen := len(ufrag) + 1 + len(c.localUfrag)
			bindingSize := 20 + 4 + ((usernameLen + 3) &^ 3) + 8 + 12 + 4 + ((len(subscriptions) + 3) &^ 3) + 24 + 8
			if ufrag == c.token && ufrag != c.remoteUfrag && bindingSize > maxRelayPacket {
				continue
			}
			var priority [4]byte
			binary.BigEndian.PutUint32(priority[:], 16777215)
			var tie [8]byte
			if _, err = rand.Read(tie[:]); err != nil {
				return nil, err
			}
			if err = add(BindingRequest, BindingSuccess, []Attribute{{AttrUsername, []byte(ufrag + ":" + c.localUfrag)}, {AttrPriority, priority[:]}, {AttrICEControlling, tie[:]}, {AttrSubscriptions, subscriptions}}, c.hmacKey, true); err != nil {
				return nil, err
			}
		}
	}
	// Original v3 has no MI, including on FNA; its response cannot
	// establish authenticated status on either transport.
	var priority [4]byte
	binary.BigEndian.PutUint32(priority[:], 16777215)
	if err = add(BindingRequest, BindingSuccess, []Attribute{{AttrPriority, priority[:]}, {AttrSubscriptions, subscriptions}}, nil, false); err != nil {
		return nil, err
	}
	// Original v4: raw relay token as sender-subscriptions, exact PID/SSRC
	// list, relay address and MESSAGE-INTEGRITY (no fingerprint).
	// The old source encodes IPv4 only; IPv6 uses RFC-compliant XOR attribute
	// in a separate tested future revision, not an improvised IPv4.
	address, err := XORRelayAddress(c.advertised)
	if err != nil {
		return nil, err
	}
	list := SSRCSubscriptions(streams.Self, streams.Peer, c.selfPID, c.peerPID)
	if err = add(AllocateRequest, AllocateSuccess, []Attribute{{AttrSubscriptions, c.rawToken}, {AttrSSRCList, list}, {AttrXORAddress, address}}, c.hmacKey, false); err != nil {
		return nil, err
	}
	return frames, nil
}

// registeredRelay is a single reader/registration owner for a call relay;
// it demultiplexes private control frames from raw media to the later SRTP
// stage. It never declares a call Active; only paired media crypto can do so.
// RegisteredRelay names the existing authenticated registration owner for the
// call tracker, not an additional transport implementation.
type RegisteredRelay = registeredRelay

type registeredRelay struct {
	relay     Relay
	ctx       context.Context
	cancel    context.CancelFunc
	cfg       relayRegistrationConfig
	packets   chan []byte
	done      chan struct{}
	updates   chan RelayStreams
	mu        sync.Mutex
	status    RegistrationView
	closeOnce sync.Once
}
type pendingSTUN struct {
	response uint16
	expires  time.Time
	ping     bool
}

func newRegisteredRelay(ctx context.Context, relay Relay, c relayRegistrationConfig, streams RelayStreams) (*registeredRelay, error) {
	if relay == nil {
		return nil, ErrRelayClosed
	}
	validated, err := checkedStreams(streams)
	if err != nil {
		return nil, err
	}
	frames, err := buildRegistrationFrames(c, validated)
	if err != nil {
		return nil, err
	}
	job, cancel := context.WithCancel(ctx)
	r := &registeredRelay{relay: relay, ctx: job, cancel: cancel, cfg: c, packets: make(chan []byte, 64), done: make(chan struct{}), updates: make(chan RelayStreams, 1)}
	go r.loop(validated, frames)
	return r, nil
}

// DialRegisteredRelay ports the Node reference's explicit UDP/FNA route.
// FNA has no local ICE ufrag: signed Allocate is required for authentication;
// unsigned Binding/Pong or receiving media never grants registration.
func DialRegisteredRelay(ctx context.Context, candidate RelayCandidate, ack RelayAck, streams RelayStreams) (*registeredRelay, error) {
	if !candidate.FNA {
		return DialRegisteredSCTPRelay(ctx, candidate, ack, streams)
	}
	cfg, err := candidate.TransportConfig()
	if err != nil {
		return nil, err
	}
	registration, err := registrationConfig(candidate, ack, "")
	if err != nil {
		return nil, err
	}
	raw, err := DialUDPRelay(ctx, cfg.Address)
	if err != nil {
		return nil, relayDialFailure("udp-dial", err)
	}
	r, err := newRegisteredRelay(ctx, raw, registration, streams)
	if err != nil {
		raw.Close()
		return nil, relayDialFailure("registration-build", err)
	}
	return r, nil
}
func DialRegisteredSCTPRelay(ctx context.Context, candidate RelayCandidate, ack RelayAck, streams RelayStreams) (*registeredRelay, error) {
	cfg, err := candidate.SCTPConfig()
	if err != nil {
		return nil, err
	}
	raw, err := DialSCTPRelay(ctx, cfg)
	if err != nil {
		return nil, err
	}
	base, ok := raw.(*sctpRelay)
	if !ok {
		raw.Close()
		return nil, ErrRelayEndpoint
	}
	registration, err := registrationConfig(candidate, ack, base.localUfrag)
	if err != nil {
		raw.Close()
		return nil, err
	}
	r, err := newRegisteredRelay(ctx, raw, registration, streams)
	if err != nil {
		raw.Close()
		return nil, relayDialFailure("registration-build", err)
	}
	return r, nil
}
func (r *registeredRelay) loop(streams RelayStreams, first []registrationFrame) {
	defer close(r.done)
	defer close(r.packets)
	defer r.relay.Close()
	defer clear(r.cfg.hmacKey)
	defer clear(r.cfg.rawToken)
	pending := map[Transaction]pendingSTUN{}
	send := func(frames []registrationFrame) bool {
		for _, f := range frames {
			if r.ctx.Err() != nil {
				return false
			}
			now := time.Now()
			for tx, p := range pending {
				if now.After(p.expires) {
					delete(pending, tx)
				}
			}
			if len(pending) >= 64 {
				continue
			} // bounded bookkeeping
			if e := r.relay.Send(f.packet); e != nil {
				if errors.Is(e, ErrRelayBackpressure) {
					continue
				}
				return false
			}
			pending[f.tx] = pendingSTUN{response: f.response, expires: now.Add(8 * time.Second)}
		}
		return true
	}
	ping := func() bool {
		if r.ctx.Err() != nil {
			return false
		}
		tx, e := NewTransaction()
		if e != nil {
			return false
		}
		packet, e := EncodeSTUN(STUN{Type: RelayPing, Transaction: tx}, nil, false)
		if e != nil {
			return false
		}
		now := time.Now()
		for k, p := range pending {
			if now.After(p.expires) {
				delete(pending, k)
			}
		}
		if len(pending) >= 64 {
			return true
		}
		if e = r.relay.Send(packet); e != nil {
			return errors.Is(e, ErrRelayBackpressure)
		}
		pending[tx] = pendingSTUN{response: RelayPong, ping: true, expires: now.Add(5 * time.Second)}
		return true
	}
	if !send(first) || !ping() {
		return
	}
	// Registration retries are transport control only, not replay of offers.
	// Times relative to initial registration (as original Zapo driver).
	intervals := []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 350 * time.Millisecond, 2500 * time.Millisecond}
	retry := time.NewTimer(intervals[0])
	defer retry.Stop()
	next := 0
	keepalive := time.NewTicker(1100 * time.Millisecond)
	defer keepalive.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-r.relay.Done():
			return
		case <-keepalive.C:
			if !ping() {
				return
			}
		case <-retry.C:
			frames, e := buildRegistrationFrames(r.cfg, streams)
			if e != nil || !send(frames) {
				return
			}
			next++
			if next < len(intervals) {
				retry.Reset(intervals[next])
			}
		case s := <-r.updates:
			streams = s
			frames, e := buildRegistrationFrames(r.cfg, streams)
			if e != nil || !send(frames) {
				return
			}
			if !retry.Stop() {
				select {
				case <-retry.C:
				default:
				}
			}
			next = 0
			retry.Reset(intervals[next])
		case p, ok := <-r.relay.Packets():
			if !ok {
				return
			}
			if len(p) < 2 {
				continue
			}
			if p[0]&0xc0 == 0x80 {
				// RTP/SRTCP bytes are intentionally still unauthenticated here.
				select {
				case r.packets <- append([]byte{}, p...):
				default:
				}
				continue
			}
			if len(p) < 20 || p[0]&0xc0 != 0 {
				continue
			}
			var tx Transaction
			copy(tx[:], p[8:20])
			expected, ok := pending[tx]
			if !ok || time.Now().After(expected.expires) {
				continue
			}
			if expected.ping {
				v, e := DecodeSTUN(p, tx, nil)
				if e == nil && v.Type == RelayPong && len(v.Attributes) == 0 {
					delete(pending, tx)
					r.mu.Lock()
					r.status.LastPong = time.Now()
					r.mu.Unlock()
				}
				continue
			}
			// A valid MI proves possession of the exact relay key; a response
			// without MI can be observed only with strict structural parsing. A
			// malformed or invalid-MI packet cannot pass the unsigned parser.
			v, e := DecodeSTUN(p, tx, r.cfg.hmacKey)
			authenticated := e == nil
			if e != nil {
				v, e = DecodeSTUN(p, tx, nil)
			}
			if e != nil || v.Type != expected.response {
				continue
			}
			delete(pending, tx)
			r.mu.Lock()
			r.status.Observed = true
			if authenticated {
				r.status.Authenticated = true
				for _, a := range v.Attributes {
					if a.Type == AttrStableRoutingConnID && len(a.Value) == 8 && r.status.StableRoutingID == 0 {
						r.status.StableRoutingID = binary.BigEndian.Uint64(a.Value)
					}
				}
			}
			r.mu.Unlock()
		}
	}
}
func (r *registeredRelay) UpdateStreams(s RelayStreams) error {
	v, e := checkedStreams(s)
	if e != nil {
		return e
	}
	select {
	case <-r.done:
		return ErrRelayClosed
	case <-r.ctx.Done():
		return ErrRelayClosed
	case r.updates <- v:
		return nil
	default:
		return ErrRelayBackpressure
	}
}
func (r *registeredRelay) Registration() RegistrationView {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}
func (r *registeredRelay) Send(p []byte) error {
	if len(p) < 2 || p[0]&0xc0 != 0x80 {
		return ErrPacket
	}
	select {
	case <-r.done:
		return ErrRelayClosed
	default:
		return r.relay.Send(p)
	}
}
func (r *registeredRelay) Packets() <-chan []byte { return r.packets }
func (r *registeredRelay) Done() <-chan struct{}  { return r.done }
func (r *registeredRelay) Close() error {
	r.closeOnce.Do(func() { r.cancel() })
	<-r.done
	return nil
}

// WaitAuthenticatedRegistration has a caller-owned deadline; a valid
// unsigned response or PONG cannot satisfy the media readiness gate.
func (r *registeredRelay) WaitAuthenticatedRegistration(ctx context.Context) error {
	if ctx == nil {
		return ErrRelayClosed
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-r.done:
			return ErrRelayClosed
		default:
		}
		if r.Registration().Authenticated {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-r.done:
			return ErrRelayClosed
		case <-tick.C:
		}
	}
}
