package voip

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"strconv"
	"strings"
)

// Call signaling format is derived from the Connect API video-call engine.
// This builds native WhatsApp call stanzas, not REST emulation. The
// caller must supply freshly encrypted per-device call-key destinations.
var ErrSignal = errors.New("voip: invalid call signaling data")

type SignalID struct {
	Call          string
	Creator, Peer types.JID
}

func validPeer(j types.JID) bool {
	return !j.IsEmpty() && (j.Server == types.DefaultUserServer || j.Server == types.HiddenUserServer)
}
func (v SignalID) valid() bool {
	if v.Call == "" || len(v.Call) > 128 || !validPeer(v.Peer) || !validPeer(v.Creator) {
		return false
	}
	for _, c := range v.Call {
		if !strings.ContainsRune("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_-", c) {
			return false
		}
	}
	return true
}
func NewCallID() (string, error) {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		return "", e
	}
	return strings.ToUpper(hex.EncodeToString(b[:])), nil
}
func callNode(v SignalID, tag string, attrs waBinary.Attrs, children []waBinary.Node) (waBinary.Node, error) {
	if !v.valid() {
		return waBinary.Node{}, ErrSignal
	}
	id, e := NewCallID()
	if e != nil {
		return waBinary.Node{}, e
	}
	a := waBinary.Attrs{"call-id": v.Call, "call-creator": v.Creator}
	for k, value := range attrs {
		if k == "call-id" || k == "call-creator" {
			return waBinary.Node{}, ErrSignal
		}
		a[k] = value
	}
	child := waBinary.Node{Tag: tag, Attrs: a}
	if len(children) > 0 {
		child.Content = children
	}
	return waBinary.Node{Tag: "call", Attrs: waBinary.Attrs{"to": v.Peer, "id": id}, Content: []waBinary.Node{child}}, nil
}
func node(tag string, attrs waBinary.Attrs) waBinary.Node {
	return waBinary.Node{Tag: tag, Attrs: attrs}
}
func audio(rate string) waBinary.Node {
	return node("audio", waBinary.Attrs{"enc": "opus", "rate": rate})
}
func encOpt() waBinary.Node { return node("encopt", waBinary.Attrs{"keygen": "2"}) }
func capability(value []byte) waBinary.Node {
	return waBinary.Node{Tag: "capability", Attrs: waBinary.Attrs{"ver": "1"}, Content: append([]byte{}, value...)}
}

var offerAudio = []byte{1, 5, 0xf7, 9, 0xe4, 0xbb, 7}
var offerVideo = []byte{1, 5, 0xf7, 9, 0xe0, 0xfa, 0x13}
var preaccept = []byte{1, 5, 0xff, 9, 0xe4, 0xbb, 7}

func BuildOffer(v SignalID, video bool, destinations []waBinary.Node, publicDeviceIdentity, privacyToken []byte) (waBinary.Node, error) {
	if len(destinations) == 0 || len(destinations) > 100 || len(publicDeviceIdentity) > 4096 || len(privacyToken) > 4096 {
		return waBinary.Node{}, ErrSignal
	}
	seen := map[types.JID]bool{}
	needsIdentity := false
	for _, d := range destinations {
		j, ok := d.Attrs["jid"].(types.JID)
		if d.Tag != "to" || !ok || !validPeer(j) || seen[j] {
			return waBinary.Node{}, ErrSignal
		}
		seen[j] = true
		c := d.GetChildren()
		if len(c) != 1 || c[0].Tag != "enc" {
			return waBinary.Node{}, ErrSignal
		}
		ct, ok := c[0].Content.([]byte)
		typ, _ := c[0].Attrs["type"].(string)
		if !ok || len(ct) == 0 || len(ct) > 65536 || (typ != "msg" && typ != "pkmsg") {
			return waBinary.Node{}, ErrSignal
		}
		needsIdentity = needsIdentity || typ == "pkmsg"
	}
	if needsIdentity && len(publicDeviceIdentity) == 0 {
		return waBinary.Node{}, ErrSignal
	}
	var children []waBinary.Node
	if len(privacyToken) > 0 {
		children = append(children, waBinary.Node{Tag: "privacy", Content: append([]byte{}, privacyToken...)})
	}
	children = append(children, audio("8000"), audio("16000"))
	cap := offerAudio
	if video {
		cap = offerVideo
		children = append(children, node("video", waBinary.Attrs{"enc": "h.264", "dec": "H264", "screen_width": "1920", "screen_height": "1080", "device_orientation": "0"}))
	}
	children = append(children, node("net", waBinary.Attrs{"medium": "3"}), capability(cap), waBinary.Node{Tag: "destination", Content: destinations}, encOpt())
	if len(publicDeviceIdentity) > 0 {
		children = append(children, waBinary.Node{Tag: "device-identity", Content: append([]byte{}, publicDeviceIdentity...)})
	}
	return callNode(v, "offer", nil, children)
}
func BuildPreaccept(v SignalID) (waBinary.Node, error) {
	return callNode(v, "preaccept", nil, []waBinary.Node{audio("16000"), encOpt(), capability(preaccept)})
}
func BuildAccept(v SignalID, video bool) (waBinary.Node, error) {
	children := []waBinary.Node{audio("16000"), node("net", waBinary.Attrs{"medium": "2"}), encOpt()}
	if video {
		children = append(children, node("video", waBinary.Attrs{"enc": "h.264"}))
	}
	return callNode(v, "accept", nil, children)
}
func BuildReject(v SignalID) (waBinary.Node, error) {
	v.Peer = v.Peer.ToNonAD()
	return callNode(v, "reject", nil, nil)
}
func BuildTerminate(v SignalID, reason string) (waBinary.Node, error) {
	switch reason {
	case "", "hangup", "timeout", "busy", "rejected", "accepted_elsewhere", "failed":
	default:
		return waBinary.Node{}, ErrSignal
	}
	attrs := waBinary.Attrs{}
	if reason != "" {
		attrs["reason"] = reason
	}
	return callNode(v, "terminate", attrs, nil)
}

