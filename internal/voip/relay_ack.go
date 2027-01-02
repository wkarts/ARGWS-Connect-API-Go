package voip

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

// Only an ACK received through the owning authenticated WhatsMeow connection
// and matched to the exact outgoing request may be passed here. Do not accept
// caller-supplied HTTP nodes. Call ID may be omitted by the relay server; the
// unique stanza ID must always match (never guess a call from a lone candidate).
var ErrRelayAck = errors.New("voip: invalid or uncorrelated offer acknowledgement")
var ErrRelayUnavailable = errors.New("voip: no usable relay candidate in acknowledgement")

// OfferRejected conveys only a bounded numerical provider status. A raw
// protocol node or textual error is never included in the returned error.
type OfferRejected struct{ Code int }

func (e *OfferRejected) Error() string { return "voip: provider rejected call offer" }
func (e *OfferRejected) Unwrap() error { return ErrRelayAck }

type RelayCandidate struct {
	Address                netip.AddrPort
	RelayID                uint32
	Protocol               uint32
	FNA                    bool
	RTT                    *uint32
	Name                   string
	token, authToken, key  string
	rawToken, rawAuthToken []byte
	authTokenID            string
}

func (r RelayCandidate) String() string {
	return fmt.Sprintf("relay candidate %s (id=%d, fna=%t)", r.Address, r.RelayID, r.FNA)
}
func (r RelayCandidate) GoString() string { return r.String() }

// The original engine preserves te2 address bytes for signaling selection,
// but dials port 3478 for protocol zero. Never silently alter other protocols.
func (r RelayCandidate) SCTPConfig() (RelayConfig, error) {
	if r.FNA {
		return RelayConfig{}, ErrRelayEndpoint
	}
	return r.TransportConfig()
}

// TransportConfig accepts the explicitly offered FNA/UDP variant too. No
// guessing or probing another port/protocol; both reference modes use 3478.
func (r RelayCandidate) TransportConfig() (RelayConfig, error) {
	var c RelayConfig
	if r.Protocol != 0 || len(r.rawToken) == 0 {
		return c, ErrRelayEndpoint
	}
	auth := r.authToken
	if auth == "" {
		auth = r.token
	}
	c = RelayConfig{Address: netip.AddrPortFrom(r.Address.Addr(), 3478), AuthToken: auth, ICEPassword: r.key}
	if !dialableRelayAddress(c.Address) || !sdpToken(auth, 4, 256) || !sdpToken(r.key, 22, 256) {
		return RelayConfig{}, ErrRelayEndpoint
	}
	return c, nil
}

// RegistrationSecrets returns independent copies, never attach to events or log.
func (r RelayCandidate) RegistrationSecrets() (token, auth []byte) {
	return bytes.Clone(r.rawToken), bytes.Clone(r.rawAuthToken)
}

type RelayAck struct {
	UUID             string
	SelfPID, PeerPID *uint32
	Participants     []types.JID
	Candidates       []RelayCandidate
	hbhKey           []byte
}

func (r RelayAck) String() string {
	return fmt.Sprintf("relay acknowledgement (%d candidates, %d participants)", len(r.Candidates), len(r.Participants))
}
func (r RelayAck) GoString() string { return r.String() }
func (r RelayAck) HBHKey() []byte   { return bytes.Clone(r.hbhKey) }

