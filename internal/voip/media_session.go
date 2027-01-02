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
	Streams                                             RelayStreams      `json:"-"`
	PeerVideoCandidates                                 []uint32          `json:"-"`
	PeerRTXPrimary                                      map[uint32]uint32 `json:"-"`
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
	AudioSent, AudioReceived, VideoSent, VideoReceived, Rejected, Dropped                                                                                                                   uint64
	VideoRTP, VideoAuthenticated, VideoAuthFailed, VideoFramesQueued, VideoRTX, VideoFeedback, VideoReplay, RegisteredRelays, VideoTimestampFrames                                          uint64
	VideoAssemblyGaps, VideoDamagedUnits, VideoAwaitIDR, VideoLatePackets, VideoReorderBuffered, VideoReorderExpired, VideoQueueDrops, VideoStreamSwitches                                  uint64
	VideoNALSingle, VideoNALSTAP, VideoNALFU, VideoNALOther, VideoKeyframeHints, VideoKeyframesAssembled, VideoIncompleteFU, VideoMalformedNAL, VideoFragmentMismatch, VideoFeedbackTargets uint64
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
	ending   atomic.Bool
	// Only capture/send code takes sendMu. Relay closes after producers exit.
	sendMu                                        sync.Mutex
	audioSeq, videoSeq, frameNumber, transportSeq uint16
	audioTimestamp                                uint32
	firstAudio                                    bool
	captured                                      bool
	lastCaptureUs                                 uint64
	selfAudio, selfVideo, peerVideo, peerRTX      uint32
	peerAudio                                     uint32 // owned by receive loop, latched only after decoding
	lastAudioSeq                                  uint16
	audioLatched                                  bool
	videoEnabled                                  bool
	// Receive-loop owned assemblers/subscriptions. The active video target
	// is published only after a complete authenticated IDR; send-side RTCP
	// reads it atomically without exposing unauthenticated SSRCs.
	videoReceivers                                                                                                                                                                          map[uint32]*H264Receiver
	videoQueueNeedsIDR                                                                                                                                                                      bool
	videoQueueStreamChanged                                                                                                                                                                 bool
	videoLastFrameAt                                                                                                                                                                        atomic.Int64
	peerVideoCandidates                                                                                                                                                                     []uint32
	peerRTXPrimary                                                                                                                                                                          map[uint32]uint32
	videoTarget                                                                                                                                                                             atomic.Uint32
	learnedFeedbackTargets                                                                                                                                                                  []uint32 // guarded by sendMu; authenticated primary only
	videoNALSingle, videoNALSTAP, videoNALFU, videoNALOther, videoKeyframeHints, videoKeyframesAssembled, videoIncompleteFU, videoMalformedNAL, videoFragmentMismatch, videoFeedbackTargets atomic.Uint64
	videoStreams                                                                                                                                                                            RelayStreams
	selfStreams                                                                                                                                                                             map[uint32]bool
	videoCNAME                                                                                                                                                                              []byte
	videoPackets, videoOctets, lastVideoRTP                                                                                                                                                 uint32
	lastVideoSent                                                                                                                                                                           time.Time
	initialFeedbackSent                                                                                                                                                                     bool
	startupFeedbackAttempts                                                                                                                                                                 uint8
	pliAttempts, firSequence                                                                                                                                                                uint8
	feedbackAt                                                                                                                                                                              time.Time
	requestAt                                                                                                                                                                               time.Time
	audioSent, audioReceived, videoSent, videoReceived, rejected, dropped                                                                                                                   atomic.Uint64
	videoRTP, videoAuthenticated, videoAuthFailed, videoFramesQueued, videoRTX, videoFeedback, videoReplay, videoTimestampFrames                                                            atomic.Uint64
	videoAssemblyGaps, videoDamagedUnits, videoAwaitIDR, videoLatePackets, videoReorderBuffered, videoReorderExpired, videoQueueDrops, videoStreamSwitches                                  atomic.Uint64
}