// BuildNormalTerminate follows the Node driver: normal user/timeout end
// is a terminate with NO invented reason, and the two elapsed duration
// attributes when a call was connected. The exact accepted device is kept.
func BuildNormalTerminate(v SignalID, durationMS *int64) (waBinary.Node, error) {
	attrs := waBinary.Attrs{}
	if durationMS != nil {
		if *durationMS < 0 {
			return waBinary.Node{}, ErrSignal
		}
		ms := strconv.FormatInt(*durationMS, 10)
		attrs["duration"] = ms
		attrs["audio_duration"] = ms
	}
	return callNode(v, "terminate", attrs, nil)
}
func BuildMute(v SignalID, muted bool) (waBinary.Node, error) {
	value := "0"
	if muted {
		value = "1"
	}
	return callNode(v, "mute_v2", waBinary.Attrs{"mute-state": value}, nil)
}

// BuildAcceptedTransport selects the original relay network transport after
// the correlated remote accept. It never claims connectivity by itself.
// BuildInitialTransport mirrors the reference caller's initial relay transport.
func BuildInitialTransport(v SignalID) (waBinary.Node, error) {
	v.Peer = v.Peer.ToNonAD()
	return callNode(v, "transport", waBinary.Attrs{"transport-message-type": "0", "p2p-cand-round": "0"}, []waBinary.Node{node("net", waBinary.Attrs{"medium": "2", "protocol": "0"})})
}
func BuildAcceptedTransport(v SignalID) (waBinary.Node, error) {
	return callNode(v, "transport", waBinary.Attrs{"transport-message-type": "1", "p2p-cand-round": "1"}, []waBinary.Node{node("net", waBinary.Attrs{"medium": "2", "protocol": "0"})})
}

// BuildRelayLatency reports only the announced public relay addresses and
// measured/advertised latency; no token, ICE password or media key is sent.
// The caller supplies participants verified as belonging to this call.
func BuildRelayLatency(v SignalID, ack RelayAck, destinations []types.JID) (waBinary.Node, error) {
	if len(destinations) > 16 {
		return waBinary.Node{}, ErrSignal
	}
	seen := map[string]bool{}
	var children []waBinary.Node
	for _, candidate := range ack.Candidates {
		if candidate.Name == "" || seen[candidate.Name] || !dialableRelayAddress(candidate.Address) {
			continue
		}
		seen[candidate.Name] = true
		ip := candidate.Address.Addr().AsSlice()
		raw := append([]byte{}, ip...)
		raw = append(raw, byte(candidate.Address.Port()>>8), byte(candidate.Address.Port()))
		var latency uint64 = 0x2000000
		if candidate.RTT != nil {
			latency += uint64(*candidate.RTT)
		}
		children = append(children, waBinary.Node{Tag: "te", Attrs: waBinary.Attrs{"latency": fmt.Sprint(latency), "relay_name": candidate.Name}, Content: raw})
	}
	if len(children) == 0 {
		return waBinary.Node{}, ErrRelayUnavailable
	}
	if len(destinations) > 0 {
		var list []waBinary.Node
		unique := map[types.JID]bool{}
		for _, d := range destinations {
			if !validPeer(d) || unique[d] {
				return waBinary.Node{}, ErrSignal
			}
			unique[d] = true
			list = append(list, node("to", waBinary.Attrs{"jid": d}))
		}
		children = append(children, waBinary.Node{Tag: "destination", Content: list})
	}
	v.Peer = v.Peer.ToNonAD()
	return callNode(v, "relaylatency", nil, children)
}