func ackAttr(n waBinary.Node, key string) string {
	s, _ := n.Attrs[key].(string)
	return s
}
func uintAttr(n waBinary.Node, key string) (*uint32, error) {
	x, exists := n.Attrs[key]
	if !exists {
		return nil, nil
	}
	s, ok := x.(string)
	if !ok || s == "" {
		return nil, ErrRelayAck
	}
	v, e := strconv.ParseUint(s, 10, 32)
	if e != nil {
		return nil, ErrRelayAck
	}
	p := uint32(v)
	return &p, nil
}
func attrDefault(n waBinary.Node, key, def string) string {
	v := ackAttr(n, key)
	if v == "" {
		return def
	}
	return v
}
func secretText(n waBinary.Node) (string, error) {
	switch v := n.Content.(type) {
	case string:
		if len(v) > 4096 || len(v) == 0 {
			return "", ErrRelayAck
		}
		return v, nil
	case []byte:
		if len(v) > 4096 || len(v) == 0 {
			return "", ErrRelayAck
		}
		return string(v), nil
	}
	return "", ErrRelayAck
}
func decodeBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if len(s) > 8192 {
		return nil, ErrRelayAck
	}
	for _, e := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		b, err := e.DecodeString(s)
		if err == nil {
			return b, nil
		}
	}
	return nil, ErrRelayAck
}
func hbh(n waBinary.Node) ([]byte, error) {
	if v, ok := n.Content.([]byte); ok && len(v) == 30 {
		return bytes.Clone(v), nil
	}
	s, e := secretText(n)
	if e != nil {
		return nil, e
	}
	b, e := decodeBase64(s)
	if e != nil || len(b) != 30 {
		return nil, ErrRelayAck
	}
	return b, nil
}

type relayToken struct {
	text string
	raw  []byte
}

func readToken(n waBinary.Node) (relayToken, error) {
	switch v := n.Content.(type) {
	case []byte:
		if len(v) == 0 || len(v) > 4096 {
			return relayToken{}, ErrRelayAck
		}
		return relayToken{base64.StdEncoding.EncodeToString(v), bytes.Clone(v)}, nil
	case string:
		if len(v) == 0 || len(v) > 8192 {
			return relayToken{}, ErrRelayAck
		}
		// The original treats string tokens as already encoded and preserves
		// raw token only if bytes were actually received, not inferred.
		return relayToken{text: v}, nil
	}
	return relayToken{}, ErrRelayAck
}
func relayAddress(raw []byte) (netip.AddrPort, bool) {
	var ip netip.Addr
	switch len(raw) {
	case 6:
		var a [4]byte
		copy(a[:], raw[:4])
		ip = netip.AddrFrom4(a)
	case 18:
		var a [16]byte
		copy(a[:], raw[:16])
		ip = netip.AddrFrom16(a).Unmap()
	default:
		return netip.AddrPort{}, false
	}
	addr := netip.AddrPortFrom(ip, binary.BigEndian.Uint16(raw[len(raw)-2:]))
	// Reject private, link-local, loopback, non-unicast, shared carrier space
	// and known documentation/benchmark/reserved ranges; no DNS resolution.
	if !dialableRelayAddress(addr) {
		return netip.AddrPort{}, false
	}
	return addr, true
}

func dialableRelayAddress(addr netip.AddrPort) bool {
	if !publicRelayAddress(addr) {
		return false
	}
	ip := addr.Addr().Unmap()
	for _, prefix := range relayForbiddenPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

var relayForbiddenPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2001:2::/48"),
}

func participant(n waBinary.Node) (types.JID, bool) {
	switch j := n.Attrs["jid"].(type) {
	case types.JID:
		return j, validPeer(j)
	case string:
		if len(j) > 128 {
			return types.JID{}, false
		}
		v, e := types.ParseJID(j)
		return v, e == nil && validPeer(v)
	default:
		return types.JID{}, false
	}
}
func ParseOfferRelayAck(ack waBinary.Node, requestID, callID string) (RelayAck, error) {
	var result RelayAck
	if requestID == "" || callID == "" || ack.Tag != "ack" || ackAttr(ack, "id") != requestID || ackAttr(ack, "class") != "call" || ackAttr(ack, "type") != "offer" {
		return result, ErrRelayAck
	}
	if v, exists := ack.Attrs["call-id"]; exists && v != callID {
		return result, ErrRelayAck
	}
	if value, exists := ack.Attrs["error"]; exists {
		code := 0
		if raw, ok := value.(string); ok {
			if n, err := strconv.Atoi(raw); err == nil && n >= 100 && n <= 999 {
				code = n
			}
		}
		return result, &OfferRejected{Code: code}
	}
	return parseRelayEnvelope(ack.GetChildren())
}

