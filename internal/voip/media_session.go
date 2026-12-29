package voip

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	voipAudio "connect-api-go/internal/voip/audio"
	"go.mau.fi/whatsmeow/types"
)

const (
	audioPT           = 120
	videoPT           = 97
	videoRTX          = 103
	mediaTagLen       = 4
	waRTPProfile      = 0xdebe
	videoPayloadLimit = 798
)

var ErrMediaNotReady = errors.New("voip: accepted media session is not ready")

// MediaConfig is supplied only by the authenticated signaling owner. The
// keys may differ when the selected device returns its own encrypted key.
// Never derive a key from an unverified alias or accept this from HTTP.
type MediaConfig struct {
	Signal                                              SignalID
	OwnDevice, PeerDevice                               types.JID
	VerifiedPeerAlias                                   types.JID `json:"-"` // pre-verified by owning native store
	SendCallKey, ReceiveCallKey                         [32]byte  `json:"-"`
	SelfAudio, PeerAudio, SelfVideo, PeerVideo, PeerRTX uint32
}

func (MediaConfig) String() string     { return "voip media config (keys redacted)" }
func (c MediaConfig) GoString() string { return c.String() }

func mediaDevice(j types.JID) (string, error) {
	if !validPeer(j) || j.RawAgent != 0 || j.Integrator != 0 || strings.Trim(j.User, "0123456789") != "" || len(j.User) > 30 {
		return "", ErrSignal
	}
	// JID.String omits device zero, but the original HKDF includes :0.
	return fmt.Sprintf("%s:%d@%s", j.User, j.Device, j.Server), nil
}

type MediaStats struct {
	AudioSent, AudioReceived, VideoSent, VideoReceived, Rejected, Dropped uint64
}
type MediaSession struct {
	call     *Call
	id       SignalID
	relay    Relay
	driver   *voipAudio.Driver
	rtp      *SRTP
	rtcp     *SRTCP
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	video    chan VideoFrame
	keyframe chan struct{}
	// Only capture/send code takes sendMu. Relay closes after producers exit.
	sendMu                                                                sync.Mutex
	audioSeq, videoSeq, frameNumber, transportSeq                         uint16
	audioTimestamp                                                        uint32
	firstAudio                                                            bool
	captured                                                              bool
	lastCaptureUs                                                         uint64
	selfAudio, selfVideo, peerVideo, peerRTX                              uint32
	peerAudio                                                             uint32 // owned by receive loop, latched only after decoding
	lastAudioSeq                                                          uint16
	audioLatched                                                          bool
	videoEnabled                                                          bool
	receiver                                                              H264Receiver
	feedbackAt                                                            time.Time
	requestAt                                                             time.Time
	audioSent, audioReceived, videoSent, videoReceived, rejected, dropped atomic.Uint64
}

