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
