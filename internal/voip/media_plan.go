package voip

import (
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"go.mau.fi/whatsmeow/types"
)

// DeriveStreamSSRC reproduces the original Go port reference ssrc.js:
// HKDF-SHA256(call-id UTF-8, slot LE32, exact device JID, four bytes),
// interpreted as LE32. It does not derive encryption keys from public IDs.
func DeriveStreamSSRC(callID string, device types.JID, slot uint32) (uint32, error) {
	jid, err := mediaDevice(device)
	if err != nil || callID == "" || len(callID) > 128 || slot > 8 {
		return 0, ErrSignal
	}
	var salt [4]byte
	binary.LittleEndian.PutUint32(salt[:], slot)
	raw, err := hkdf.Key(sha256.New, []byte(callID), salt[:], jid, 4)
	if err != nil {
		return 0, err
	}
	id := binary.LittleEndian.Uint32(raw)
	if id == 0 {
		return 0, ErrSignal
	}
	return id, nil
}
func mediaPeerMatches(signal SignalID, device, verifiedAlias types.JID) bool {
	if device.ToNonAD() == signal.Peer.ToNonAD() {
		return true
	}
	// An alias must come from native LID/PN mapping verification, be the
	// original peer account, and differ in domain. Never infer by digits.
	return !verifiedAlias.IsEmpty() && validPeer(verifiedAlias) &&
		verifiedAlias.ToNonAD() == signal.Peer.ToNonAD() && device.Server != verifiedAlias.Server
}

// PlanMedia builds deterministic relay subscriptions and exact per-device
// config after the owning tracker has selected one authenticated peer.
func PlanMedia(signal SignalID, own, peer, verifiedAlias types.JID,
	send, recv [32]byte, video bool) (MediaConfig, RelayStreams, error) {
	var cfg MediaConfig
	var streams RelayStreams
	if !signal.valid() || !mediaPeerMatches(signal, peer, verifiedAlias) || own.ToNonAD() == peer.ToNonAD() {
		return cfg, streams, ErrSignal
	}
	ownKey, err := mediaDevice(own)
	if err != nil {
		return cfg, streams, err
	}
	peerKey, err := mediaDevice(peer)
	if err != nil {
		return cfg, streams, err
	}
	if _, err = DeriveDeviceKey(send, ownKey); err != nil {
		return cfg, streams, err
	}
	if _, err = DeriveDeviceKey(recv, peerKey); err != nil {
		return cfg, streams, err
	}
	slots := []uint32{0}
	if video {
		slots = []uint32{0, 1, 4, 2, 3, 5, 7, 8, 6}
	}
	self, remote := map[uint32]uint32{}, map[uint32]uint32{}
	for _, slot := range slots {
		a, e := DeriveStreamSSRC(signal.Call, own, slot)
		if e != nil {
			return cfg, streams, e
		}
		b, e := DeriveStreamSSRC(signal.Call, peer, slot)
		if e != nil {
			return cfg, streams, e
		}
		self[slot] = a
		remote[slot] = b
		streams.Self = append(streams.Self, a)
		// Audio SSRC is first because sender-subscription v1 uses Peer[0].
		streams.Peer = append(streams.Peer, b)
	}
	if _, err = checkedStreams(streams); err != nil {
		return cfg, RelayStreams{}, err
	}
	cfg = MediaConfig{Signal: signal, OwnDevice: own, PeerDevice: peer, VerifiedPeerAlias: verifiedAlias, SendCallKey: send, ReceiveCallKey: recv, SelfAudio: self[0], PeerAudio: remote[0], Streams: streams}
	if video {
		cfg.SelfVideo = self[2]
		cfg.PeerVideo = remote[2]
		cfg.PeerRTX = remote[3]
	}
	return cfg, streams, nil
}

// WithVerifiedVideoPeers expands subscriptions using already verified devices
// of this call's peer account. Each candidate carries the verified account
// association; this only changes routing, never SRTP keys or replay contexts.
// Audio remains first for Binding v1, and every included primary/RTX pair
// precedes auxiliary streams. The relay budget remains 16 peer SSRCs.
type VerifiedVideoPeer struct {
	Device types.JID
	Alias  types.JID
}

func WithVerifiedVideoPeers(cfg MediaConfig, candidates []VerifiedVideoPeer) (MediaConfig, RelayStreams, error) {
	if cfg.PeerVideo == 0 || cfg.PeerRTX == 0 {
		return cfg, cfg.Streams, nil
	}
	if len(candidates) > 32 {
		return cfg, cfg.Streams, ErrSignal
	}
	streams := RelayStreams{Self: append([]uint32(nil), cfg.Streams.Self...), Peer: []uint32{cfg.PeerAudio}}
	seen := map[uint32]bool{cfg.PeerAudio: true}
	for _, id := range streams.Self {
		seen[id] = true
	}
	primary := []uint32{}
	rtx := map[uint32]uint32{}
	addPair := func(p, r uint32) {
		if p == 0 || r == 0 || p == r || seen[p] || seen[r] || len(streams.Peer)+2 > 14 {
			return
		}
		streams.Peer = append(streams.Peer, p, r)
		seen[p] = true
		seen[r] = true
		primary = append(primary, p)
		rtx[r] = p
	}
	addPair(cfg.PeerVideo, cfg.PeerRTX)
	for _, c := range candidates {
		if !mediaPeerMatches(cfg.Signal, c.Device, c.Alias) || c.Device.ToNonAD() == cfg.OwnDevice.ToNonAD() {
			continue
		}
		p, e := DeriveStreamSSRC(cfg.Signal.Call, c.Device, 2)
		if e != nil {
			continue
		}
		r, e := DeriveStreamSSRC(cfg.Signal.Call, c.Device, 3)
		if e != nil {
			continue
		}
		addPair(p, r)
	}
	for _, id := range cfg.Streams.Peer {
		if !seen[id] && len(streams.Peer) < 16 {
			streams.Peer = append(streams.Peer, id)
			seen[id] = true
		}
	}
	checked, err := checkedStreams(streams)
	if err != nil {
		return cfg, cfg.Streams, err
	}
	cfg.Streams = checked
	cfg.PeerVideoCandidates = primary
	cfg.PeerRTXPrimary = rtx
	return cfg, checked, nil
}