// StartRegisteredMedia establishes the media driver only for an already
// accepted call with an authenticated relay registration. Neither acceptance
// nor registration itself makes the call Active. It takes ownership of the
// relay and codec on success; caller retains them on error.
func StartRegisteredMedia(ctx context.Context, call *Call, relay *registeredRelay, cfg MediaConfig, codec voipAudio.Codec) (*MediaSession, error) {
	if relay == nil || !relay.Registration().Authenticated {
		return nil, ErrMediaNotReady
	}
	return newMediaSession(ctx, call, relay, cfg, codec)
}
func newMediaSession(ctx context.Context, call *Call, relay Relay, cfg MediaConfig, codec voipAudio.Codec) (*MediaSession, error) {
	if ctx == nil || ctx.Err() != nil || call == nil || relay == nil || codec == nil || !cfg.Signal.valid() {
		return nil, ErrMediaNotReady
	}
	select {
	case <-relay.Done():
		return nil, ErrRelayClosed
	default:
	}
	own, err := mediaDevice(cfg.OwnDevice)
	if err != nil {
		return nil, err
	}
	peer, err := mediaDevice(cfg.PeerDevice)
	if err != nil || own == peer || !mediaPeerMatches(cfg.Signal, cfg.PeerDevice, cfg.VerifiedPeerAlias) {
		return nil, ErrSignal
	}
	view := call.Snapshot()
	if view.State != Connecting {
		return nil, ErrTransition
	}
	seen := map[uint32]bool{}
	ids := []uint32{cfg.SelfAudio, cfg.PeerAudio}
	if view.Video {
		ids = append(ids, cfg.SelfVideo, cfg.PeerVideo, cfg.PeerRTX)
	} else if cfg.SelfVideo != 0 || cfg.PeerVideo != 0 || cfg.PeerRTX != 0 {
		return nil, ErrSignal
	}
	for _, id := range ids {
		if id == 0 || seen[id] {
			return nil, ErrSignal
		}
		seen[id] = true
	}
	tx, err := DeriveDeviceKey(cfg.SendCallKey, own)
	if err != nil {
		return nil, err
	}
	rx, err := DeriveDeviceKey(cfg.ReceiveCallKey, peer)
	if err != nil {
		return nil, err
	}
	media, err := NewSRTP(tx, rx, mediaTagLen, mediaTagLen)
	if err != nil {
		return nil, err
	}
	control, err := NewSRTCP(tx, rx, mediaTagLen)
	if err != nil {
		return nil, err
	}
	driver, err := voipAudio.NewDriver(codec)
	if err != nil {
		return nil, err
	}
	var seed [10]byte
	if _, err = rand.Read(seed[:]); err != nil {
		return nil, err
	}
	if err = call.claimMedia(cfg.Signal); err != nil {
		return nil, err
	}
	job, cancel := context.WithCancel(ctx)
	s := &MediaSession{call: call, id: cfg.Signal, relay: relay, driver: driver, rtp: media, rtcp: control, ctx: job, cancel: cancel, done: make(chan struct{}), video: make(chan VideoFrame, 2), keyframe: make(chan struct{}, 1),
		audioSeq: binary.BigEndian.Uint16(seed[:2]), videoSeq: binary.BigEndian.Uint16(seed[2:4]), audioTimestamp: binary.BigEndian.Uint32(seed[4:8]), transportSeq: binary.BigEndian.Uint16(seed[8:]), firstAudio: true,
		selfAudio: cfg.SelfAudio, peerAudio: cfg.PeerAudio, selfVideo: cfg.SelfVideo, peerVideo: cfg.PeerVideo, peerRTX: cfg.PeerRTX, videoEnabled: view.Video}
	go s.run()
	return s, nil
}