// StartRegisteredMedia establishes the media driver only for an already
// accepted call with an authenticated relay registration. Neither acceptance
// nor registration itself makes the call Active. It takes ownership of the
// relay and codec on success; caller retains them on error.
func StartRegisteredMedia(ctx context.Context, call *Call, relay RegisteredMediaRelay, cfg MediaConfig, codec voipAudio.Codec) (*MediaSession, error) {
	switch r := relay.(type) {
	case *registeredRelay:
		if r == nil {
			return nil, ErrMediaNotReady
		}
	case *videoRelayGroup:
		if r == nil {
			return nil, ErrMediaNotReady
		}
	default:
		return nil, ErrMediaNotReady
	}
	if !relay.Registration().Authenticated {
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
	streams := cfg.Streams
	if len(streams.Self) == 0 {
		streams.Self = []uint32{cfg.SelfAudio}
		streams.Peer = []uint32{cfg.PeerAudio}
		if view.Video {
			streams.Self = append(streams.Self, cfg.SelfVideo)
			streams.Peer = append(streams.Peer, cfg.PeerVideo, cfg.PeerRTX)
		}
	}
	streams, err = checkedStreams(streams)
	if err != nil {
		return nil, err
	}
	selfStreams := map[uint32]bool{}
	for _, ssrc := range streams.Self {
		selfStreams[ssrc] = true
	}
	var cname []byte
	if view.Video {
		var random [18]byte
		if _, err = rand.Read(random[:]); err != nil {
			return nil, err
		}
		cname = append([]byte(nil), random[:]...)
	}
	if err = call.claimMedia(cfg.Signal); err != nil {
		return nil, err
	}
	job, cancel := context.WithCancel(ctx)
	s := &MediaSession{call: call, id: cfg.Signal, relay: relay, driver: driver, rtp: media, rtcp: control, ctx: job, cancel: cancel, done: make(chan struct{}), video: make(chan VideoFrame, 2), keyframe: make(chan struct{}, 1),
		audioSeq: binary.BigEndian.Uint16(seed[:2]), videoSeq: binary.BigEndian.Uint16(seed[2:4]), audioTimestamp: binary.BigEndian.Uint32(seed[4:8]), transportSeq: binary.BigEndian.Uint16(seed[8:]), firstAudio: true,
		selfAudio: cfg.SelfAudio, peerAudio: cfg.PeerAudio, selfVideo: cfg.SelfVideo, peerVideo: cfg.PeerVideo, peerRTX: cfg.PeerRTX, videoEnabled: view.Video, videoReceivers: map[uint32]*H264Receiver{}, videoStreams: streams, selfStreams: selfStreams, videoCNAME: cname}
	if view.Video {
		s.peerVideoCandidates = []uint32{cfg.PeerVideo}
		s.peerRTXPrimary = map[uint32]uint32{cfg.PeerRTX: cfg.PeerVideo}
		for _, candidate := range cfg.PeerVideoCandidates {
			if candidate == 0 || candidate == cfg.PeerAudio || selfStreams[candidate] || candidate == cfg.PeerVideo || len(s.peerVideoCandidates) >= 7 {
				continue
			}
			s.peerVideoCandidates = append(s.peerVideoCandidates, candidate)
		}
		for r, p := range cfg.PeerRTXPrimary {
			for _, candidate := range s.peerVideoCandidates {
				if candidate == p && r != 0 && r != cfg.PeerAudio && !selfStreams[r] && len(s.peerRTXPrimary) < 8 {
					s.peerRTXPrimary[r] = p
					break
				}
			}
		}
		s.videoReceivers[cfg.PeerVideo] = &H264Receiver{awaitIDR: true}
	}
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
	var feedback <-chan time.Time
	var subscription <-chan time.Time
	var reorderTick <-chan time.Time
	var lastVerifiedRouteCount uint64
	if s.videoEnabled {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		feedback = t.C
		r := time.NewTicker(5 * time.Second)
		defer r.Stop()
		subscription = r.C
		reorder := time.NewTicker(15 * time.Millisecond)
		defer reorder.Stop()
		reorderTick = reorder.C
	}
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
		case now := <-feedback:
			if s.call.Snapshot().State == Active {
				_ = s.sendVideoSenderReport(now)
				routes := uint64(0)
				if r, ok := s.relay.(interface{ RegisteredRouteCount() uint64 }); ok {
					routes = r.RegisteredRouteCount()
				}
				newRoute := routes > lastVerifiedRouteCount
				if routes > lastVerifiedRouteCount {
					lastVerifiedRouteCount = routes
				}
				stale := s.videoReceived.Load() > 0 && now.UnixNano()-s.videoLastFrameAt.Load() >= int64(1500*time.Millisecond)
				if !s.initialFeedbackSent || stale || (s.videoReceived.Load() == 0 && (s.startupFeedbackAttempts < 3 || newRoute)) {
					s.initialFeedbackSent = true
					s.startupFeedbackAttempts++
					_ = s.RequestKeyFrame()
				}
			}
		case now := <-reorderTick:
			for mediaSSRC, receiver := range s.videoReceivers {
				before := receiver.stats
				frames := receiver.FlushReorder(now)
				s.recordVideoAssembly(before, receiver.stats)
				s.acceptVideoFrames(mediaSSRC, frames, now)
				if receiver.stats.Gaps > before.Gaps && s.call.Snapshot().State == Active {
					_ = s.RequestKeyFrame()
				}
			}
		case <-subscription:
			if s.call.Snapshot().State == Active {
				s.refreshVideoSubscriptions()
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
	// Prevent any already-encoded microphone frame from escaping once a
	// hangup was accepted locally; the signaling connection stays open.
	if s.ending.Load() {
		return nil
	}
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
	if err != nil || h.SSRC == 0 || s.selfStreams[h.SSRC] {
		s.rejected.Add(1)
		return
	}
	switch h.PayloadType {
	case audioPT:
		if h.SSRC == s.peerVideo || s.peerRTXPrimary[h.SSRC] != 0 || s.videoReceivers[h.SSRC] != nil {
			s.rejected.Add(1)
			return
		}
	case videoPT:
		s.videoRTP.Add(1)
		if !s.videoEnabled || h.SSRC == s.peerAudio || s.peerRTXPrimary[h.SSRC] != 0 {
			s.rejected.Add(1)
			return
		}
	case videoRTX:
		s.videoRTP.Add(1)
		s.videoRTX.Add(1)
		if !s.videoEnabled || s.peerRTXPrimary[h.SSRC] == 0 {
			s.rejected.Add(1)
			return
		}
	default:
		s.rejected.Add(1)
		return
	}
	plain, err := s.rtp.Unprotect(packet)
	if err != nil {
		if h.PayloadType == videoPT || h.PayloadType == videoRTX {
			if errors.Is(err, ErrReplay) {
				s.videoReplay.Add(1)
			} else {
				s.videoAuthFailed.Add(1)
			}
		}
		s.rejected.Add(1)
		return
	}
	if h.PayloadType == videoPT || h.PayloadType == videoRTX {
		s.videoAuthenticated.Add(1)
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
	mediaSSRC := h.SSRC
	if h.PayloadType == videoRTX {
		if len(payload) < 3 {
			s.rejected.Add(1)
			return
		}
		seq = binary.BigEndian.Uint16(payload[:2])
		payload = payload[2:]
		mediaSSRC = s.peerRTXPrimary[h.SSRC]
		// A retransmission is a repair, never a new stream or sequence
		// anchor. Timestamp values are not unique across primary SSRCs.
		// Use only the verified RTX-to-primary mapping, and accept the
		// original sequence within this primary's bounded repair window.
		receiver := s.videoReceivers[mediaSSRC]
		if receiver == nil || !receiver.seqInitialized || !receiver.initialized {
			s.rejected.Add(1)
			return
		}
		delta := uint16(seq - receiver.lastSeq)
		if delta == 0 || delta > h264ReorderWindow || h.Timestamp-receiver.timestamp >= 0x80000000 {
			s.rejected.Add(1)
			return
		}
	} else {
		// Never learn an SSRC until SRTP authentication succeeded. Keep
		// the bounded receiver/relay budget, and never mix assemblers.
		if s.videoReceivers[mediaSSRC] == nil {
			if len(s.videoReceivers) >= 8 || !validH264RTPPayload(payload) {
				s.rejected.Add(1)
				return
			}
			// A stream ID already subscribed as auxiliary is safe to
			// learn only as a primary after authentication, without duplication.
			seen := false
			for _, id := range s.videoStreams.Peer {
				if id == mediaSSRC {
					seen = true
					break
				}
			}
			if !seen {
				if len(s.videoStreams.Peer) >= 16 {
					s.rejected.Add(1)
					return
				}
				s.videoStreams.Peer = append(s.videoStreams.Peer, mediaSSRC)
			}
			s.videoReceivers[mediaSSRC] = &H264Receiver{awaitIDR: true}
			s.refreshVideoSubscriptions()
		}
		s.rememberVideoFeedbackTarget(mediaSSRC)
	}
	r := s.videoReceivers[mediaSSRC]
	if r == nil {
		s.rejected.Add(1)
		return
	}
	// Camera resume with authenticated, forward SRTP packet index and a
	// backward RTP clock: reset the assembler only at a keyframe payload.
	// Do NOT reset SRTP replay windows or accept an unauthenticated restart.
	if h.PayloadType == videoPT && r.initialized && h.Timestamp-r.timestamp >= 0x80000000 && uint16(seq-r.lastSeq) > 0 && uint16(seq-r.lastSeq) < 32768 && keyH264RTPPayload(payload) {
		// Late authenticated IDRs must not reset a newer stream.
		stats := r.stats
		*r = H264Receiver{awaitIDR: true, stats: stats}
	}
	// Record only coarse authenticated packet classes, never bytes or SSRCs.
	switch typ := payload[0] & 31; {
	case typ >= 1 && typ <= 23:
		s.videoNALSingle.Add(1)
	case typ == 24:
		s.videoNALSTAP.Add(1)
	case typ == 28:
		s.videoNALFU.Add(1)
	default:
		s.videoNALOther.Add(1)
	}
	if keyH264RTPPayload(payload) {
		s.videoKeyframeHints.Add(1)
	}
	now := time.Now()
	before := r.stats
	frames := r.PushOrdered(payload, h.Timestamp, h.Marker, seq, now)
	s.recordVideoAssembly(before, r.stats)
	s.acceptVideoFrames(mediaSSRC, frames, now)
	if len(frames) == 0 && h.Marker && len(r.reorder) == 0 && s.call.Snapshot().State == Active {
		_ = s.RequestKeyFrame()
	}
}

func (s *MediaSession) recordVideoAssembly(before, after H264ReceiveStats) {
	s.videoAssemblyGaps.Add(after.Gaps - before.Gaps)
	s.videoDamagedUnits.Add(after.Damaged - before.Damaged)
	s.videoAwaitIDR.Add(after.AwaitIDR - before.AwaitIDR)
	s.videoLatePackets.Add(after.Late - before.Late)
	s.videoReorderBuffered.Add(after.ReorderBuffered - before.ReorderBuffered)
	s.videoReorderExpired.Add(after.ReorderExpired - before.ReorderExpired)
	s.videoKeyframesAssembled.Add(after.Keyframes - before.Keyframes)
	s.videoIncompleteFU.Add(after.IncompleteFU - before.IncompleteFU)
	s.videoMalformedNAL.Add(after.MalformedNAL - before.MalformedNAL)
	s.videoFragmentMismatch.Add(after.FragmentMismatch - before.FragmentMismatch)
}

// Pick one healthy primary. A different simulcast/device stream may take
// over only at a complete IDR when the current stream is no longer producing.
func (s *MediaSession) acceptVideoFrames(mediaSSRC uint32, frames []*VideoFrame, now time.Time) {
	for _, f := range frames {
		old := s.videoTarget.Load()
		if mediaSSRC != old {
			if !f.KeyFrame {
				continue
			}
			if old != 0 && now.UnixNano()-s.videoLastFrameAt.Load() < int64(900*time.Millisecond) {
				continue
			}
			s.videoTarget.Store(mediaSSRC)
			if old != 0 {
				s.videoStreamSwitches.Add(1)
				f.Discontinuity = true
				f.StreamChanged = true
			}
		}
		s.videoLastFrameAt.Store(now.UnixNano())
		s.videoReceived.Add(1)
		if s.videoQueueNeedsIDR {
			if !f.KeyFrame {
				s.dropped.Add(1)
				s.videoQueueDrops.Add(1)
				_ = s.RequestKeyFrame()
				continue
			}
			f.Discontinuity = true
			if s.videoQueueStreamChanged {
				f.StreamChanged = true
				s.videoQueueStreamChanged = false
			}
			s.videoQueueNeedsIDR = false
		}
		if f.KeyFrame {
			s.sendMu.Lock()
			s.pliAttempts = 0
			s.sendMu.Unlock()
		}
		if f.TimestampBoundary {
			s.videoTimestampFrames.Add(1)
		}
		s.activate()
		select {
		case s.video <- *f:
			s.videoFramesQueued.Add(1)
		default:
			// A dropped H.264 AU breaks dependency continuity. Keep latency bounded,
			// discard stale queued frames and demand a complete independent picture.
			s.dropped.Add(1)
			s.videoQueueDrops.Add(1)
			s.videoQueueNeedsIDR = true
			if f.StreamChanged {
				s.videoQueueStreamChanged = true
			}
			for i := 0; i < cap(s.video); i++ {
				select {
				case stale := <-s.video:
					if stale.StreamChanged {
						s.videoQueueStreamChanged = true
					}
					s.dropped.Add(1)
					s.videoQueueDrops.Add(1)
				default:
				}
			}
			if f.KeyFrame {
				f.Discontinuity = true
				f.StreamChanged = f.StreamChanged || s.videoQueueStreamChanged
				select {
				case s.video <- *f:
					s.videoFramesQueued.Add(1)
					s.videoQueueNeedsIDR = false
					s.videoQueueStreamChanged = false
				default:
				}
			}
			if s.videoQueueNeedsIDR {
				_ = s.RequestKeyFrame()
			}
		}
	}
}
func validH264RTPPayload(payload []byte) bool {
	if len(payload) == 0 || payload[0]&0x80 != 0 {
		return false
	}
	n := payload[0] & 31
	return n >= 1 && n <= 24 || n == 28 && len(payload) >= 3
}
func keyH264RTPPayload(payload []byte) bool {
	if !validH264RTPPayload(payload) {
		return false
	}
	n := payload[0] & 31
	if n == 5 || n == 7 || n == 8 {
		return true
	}
	if n == 28 {
		return payload[1]&0x80 != 0 && (payload[1]&31 == 5 || payload[1]&31 == 7 || payload[1]&31 == 8)
	}
	if n == 24 {
		for i := 1; i+2 <= len(payload); {
			size := int(binary.BigEndian.Uint16(payload[i : i+2]))
			i += 2
			if size < 1 || i+size > len(payload) {
				return false
			}
			n := payload[i] & 31
			if n == 5 || n == 7 || n == 8 {
				return true
			}
			i += size
		}
	}
	return false
}
func (s *MediaSession) refreshVideoSubscriptions() {
	if r, ok := s.relay.(interface{ UpdateStreams(RelayStreams) error }); ok {
		_ = r.UpdateStreams(s.videoStreams)
	}
}
func (s *MediaSession) sendVideoSenderReport(now time.Time) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if !s.videoEnabled || s.lastVideoSent.IsZero() || !s.running() || s.call.Snapshot().State != Active {
		return ErrMediaNotReady
	}
	delta := now.Sub(s.lastVideoSent)
	if delta < 0 {
		delta = 0
	}
	ts := s.lastVideoRTP + uint32(delta.Microseconds()*9/100)
	p, e := WhatsAppVideoSenderReportSDES(s.selfVideo, ts, s.videoPackets, s.videoOctets, now, s.videoCNAME)
	if e != nil {
		return e
	}
	p, e = s.rtcp.Protect(p)
	if e != nil {
		return e
	}
	return s.relay.Send(p)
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
	if s.ending.Load() || !s.videoEnabled || !s.running() || s.call.Snapshot().State != Active {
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
	if s.ending.Load() || !s.running() || s.call.Snapshot().State != Active {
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
		s.videoPackets++
		s.videoOctets += uint32(len(payload))
		s.lastVideoRTP = ts
		s.lastVideoSent = time.Now()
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
		case 1, 17:
			request = len(v) == 12 && binary.BigEndian.Uint32(v[8:12]) == s.selfVideo
		case 4, 20:
			if len(v) >= 20 && (len(v)-12)%8 == 0 {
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

// Keep every observed authenticated primary (bounded by the receiver budget).
// The receive loop and feedback callers share this list only under sendMu.
func (s *MediaSession) rememberVideoFeedbackTarget(ssrc uint32) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if len(s.learnedFeedbackTargets) >= 8 || ssrc == 0 {
		return
	}
	for _, id := range s.learnedFeedbackTargets {
		if id == ssrc {
			return
		}
	}
	s.learnedFeedbackTargets = append(s.learnedFeedbackTargets, ssrc)
}

// Called with sendMu. Before a healthy IDR or after a stall, prioritize actual
// authenticated primaries over still-provisional derived candidate slots. A
// new learned primary must never replace another from the recovery list.
func (s *MediaSession) videoFeedbackTargetList(active uint32, now time.Time) []uint32 {
	if active != 0 && now.UnixNano()-s.videoLastFrameAt.Load() < int64(1500*time.Millisecond) {
		return []uint32{active}
	}
	targets := make([]uint32, 0, 8)
	add := func(id uint32) {
		if id == 0 || len(targets) >= 8 {
			return
		}
		for _, v := range targets {
			if v == id {
				return
			}
		}
		targets = append(targets, id)
	}
	add(active)
	for _, id := range s.learnedFeedbackTargets {
		add(id)
	}
	for _, id := range s.peerVideoCandidates {
		add(id)
	}
	if len(targets) == 0 {
		add(s.peerVideo)
	}
	return targets
}

func (s *MediaSession) RequestKeyFrame() error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if !s.videoEnabled || !s.running() || s.call.Snapshot().State != Active {
		return ErrMediaNotReady
	}
	interval := 500 * time.Millisecond
	if s.pliAttempts >= 2 {
		interval = 750 * time.Millisecond
	}
	if time.Since(s.requestAt) < interval {
		return ErrRelayBackpressure
	}
	target := s.videoTarget.Load()
	targets := s.videoFeedbackTargetList(target, time.Now())
	s.videoFeedbackTargets.Store(uint64(len(targets)))
	// Before the first authenticated IDR the selected signaling device may
	// not own the video stream. Request recovery from every verified candidate.
	fir := s.pliAttempts >= 2
	s.requestAt = time.Now()
	if fir {
		s.pliAttempts = 0
	} else {
		s.pliAttempts++
	}
	var firstErr error
	for _, target := range targets {
		var request []byte
		if fir {
			request = FullIntraRequest(s.selfVideo, target, s.firSequence)
			s.firSequence++
		} else {
			request = WhatsAppVideoPictureLossIndication(s.selfVideo, target)
		}
		p, err := s.rtcp.Protect(request)
		if err == nil {
			err = s.relay.Send(p)
		}
		if err == nil {
			s.videoFeedback.Add(1)
		} else if firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Stop local capture and media sends immediately, but keep the connection
// for the authenticated termination ACK. Never unmute again.
func (s *MediaSession) PrepareEnd() {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	s.ending.Store(true)
	s.driver.SetMuted(true)
}
func (s *MediaSession) FeedPCM(p []int16) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if s.ending.Load() {
		return ErrMediaNotReady
	}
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
	if s.ending.Load() {
		return ErrMediaNotReady
	}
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
	routes := uint64(0)
	if g, ok := s.relay.(interface{ RegisteredRouteCount() uint64 }); ok {
		routes = g.RegisteredRouteCount()
	} else if r, ok := s.relay.(interface{ Registration() RegistrationView }); ok && r.Registration().Authenticated {
		routes = 1
	}
	return MediaStats{VideoNALSingle: s.videoNALSingle.Load(), VideoNALSTAP: s.videoNALSTAP.Load(), VideoNALFU: s.videoNALFU.Load(), VideoNALOther: s.videoNALOther.Load(), VideoKeyframeHints: s.videoKeyframeHints.Load(), VideoKeyframesAssembled: s.videoKeyframesAssembled.Load(), VideoIncompleteFU: s.videoIncompleteFU.Load(), VideoMalformedNAL: s.videoMalformedNAL.Load(), VideoFragmentMismatch: s.videoFragmentMismatch.Load(), VideoFeedbackTargets: s.videoFeedbackTargets.Load(), VideoAssemblyGaps: s.videoAssemblyGaps.Load(), VideoDamagedUnits: s.videoDamagedUnits.Load(), VideoAwaitIDR: s.videoAwaitIDR.Load(), VideoLatePackets: s.videoLatePackets.Load(), VideoReorderBuffered: s.videoReorderBuffered.Load(), VideoReorderExpired: s.videoReorderExpired.Load(), VideoQueueDrops: s.videoQueueDrops.Load(), VideoStreamSwitches: s.videoStreamSwitches.Load(), RegisteredRelays: routes, VideoReplay: s.videoReplay.Load(), VideoTimestampFrames: s.videoTimestampFrames.Load(), AudioSent: s.audioSent.Load(), AudioReceived: s.audioReceived.Load(), VideoSent: s.videoSent.Load(), VideoReceived: s.videoReceived.Load(), Rejected: s.rejected.Load(), Dropped: s.dropped.Load(), VideoRTP: s.videoRTP.Load(), VideoAuthenticated: s.videoAuthenticated.Load(), VideoAuthFailed: s.videoAuthFailed.Load(), VideoFramesQueued: s.videoFramesQueued.Load(), VideoRTX: s.videoRTX.Load(), VideoFeedback: s.videoFeedback.Load()}
}