// ParseIncomingRelayEnvelope consumes only a complete authenticated offer or
// correlated transport/relaylatency node. The owning tracker verifies the
// event's exact sender device before calling this parser; this is not an
// arbitrary HTTP protocol-node API. Never combine tokens from separate frames.
func ParseIncomingRelayEnvelope(n waBinary.Node, callID string, creator types.JID) (RelayAck, error) {
	if callID == "" || creator.IsEmpty() || n.Attrs["call-id"] != callID || n.Attrs["call-creator"] != creator {
		return RelayAck{}, ErrRelayAck
	}
	switch n.Tag {
	case "offer", "transport", "relaylatency":
	default:
		return RelayAck{}, ErrRelayAck
	}
	if _, err := n.Attrs["error"]; err {
		return RelayAck{}, ErrRelayAck
	}
	r, e := parseRelayEnvelope(n.GetChildren())
	if e != nil {
		return RelayAck{}, e
	}
	// Participant IDs are optional in the reference protocol (particularly
	// audio); absent values remain nil until the registration encoder uses
	// the documented zero sentinel. Exact call/device correlation and authenticated
	// relay credentials are still required.
	return r, nil
}

func parseRelayEnvelope(children []waBinary.Node) (RelayAck, error) {
	var result RelayAck
	if len(children) > 256 {
		return result, ErrRelayAck
	}
	seen := map[types.JID]bool{}
	add := func(n waBinary.Node) error {
		j, ok := participant(n)
		if !ok {
			return ErrRelayAck
		}
		if !seen[j] {
			if len(seen) >= 128 {
				return ErrRelayAck
			}
			seen[j] = true
			result.Participants = append(result.Participants, j)
		}
		return nil
	}
	var relayFound bool
	for _, child := range children {
		if child.Tag == "user" {
			if len(child.GetChildren()) > 128 {
				return RelayAck{}, ErrRelayAck
			}
			for _, d := range child.GetChildren() {
				if d.Tag == "device" {
					if _, ok := d.Attrs["jid"]; ok {
						if e := add(d); e != nil {
							return RelayAck{}, e
						}
					}
				}
			}
		}
		if child.Tag != "relay" {
			continue
		}
		if relayFound {
			return RelayAck{}, ErrRelayAck
		} // ambiguous credentials must never mix across envelopes
		relayFound = true
		result.UUID = ackAttr(child, "uuid")
		if len(result.UUID) > 128 {
			return RelayAck{}, ErrRelayAck
		}
		var e error
		result.SelfPID, e = uintAttr(child, "self_pid")
		if e != nil {
			return RelayAck{}, e
		}
		result.PeerPID, e = uintAttr(child, "peer_pid")
		if e != nil {
			return RelayAck{}, e
		}
		nodes := child.GetChildren()
		if len(nodes) > 256 {
			return RelayAck{}, ErrRelayAck
		}
		tokens, auths := map[string]relayToken{}, map[string]relayToken{}
		var key string
		for _, n := range nodes {
			switch n.Tag {
			case "participant":
				if e := add(n); e != nil {
					return RelayAck{}, e
				}
			case "key":
				if key != "" {
					return RelayAck{}, ErrRelayAck
				}
				key, e = secretText(n)
				if e != nil {
					return RelayAck{}, e
				}
			case "hbh_key":
				if result.hbhKey != nil {
					return RelayAck{}, ErrRelayAck
				}
				result.hbhKey, e = hbh(n)
				if e != nil {
					return RelayAck{}, e
				}
			case "token", "auth_token":
				id := attrDefault(n, "id", "0")
				if len(id) > 64 {
					return RelayAck{}, ErrRelayAck
				}
				target := tokens
				if n.Tag == "auth_token" {
					target = auths
				}
				if _, exists := target[id]; exists {
					return RelayAck{}, ErrRelayAck
				}
				t, e := readToken(n)
				if e != nil {
					return RelayAck{}, e
				}
				target[id] = t
			}
		}
		addresses := map[netip.AddrPort]bool{}
		for _, n := range nodes {
			if n.Tag != "te2" {
				continue
			}
			raw, ok := n.Content.([]byte)
			if !ok {
				continue
			}
			addr, ok := relayAddress(raw)
			if !ok {
				continue
			}
			tokenID := attrDefault(n, "token_id", "0")
			authID := ackAttr(n, "auth_token_id")
			t, ok := tokens[tokenID]
			if !ok || len(t.raw) == 0 || key == "" {
				continue
			}
			var a relayToken
			if authID != "" {
				a, ok = auths[authID]
				if !ok {
					continue
				}
			}
			rid, e := uintAttr(n, "relay_id")
			if e != nil {
				return RelayAck{}, e
			}
			protocol, e := uintAttr(n, "protocol")
			if e != nil {
				return RelayAck{}, e
			}
			rtt, e := uintAttr(n, "c2r_rtt")
			if e != nil {
				return RelayAck{}, e
			}
			c := RelayCandidate{Address: addr, FNA: ackAttr(n, "is_fna") == "1", RTT: rtt, Name: ackAttr(n, "relay_name"), token: t.text, rawToken: bytes.Clone(t.raw), authToken: a.text, rawAuthToken: bytes.Clone(a.raw), key: key, authTokenID: authID}
			if rid != nil {
				c.RelayID = *rid
			}
			if protocol != nil {
				c.Protocol = *protocol
			}
			if len(c.Name) > 128 || c.Protocol != 0 {
				continue
			}
			if c.authTokenID == "" {
				c.authTokenID = tokenID
			}
			if addresses[addr] {
				continue
			}
			addresses[addr] = true
			if len(result.Candidates) >= 64 {
				return RelayAck{}, ErrRelayAck
			}
			result.Candidates = append(result.Candidates, c)
		}
	}
	if len(result.Candidates) == 0 {
		return RelayAck{}, ErrRelayUnavailable
	}
	sort.SliceStable(result.Candidates, func(i, j int) bool {
		a, b := result.Candidates[i], result.Candidates[j]
		if a.FNA != b.FNA {
			return !a.FNA
		}
		if a.RTT == nil {
			return false
		}
		if b.RTT == nil {
			return true
		}
		return *a.RTT < *b.RTT
	})
	return result, nil
}