func (s *MediaSession) running() bool {
	return s.ctx.Err() == nil && s.call.Snapshot().State != Ended
}
func (s *MediaSession) run() {
	defer close(s.done)
	defer close(s.video)
	defer close(s.keyframe)
	// Audio ticker is stopped and producers joined before codec/relay cleanup.
	audioDone := make(chan struct{})
	go func() { defer close(audioDone); _ = s.driver.Run(s.ctx, s.transmitAudio); s.cancel() }()
	defer func() {
		s.cancel()
		<-audioDone
		s.sendMu.Lock()
		_ = s.driver.Close()
		_ = s.relay.Close()
		s.sendMu.Unlock()
		_ = s.call.Transition("connection-lost", s.id)
	}()
	// A connected relay cannot hold an unanswered media session indefinitely.
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.relay.Done():
			return
		case <-timer.C:
			if s.call.Snapshot().State != Active {
				_ = s.call.Transition("timeout", s.id)
				return
			}
		case p, ok := <-s.relay.Packets():
			if !ok || !s.running() {
				return
			}
			s.acceptPacket(p)
		}
	}
}
func (s *MediaSession) transmitAudio(payload []byte) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if !s.running() {
		return ErrRelayClosed
	}
	h := RTPHeader{Sequence: s.audioSeq, Timestamp: s.audioTimestamp, SSRC: s.selfAudio, PayloadType: audioPT, Marker: s.firstAudio}
	s.audioSeq++
	s.audioTimestamp += voipAudio.FrameSamples
	s.firstAudio = false
	p, err := BuildRTPWithExtension(h, payload, waRTPProfile, nil)
	if err != nil {
		return err
	}
	p, err = s.rtp.Protect(p)
	if err != nil {
		return err
	}
	if err = s.relay.Send(p); errors.Is(err, ErrRelayBackpressure) {
		s.dropped.Add(1)
		return nil
	}
	if err == nil {
		s.audioSent.Add(1)
	}
	return err
}
func (s *MediaSession) activate() {
	if s.call.Snapshot().State == Connecting {
		_ = s.call.Transition("authenticated-media", s.id)
	}
}
func (s *MediaSession) acceptPacket(packet []byte) {
	if len(packet) < 2 || packet[0]>>6 != 2 {
		s.rejected.Add(1)
		return
	}
	if packet[1] >= 192 && packet[1] <= 223 {
		s.acceptFeedback(packet)
		return
	}
	h, err := ParseRTPHeader(packet)
	if err != nil || h.SSRC == 0 || h.SSRC == s.selfAudio || h.SSRC == s.selfVideo {
		s.rejected.Add(1)
		return
	}
	switch h.PayloadType {
	case audioPT:
		if h.SSRC == s.peerVideo || h.SSRC == s.peerRTX {
			s.rejected.Add(1)
			return
		}
	case videoPT:
		if !s.videoEnabled || h.SSRC != s.peerVideo {
			s.rejected.Add(1)
			return
		}
	case videoRTX:
		if !s.videoEnabled || h.SSRC != s.peerRTX {
			s.rejected.Add(1)
			return
		}
	default:
		s.rejected.Add(1)
		return
	}
	plain, err := s.rtp.Unprotect(packet)
	if err != nil {
		s.rejected.Add(1)
		return
	}
	end := len(plain)
	if h.Padding {
		end -= int(plain[end-1])
	}
	payload := plain[h.Size:end]
	if len(payload) == 0 {
		s.rejected.Add(1)
		return
	}
	if h.PayloadType == audioPT {
		// Only one audio stream is accepted. Any change from the signaled
		// SSRC can be latched once, after authenticated successful decoding.
		if s.audioLatched && (h.SSRC != s.peerAudio || uint16(h.Sequence-s.lastAudioSeq) == 0 || uint16(h.Sequence-s.lastAudioSeq) >= 32768) {
			s.rejected.Add(1)
			return
		}
		err = s.driver.AcceptEncoded(payload)
		if err != nil && !errors.Is(err, voipAudio.ErrBackpressure) {
			s.rejected.Add(1)
			return
		}
		// A full playout queue has still advanced the native decoder.
		// Latch the authenticated sequence even when dropping live PCM.
		s.peerAudio = h.SSRC
		s.lastAudioSeq = h.Sequence
		s.audioLatched = true
		if err != nil {
			s.dropped.Add(1)
			return
		}
		s.audioReceived.Add(1)
		s.activate()
		return
	}
	seq := h.Sequence
	if h.PayloadType == videoRTX {
		if len(payload) < 3 {
			s.rejected.Add(1)
			return
		}
		seq = binary.BigEndian.Uint16(payload[:2])
		payload = payload[2:]
	}
	if f := s.receiver.Push(payload, h.Timestamp, h.Marker, seq); f != nil {
		s.videoReceived.Add(1)
		s.activate()
		select {
		case s.video <- *f:
		default:
			s.dropped.Add(1)
		}
	}
}
func videoExtension(key, first bool, frame, transport uint16) []byte {
	n := 12
	if first {
		n = 16
	}
	p := make([]byte, n)
	p[0] = 0x30
	if first {
		p[0] = 0x32
	}
	p[1] = 0x20
	if key {
		p[1] = 0x08
	}
	i := 2
	if first {
		binary.BigEndian.PutUint16(p[i:i+2], frame)
		i += 2
	}
	p[i] = 0x51
	p[i+3] = 0x61
	p[i+6] = 0x91
	binary.BigEndian.PutUint16(p[i+7:i+9], transport)
	return p
}

