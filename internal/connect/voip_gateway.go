package connect

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"connect-api-go/internal/voip"
	voipAudio "connect-api-go/internal/voip/audio"
	"github.com/gorilla/websocket"
)

const (
	mediaTTL        = 30 * time.Second
	mediaMaxTickets = 2048
	mediaMaxPending = 128
	mediaMaxSockets = 2048
)

type mediaGrant struct {
	instanceID, name, callID string
	video                    bool
	provider                 nativeVoIPProvider
	binding                  callMediaBinding
	expires                  time.Time
}
type callMediaKey struct {
	instanceID, callID string
	video              bool
}
type mediaGateway struct {
	s       *Server
	mu      sync.Mutex
	tickets map[string]mediaGrant // SHA-256 of random single-use ticket, never log
	active  map[callMediaKey]*websocket.Conn
	sockets map[*websocket.Conn]struct{}
	pending int
	closed  bool
	wg      sync.WaitGroup
	now     func() time.Time
}

func newMediaGateway(s *Server) *mediaGateway {
	return &mediaGateway{s: s, tickets: map[string]mediaGrant{}, active: map[callMediaKey]*websocket.Conn{}, sockets: map[*websocket.Conn]struct{}{}, now: time.Now}
}
func (g *mediaGateway) newTicket(i Instance, p nativeVoIPProvider, id string, video bool) (Object, error) {
	if p == nil || !p.VoIPEnabled() {
		return nil, ErrUnsupported
	}
	b, err := p.BindCallMedia(id, video)
	if err != nil || b.stream == nil {
		return nil, &ResponseError{404, "Call media unavailable"}
	}
	select {
	case <-b.stream.Done():
		return nil, &ResponseError{404, "Call media unavailable"}
	default:
	}
	var raw [32]byte
	if _, err = rand.Read(raw[:]); err != nil {
		return nil, err
	}
	ticket := base64.RawURLEncoding.EncodeToString(raw[:])
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, ErrDisconnected
	}
	now := g.now()
	for k, v := range g.tickets {
		if !v.expires.After(now) {
			delete(g.tickets, k)
		}
	}
	if len(g.tickets) >= mediaMaxTickets {
		if video {
			return nil, bad("Too many pending video media tickets")
		}
		var oldest string
		var at time.Time
		for k, v := range g.tickets {
			if oldest == "" || v.expires.Before(at) {
				oldest = k
				at = v.expires
			}
		}
		delete(g.tickets, oldest)
	}
	hash := digest(ticket)
	if _, exists := g.tickets[hash]; exists {
		return nil, errors.New("media ticket collision")
	}
	expires := now.Add(mediaTTL)
	g.tickets[hash] = mediaGrant{instanceID: i.ID, name: i.Name, callID: id, video: video, provider: p, binding: b, expires: expires}
	out := Object{"ticket": ticket, "expiresAt": expires.UTC().Format("2006-01-02T15:04:05.000Z"), "expiresInSeconds": 30}
	if video {
		for k, v := range videoMediaConfig() {
			out[k] = v
		}
	} else {
		out["mediaPath"] = "/voice/media"
	}
	return out, nil
}
func (g *mediaGateway) consume(ticket string, video bool) (mediaGrant, bool) {
	var zero mediaGrant
	raw, e := base64.RawURLEncoding.DecodeString(ticket)
	if e != nil || len(raw) != 32 {
		return zero, false
	}
	hash := digest(ticket)
	g.mu.Lock()
	defer g.mu.Unlock()
	v, ok := g.tickets[hash]
	delete(g.tickets, hash)
	if g.closed || !ok || v.video != video || !v.expires.After(g.now()) {
		return zero, false
	}
	return v, true
}
func (g *mediaGateway) existingProvider(name, id string) (Instance, nativeVoIPProvider, bool) {
	i, e := g.s.store.Get(name)
	if e != nil || id != "" && i.ID != id {
		return Instance{}, nil, false
	}
	g.s.mu.Lock()
	engine := g.s.engines[i.ID]
	g.s.mu.Unlock()
	p, ok := engine.(nativeVoIPProvider)
	return i, p, ok && p.VoIPEnabled()
}
func bindingCurrent(v mediaGrant, b callMediaBinding) bool {
	return v.binding.stream != nil && b.stream != nil && v.binding.generation == b.generation && v.binding.stream.Done() == b.stream.Done()
}
func (g *mediaGateway) validateGrant(v mediaGrant) bool {
	_, p, ok := g.existingProvider(v.name, v.instanceID)
	if !ok || p != v.provider {
		return false
	}
	b, err := p.BindCallMedia(v.callID, v.video)
	if err != nil || !bindingCurrent(v, b) {
		return false
	}
	select {
	case <-b.stream.Done():
		return false
	default:
		return true
	}
}
func (g *mediaGateway) authenticate(raw []byte, video bool) (mediaGrant, bool) {
	var zero mediaGrant
	if len(raw) == 0 || len(raw) > mediaControlMax {
		return zero, false
	}
	var auth struct {
		Ticket       string `json:"ticket"`
		InstanceName string `json:"instanceName"`
		CallID       string `json:"callId"`
		Token        string `json:"token"`
	}
	if json.Unmarshal(raw, &auth) != nil {
		return zero, false
	}
	if auth.Ticket != "" {
		v, ok := g.consume(auth.Ticket, video)
		return v, ok && g.validateGrant(v)
	}
	// Original voice gateway also supports authenticated legacy first
	// frame. No ambient cookie or query-string credential is accepted.
	if video || auth.Token == "" || auth.CallID == "" || !namePattern.MatchString(auth.InstanceName) {
		return zero, false
	}
	i, p, ok := g.existingProvider(auth.InstanceName, "")
	if !ok || (!eq(i.TokenHash, digest(auth.Token)) && !eq(g.s.tokenHash, digest(auth.Token))) {
		return zero, false
	}
	b, e := p.BindCallMedia(auth.CallID, false)
	if e != nil || b.stream == nil {
		return zero, false
	}
	v := mediaGrant{instanceID: i.ID, name: i.Name, callID: auth.CallID, provider: p, binding: b}
	return v, g.validateGrant(v)
}
func (g *mediaGateway) originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, e := url.Parse(origin)
	if e != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, v := range append([]string{g.s.serverURL}, strings.Split(os.Getenv("WEBSOCKET_ALLOWED_ORIGINS"), ",")...) {
		if strings.TrimSpace(v) != "" && strings.EqualFold(strings.TrimRight(strings.TrimSpace(v), "/"), strings.TrimRight(origin, "/")) {
			return true
		}
	}
	return false
}
func (g *mediaGateway) acquireSocket() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed || g.pending >= mediaMaxPending || len(g.sockets)+g.pending >= mediaMaxSockets {
		return false
	}
	g.pending++
	g.wg.Add(1)
	return true
}
func (g *mediaGateway) releaseSocket(ws *websocket.Conn, pending bool, key *callMediaKey) {
	g.mu.Lock()
	if pending {
		g.pending--
	}
	if ws != nil {
		delete(g.sockets, ws)
	}
	if key != nil && g.active[*key] == ws {
		delete(g.active, *key)
	}
	g.mu.Unlock()
	if ws != nil {
		_ = ws.Close()
	}
	g.wg.Done()
}
func (g *mediaGateway) close() {
	g.mu.Lock()
	g.closed = true
	clear(g.tickets)
	sockets := make([]*websocket.Conn, 0, len(g.sockets))
	for ws := range g.sockets {
		sockets = append(sockets, ws)
	}
	g.mu.Unlock()
	for _, ws := range sockets {
		_ = ws.Close()
	}
	g.wg.Wait()
}
func closeMedia(ws *websocket.Conn, code int, message string) {
	_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, message), time.Now().Add(time.Second))
	_ = ws.Close()
}
func (g *mediaGateway) serve(w http.ResponseWriter, r *http.Request, video bool) {
	if !g.originAllowed(r) {
		writeError(w, &ResponseError{403, "Media origin not allowed"})
		return
	}
	if !g.acquireSocket() {
		writeError(w, &ResponseError{503, "Media gateway capacity reached"})
		return
	}
	pending := true
	var ws *websocket.Conn
	var active *callMediaKey
	defer func() { g.releaseSocket(ws, pending, active) }()
	up := websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096, CheckOrigin: g.originAllowed, EnableCompression: false, HandshakeTimeout: 5 * time.Second}
	var err error
	ws, err = up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.sockets[ws] = struct{}{}
	g.mu.Unlock()
	ws.SetReadLimit(mediaControlMax)
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, raw, err := ws.ReadMessage()
	if err != nil {
		return
	}
	if kind != websocket.TextMessage {
		closeMedia(ws, 4401, "Authenticate before media")
		return
	}
	grant, ok := g.authenticate(raw, video)
	clear(raw)
	if !ok {
		closeMedia(ws, 4401, "Unauthorized or stale call")
		return
	}
	key := callMediaKey{instanceID: grant.instanceID, callID: grant.callID, video: video}
	g.mu.Lock()
	if g.closed || g.active[key] != nil {
		g.mu.Unlock()
		closeMedia(ws, 4409, "Media already attached")
		return
	}
	g.active[key] = ws
	active = &key
	g.pending--
	pending = false
	g.mu.Unlock()
	if !g.validateGrant(grant) {
		closeMedia(ws, 4404, "Call unavailable")
		return
	}
	limit := int64(voiceMaxBytes)
	ready := Object{"type": "ready", "format": "f32le", "sampleRate": 16000, "channels": 1}
	if video {
		limit = videoMaxBytes + videoHeaderBytes
		ready = videoMediaConfig()
		ready["type"] = "ready"
	}
	ws.SetReadLimit(limit)
	_ = ws.SetReadDeadline(time.Now().Add(45 * time.Second))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(45 * time.Second)) })
	_ = ws.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if ws.WriteJSON(ready) != nil {
		return
	}
	ctx, cancel := context.WithCancel(g.s.ctx)
	defer cancel()
	control := make(chan Object, 4)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer cancel()
		defer ws.Close()
		g.writeMedia(ctx, ws, grant, control)
	}()
	if video {
		_ = grant.binding.stream.RequestKeyFrame()
		enqueueMediaControl(control, Object{"type": "request_keyframe"})
	}
	g.readMedia(ctx, ws, grant, control)
	// The reader may return first when the caller stops sending during
	// teardown. If this exact stream is finished, send the terminal control
	// instead of letting a bare socket close win the race.
	select {
	case <-grant.binding.stream.Done():
		closeMedia(ws, websocket.CloseNormalClosure, "Call ended")
	default:
	}
	cancel()
	_ = ws.Close()
	<-writerDone
}
func enqueueMediaControl(q chan Object, m Object) {
	select {
	case q <- m:
	default:
	}
}
func (g *mediaGateway) readMedia(ctx context.Context, ws *websocket.Conn, v mediaGrant, control chan Object) {
	stream := v.binding.stream
	waitKey := true
	var lastTS uint64
	for ctx.Err() == nil {
		kind, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		if kind != websocket.BinaryMessage {
			if !v.video {
				continue
			}
			if len(b) > mediaControlMax {
				closeMedia(ws, 1009, "Invalid media control")
				return
			}
			var m struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(b, &m) != nil || m.Type != "request_keyframe" {
				closeMedia(ws, 4400, "Unsupported media control")
				return
			}
			_ = stream.RequestKeyFrame()
			continue
		}
		if !v.video {
			pcm, e := decodeVoicePCM(b)
			if e != nil {
				closeMedia(ws, 4400, "Invalid PCM")
				return
			}
			e = stream.FeedPCM(pcm)
			clear(pcm)
			if errors.Is(e, voipAudio.ErrBackpressure) {
				enqueueMediaControl(control, Object{"type": "error", "message": "Audio buffer full"})
				continue
			}
			if e != nil {
				return
			}
			continue
		}
		f, e := decodeWireVideo(b)
		if e != nil {
			closeMedia(ws, 4400, "Invalid H264 frame")
			return
		}
		if waitKey && !f.keyFrame {
			enqueueMediaControl(control, Object{"type": "request_keyframe"})
			continue
		}
		if !waitKey && f.timestampUs <= lastTS {
			waitKey = true
			enqueueMediaControl(control, Object{"type": "request_keyframe"})
			continue
		}
		_, e = stream.SendVideo(f.data, f.timestampUs)
		if errors.Is(e, voip.ErrRelayBackpressure) || errors.Is(e, voip.ErrVideo) {
			waitKey = true
			enqueueMediaControl(control, Object{"type": "request_keyframe"})
			continue
		}
		if e != nil {
			return
		}
		lastTS = f.timestampUs
		waitKey = false
	}
}
func (g *mediaGateway) writeMedia(ctx context.Context, ws *websocket.Conn, v mediaGrant, control <-chan Object) {
	stream := v.binding.stream
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	verify := time.NewTicker(2 * time.Second)
	defer verify.Stop()
	pcm := time.NewTicker(20 * time.Millisecond)
	defer pcm.Stop()
	var video <-chan voip.VideoFrame
	var requests <-chan struct{}
	if v.video {
		video = stream.Video()
		requests = stream.KeyFrameRequests()
	}
	var clock videoWireClock
	waitKey := true
	writeBinary := func(b []byte) error {
		_ = ws.SetWriteDeadline(time.Now().Add(2 * time.Second))
		return ws.WriteMessage(websocket.BinaryMessage, b)
	}
	writeControl := func(m Object) error { _ = ws.SetWriteDeadline(time.Now().Add(2 * time.Second)); return ws.WriteJSON(m) }
	for {
		select {
		case <-ctx.Done():
			return
		case <-stream.Done():
			closeMedia(ws, 1000, "Call ended")
			return
		case <-verify.C:
			if !g.validateGrant(v) {
				// A terminal stream may race with the verification timer.
				// Preserve stale-grant rejection for a still-live stream.
				select {
				case <-stream.Done():
					closeMedia(ws, websocket.CloseNormalClosure, "Call ended")
				default:
					closeMedia(ws, 4404, "Call unavailable")
				}
				return
			}
		case <-ping.C:
			if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)) != nil {
				return
			}
		case m := <-control:
			if writeControl(m) != nil {
				return
			}
		case <-pcm.C:
			if v.video {
				continue
			}
			// Do not accumulate PCM in the socket writer; consume at most
			// one native frame per tick, with bounded write deadlines.
			p, ok := stream.ReadPCM()
			if ok {
				b := encodeVoicePCM(p)
				clear(p)
				if writeBinary(b) != nil {
					return
				}
			}
		case f, ok := <-video:
			if !ok {
				// MediaSession closes its video channel just before Done.
				// It is a terminal signal too, not a transport failure.
				closeMedia(ws, websocket.CloseNormalClosure, "Call ended")
				return
			}
			if f.Discontinuity {
				waitKey = true
				if f.KeyFrame {
					// Keep CV v1 timestamps continuous across a verified stream
					// change or recovered IDR, including identical RTP clocks.
					if f.StreamChanged && clock.ready {
						clock.last = f.Timestamp - 1
					}
					if writeControl(Object{"type": "remote_discontinuity", "streamChanged": f.StreamChanged}) != nil {
						return
					}
				}
			}
			if waitKey && !f.KeyFrame {
				_ = stream.RequestKeyFrame()
				continue
			}
			ts, ok := clock.timestamp(f.Timestamp, f.KeyFrame)
			if !ok {
				waitKey = true
				_ = stream.RequestKeyFrame()
				continue
			}
			b, e := encodeWireVideo(wireVideoFrame{data: f.Data, timestampUs: ts, keyFrame: f.KeyFrame})
			if e != nil {
				waitKey = true
				_ = stream.RequestKeyFrame()
				continue
			}
			if writeBinary(b) != nil {
				return
			}
			waitKey = false
		case _, ok := <-requests:
			if !ok {
				return
			}
			if writeControl(Object{"type": "request_keyframe"}) != nil {
				return
			}
		}
	}
}