// Clone preserves the validated acknowledgment while allowing its owner to
// discard private byte buffers independently of the Signal callback.
func (r RelayAck) Clone() RelayAck {
	out := r
	out.Participants = append([]types.JID{}, r.Participants...)
	out.hbhKey = bytes.Clone(r.hbhKey)
	if r.SelfPID != nil {
		v := *r.SelfPID
		out.SelfPID = &v
	}
	if r.PeerPID != nil {
		v := *r.PeerPID
		out.PeerPID = &v
	}
	out.Candidates = append([]RelayCandidate{}, r.Candidates...)
	for i := range out.Candidates {
		c := &out.Candidates[i]
		c.rawToken = bytes.Clone(c.rawToken)
		c.rawAuthToken = bytes.Clone(c.rawAuthToken)
		if c.RTT != nil {
			v := *c.RTT
			c.RTT = &v
		}
	}
	return out
}

// ClearSecrets drops the owned sensitive buffers. Go strings cannot promise
// physical zeroization; never persist or log the relay material.
func (r *RelayAck) ClearSecrets() {
	if r == nil {
		return
	}
	clear(r.hbhKey)
	for i := range r.Candidates {
		c := &r.Candidates[i]
		clear(c.rawToken)
		clear(c.rawAuthToken)
		c.rawToken = nil
		c.rawAuthToken = nil
		c.token = ""
		c.authToken = ""
		c.key = ""
	}
	r.hbhKey = nil
	r.Candidates = nil
}