// SendVideo sends an Annex-B access unit, with the same WA header extensions
// and 90 kHz clock as the original driver. Backpressure is not retried.
func (s *MediaSession) SendVideo(data []byte, captureUs uint64) (int, error) {
	if !s.videoEnabled || !s.running() || s.call.Snapshot().State != Active {
		return 0, ErrMediaNotReady
	}
	// Keep conversion representable even for absolute microsecond clocks.
	if captureUs > 1<<56 {
		return 0, ErrVideo
	}
	nals, err := splitNALs(data, true)
	if err != nil || len(nals) == 0 {
		return 0, ErrVideo
	}
	key := false
	for _, n := range nals {
		if n[0]&31 == 5 || n[0]&31 == 7 || n[0]&31 == 8 {
			key = true
		}
	}
	parts, err := PacketizeWhatsAppH264(data, videoPayloadLimit)
	if err != nil || len(parts) == 0 {
		return 0, ErrVideo
	}
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if !s.running() || s.call.Snapshot().State != Active {
		return 0, ErrMediaNotReady
	}
	if s.captured && (captureUs <= s.lastCaptureUs || captureUs-s.lastCaptureUs < 31333) {
		return 0, ErrVideo
	}
	s.captured = true
	s.lastCaptureUs = captureUs
	frame := s.frameNumber
	s.frameNumber++
	ts := uint32(captureUs * 9 / 100)
	for i, payload := range parts {
		if !s.running() {
			return i, ErrRelayClosed
		}
		h := RTPHeader{Sequence: s.videoSeq, Timestamp: ts, SSRC: s.selfVideo, PayloadType: videoPT, Marker: i == len(parts)-1}
		s.videoSeq++
		ext := videoExtension(key, i == 0, frame, s.transportSeq)
		s.transportSeq++
		p, err := BuildRTPWithExtension(h, payload, waRTPProfile, ext)
		if err == nil {
			p, err = s.rtp.Protect(p)
		}
		if err == nil {
			err = s.relay.Send(p)
		}
		if err != nil {
			s.dropped.Add(1)
			select {
			case s.keyframe <- struct{}{}:
			default:
			}
			return i, err
		}
		s.videoSent.Add(1)
	}
	return len(parts), nil
}
func (s *MediaSession) acceptFeedback(packet []byte) {
	if !s.videoEnabled {
		return
	}
	p, err := s.rtcp.Unprotect(packet)
	if err != nil {
		s.rejected.Add(1)
		return
	}
	for pos := 0; pos < len(p); {
		size := (int(binary.BigEndian.Uint16(p[pos+2:pos+4])) + 1) * 4
		v := p[pos : pos+size]
		pos += size
		if len(v) < 12 || v[1] != 206 || v[0]&32 != 0 {
			continue
		}
		request := false
		switch v[0] & 31 {
		case 1:
			request = len(v) == 12 && binary.BigEndian.Uint32(v[8:12]) == s.selfVideo
		case 4:
			if (len(v)-12)%8 == 0 {
				for i := 12; i+8 <= len(v); i += 8 {
					if binary.BigEndian.Uint32(v[i:i+4]) == s.selfVideo {
						request = true
					}
				}
			}
		}
		if request && s.call.Snapshot().State == Active && time.Since(s.feedbackAt) >= 500*time.Millisecond {
			s.feedbackAt = time.Now()
			select {
			case s.keyframe <- struct{}{}:
			default:
			}
		}
	}
}
func (s *MediaSession) RequestKeyFrame() error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if !s.videoEnabled || !s.running() || s.call.Snapshot().State != Active {
		return ErrMediaNotReady
	}
	if time.Since(s.requestAt) < 500*time.Millisecond {
		return ErrRelayBackpressure
	}
	p, err := s.rtcp.Protect(PictureLossIndication(s.selfVideo, s.peerVideo))
	if err != nil {
		return err
	}
	s.requestAt = time.Now()
	return s.relay.Send(p)
}
func (s *MediaSession) FeedPCM(p []int16) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if !s.running() {
		return ErrRelayClosed
	}
	return s.driver.FeedPCM(p)
}
func (s *MediaSession) ReadPCM() ([]int16, bool) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if !s.running() {
		return nil, false
	}
	return s.driver.ReadPCM()
}
func (s *MediaSession) SetMuted(value bool) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if !s.running() {
		return ErrRelayClosed
	}
	event := "unmute"
	if value {
		event = "mute"
	}
	if err := s.call.Transition(event, s.id); err != nil {
		return err
	}
	s.driver.SetMuted(value)
	return nil
}
func (s *MediaSession) Video() <-chan VideoFrame          { return s.video }
func (s *MediaSession) KeyFrameRequests() <-chan struct{} { return s.keyframe }
func (s *MediaSession) Done() <-chan struct{}             { return s.done }
func (s *MediaSession) Close() error                      { s.cancel(); <-s.done; return nil }
func (s *MediaSession) Stats() MediaStats {
	return MediaStats{AudioSent: s.audioSent.Load(), AudioReceived: s.audioReceived.Load(), VideoSent: s.videoSent.Load(), VideoReceived: s.videoReceived.Load(), Rejected: s.rejected.Load(), Dropped: s.dropped.Load()}
}
