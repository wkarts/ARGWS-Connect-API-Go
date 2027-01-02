package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connect-api-go/internal/voip"
	"github.com/gorilla/websocket"
)

type mediaFixture struct {
	done          chan struct{}
	once          sync.Once
	inPCM, outPCM chan []int16
	inVideo       chan wireVideoFrame
	outVideo      chan voip.VideoFrame
	requests      chan struct{}
	pli           atomic.Int64
}

func newMediaFixture() *mediaFixture {
	return &mediaFixture{done: make(chan struct{}), inPCM: make(chan []int16, 4), outPCM: make(chan []int16, 4), inVideo: make(chan wireVideoFrame, 4), outVideo: make(chan voip.VideoFrame, 4), requests: make(chan struct{}, 2)}
}
func (m *mediaFixture) FeedPCM(p []int16) error { m.inPCM <- append([]int16{}, p...); return nil }
func (m *mediaFixture) ReadPCM() ([]int16, bool) {
	select {
	case p := <-m.outPCM:
		return p, true
	default:
		return nil, false
	}
}
func (m *mediaFixture) SendVideo(p []byte, ts uint64) (int, error) {
	key, e := inspectWireAnnexB(p)
	if e != nil {
		return 0, e
	}
	m.inVideo <- wireVideoFrame{data: append([]byte{}, p...), timestampUs: ts, keyFrame: key}
	return 1, nil
}
func (m *mediaFixture) Video() <-chan voip.VideoFrame     { return m.outVideo }
func (m *mediaFixture) KeyFrameRequests() <-chan struct{} { return m.requests }
func (m *mediaFixture) RequestKeyFrame() error            { m.pli.Add(1); return nil }
func (m *mediaFixture) Done() <-chan struct{}             { return m.done }
func (m *mediaFixture) stop()                             { m.once.Do(func() { close(m.done) }) }

type nativeFixtureEngine struct {
	*fakeEngine
	mediaMu    sync.Mutex
	stream     *mediaFixture
	generation uint64
	enabled    bool
}

func (f *nativeFixtureEngine) VoIPEnabled() bool { return f.enabled }
func (f *nativeFixtureEngine) CallVoIP(_ context.Context, op string, b Object) (any, error) {
	return Object{"operation": op, "callId": "fixture-call"}, nil
}
func (f *nativeFixtureEngine) BindCallMedia(id string, video bool) (callMediaBinding, error) {
	f.mediaMu.Lock()
	defer f.mediaMu.Unlock()
	if id != "fixture-call" {
		return callMediaBinding{}, voip.ErrMediaNotReady
	}
	select {
	case <-f.stream.done:
		return callMediaBinding{}, voip.ErrMediaNotReady
	default:
	}
	return callMediaBinding{stream: f.stream, generation: f.generation}, nil
}
func (f *nativeFixtureEngine) Close() error {
	f.mediaMu.Lock()
	defer f.mediaMu.Unlock()
	f.stream.stop()
	return nil
}
func mediaSetup(t *testing.T) (*Server, map[string]*nativeFixtureEngine, *httptest.Server) {
	t.Helper()
	engines := map[string]*nativeFixtureEngine{}
	s, e := newContractTestServer(t, t.TempDir(), adminKey, "https://fixture.invalid", func(i Instance, emit func(Event)) (Engine, error) {
		x := &nativeFixtureEngine{fakeEngine: &fakeEngine{state: "open", emit: emit}, stream: newMediaFixture(), generation: 1, enabled: true}
		engines[i.Name] = x
		return x, nil
	}, nil)
	if e != nil {
		t.Fatal(e)
	}
	create(t, s, "one", "one-token")
	create(t, s, "two", "two-token")
	h := httptest.NewServer(s)
	t.Cleanup(func() { _ = s.Close(); h.Close() })
	return s, engines, h
}
func fixtureTicket(t *testing.T, s *Server, name, token string, video bool) string {
	t.Helper()
	op := "mediaTicket"
	if video {
		op = "videoMediaTicket"
	}
	raw := want(t, s, "POST", "/call/"+op+"/"+name, token, `{"callId":"fixture-call"}`, 201)
	var v Object
	if e := json.Unmarshal(raw, &v); e != nil {
		t.Fatal(e)
	}
	id, _ := v["ticket"].(string)
	if len(id) != 43 || v["expiresInSeconds"] != float64(30) {
		t.Fatalf("invalid ticket: %s", raw)
	}
	return id
}
func mediaDial(t *testing.T, h *httptest.Server, path string) *websocket.Conn {
	t.Helper()
	ws, _, e := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(h.URL, "http")+path, nil)
	if e != nil {
		t.Fatal(e)
	}
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	t.Cleanup(func() { _ = ws.Close() })
	return ws
}
func readyMedia(t *testing.T, ws *websocket.Conn, ticket string) {
	t.Helper()
	if e := ws.WriteJSON(Object{"ticket": ticket}); e != nil {
		t.Fatal(e)
	}
	var m Object
	if e := ws.ReadJSON(&m); e != nil || m["type"] != "ready" {
		t.Fatalf("not ready: %v %v", m, e)
	}
}
func expectMediaClose(t *testing.T, ws *websocket.Conn, code int) {
	t.Helper()
	var e error
	for e == nil {
		_, _, e = ws.ReadMessage()
	}
	var close *websocket.CloseError
	if !errors.As(e, &close) || close.Code != code {
		t.Fatalf("want close %d got %v", code, e)
	}
}
func TestCallRoutesAndVoiceTicketIsolation(t *testing.T) {
	s, f, h := mediaSetup(t)
	want(t, s, "POST", "/call/mediaTicket/one", "two-token", `{"callId":"fixture-call"}`, 401)
	want(t, s, "POST", "/call/mediaTicket/one", "one-token", `{"callId":"wrong"}`, 404)
	for _, op := range []string{"offer", "accept", "reject", "end", "mute"} {
		status := 200
		if op == "offer" {
			status = 201
		}
		want(t, s, "POST", "/call/"+op+"/one", "one-token", `{"callId":"fixture-call","number":"550000000000","muted":true}`, status)
	}
	ticket := fixtureTicket(t, s, "one", "one-token", false)
	ws := mediaDial(t, h, "/voice/media")
	readyMedia(t, ws, ticket)
	p := []int16{-32768, 1234, 32767}
	if e := ws.WriteMessage(websocket.BinaryMessage, encodeVoicePCM(p)); e != nil {
		t.Fatal(e)
	}
	select {
	case got := <-f["one"].stream.inPCM:
		if len(got) != 3 || got[0] != p[0] || got[1] != p[1] || got[2] != p[2] {
			t.Fatal("PCM changed")
		}
	case <-time.After(time.Second):
		t.Fatal("voice PCM absent")
	}
	select {
	case <-f["two"].stream.inPCM:
		t.Fatal("cross-instance media")
	default:
	}
	f["one"].stream.outPCM <- []int16{999}
	kind, b, e := ws.ReadMessage()
	if e != nil || kind != websocket.BinaryMessage || !bytes.Equal(b, encodeVoicePCM([]int16{999})) {
		t.Fatalf("inbound PCM: %v", e)
	}
	replay := mediaDial(t, h, "/voice/media")
	_ = replay.WriteJSON(Object{"ticket": ticket})
	expectMediaClose(t, replay, 4401)
	extra := fixtureTicket(t, s, "one", "one-token", false)
	duplicate := mediaDial(t, h, "/voice/media")
	_ = duplicate.WriteJSON(Object{"ticket": extra})
	expectMediaClose(t, duplicate, 4409)
	f["one"].stream.stop()
	expectMediaClose(t, ws, 1000)
}
func TestMediaTicketStaleWrongKindAndLegacyAuth(t *testing.T) {
	s, f, h := mediaSetup(t)
	ticket := fixtureTicket(t, s, "one", "one-token", true)
	ws := mediaDial(t, h, "/voice/media")
	_ = ws.WriteJSON(Object{"ticket": ticket})
	expectMediaClose(t, ws, 4401)
	ws2 := mediaDial(t, h, "/video/media")
	_ = ws2.WriteJSON(Object{"ticket": ticket})
	expectMediaClose(t, ws2, 4401)
	stale := fixtureTicket(t, s, "one", "one-token", false)
	f["one"].mediaMu.Lock()
	f["one"].stream.stop()
	f["one"].stream = newMediaFixture()
	f["one"].generation++
	f["one"].mediaMu.Unlock()
	ws3 := mediaDial(t, h, "/voice/media")
	_ = ws3.WriteJSON(Object{"ticket": stale})
	expectMediaClose(t, ws3, 4401)
	bad := mediaDial(t, h, "/voice/media")
	_ = bad.WriteJSON(Object{"instanceName": "one", "callId": "fixture-call", "token": "two-token"})
	expectMediaClose(t, bad, 4401)
	legacy := mediaDial(t, h, "/voice/media")
	_ = legacy.WriteJSON(Object{"instanceName": "one", "callId": "fixture-call", "token": "one-token"})
	var ready Object
	if e := legacy.ReadJSON(&ready); e != nil || ready["type"] != "ready" {
		t.Fatalf("legacy auth: %v", e)
	}
}
func TestVideoWireTicketAndFrame(t *testing.T) {
	s, f, h := mediaSetup(t)
	ticket := fixtureTicket(t, s, "one", "one-token", true)
	ws := mediaDial(t, h, "/video/media")
	readyMedia(t, ws, ticket)
	key := []byte{0, 0, 0, 1, 0x65, 0x12, 0x34}
	wire, e := encodeWireVideo(wireVideoFrame{data: key, timestampUs: 40000, keyFrame: true})
	if e != nil {
		t.Fatal(e)
	}
	if e = ws.WriteMessage(websocket.BinaryMessage, wire); e != nil {
		t.Fatal(e)
	}
	select {
	case got := <-f["one"].stream.inVideo:
		if !got.keyFrame || got.timestampUs != 40000 || !bytes.Equal(got.data, key) {
			t.Fatal("video input mismatch")
		}
	case <-time.After(time.Second):
		t.Fatal("video absent")
	}
	f["one"].stream.outVideo <- voip.VideoFrame{Timestamp: 1234, Data: key, KeyFrame: true}
	for {
		k, b, e := ws.ReadMessage()
		if e != nil {
			t.Fatal(e)
		}
		if k != websocket.BinaryMessage {
			continue
		}
		out, e := decodeWireVideo(b)
		if e != nil || !out.keyFrame || !bytes.Equal(out.data, key) {
			t.Fatal("video output mismatch")
		}
		break
	}
	_ = ws.WriteMessage(websocket.BinaryMessage, []byte{0x43, 0x56})
	expectMediaClose(t, ws, 4400)
}
func TestMediaWireValidationAndClock(t *testing.T) {
	key := []byte{0, 0, 0, 1, 0x65, 1, 2}
	if _, e := encodeWireVideo(wireVideoFrame{data: key, keyFrame: false}); e == nil {
		t.Fatal("false keyframe flag accepted")
	}
	if _, e := decodeVoicePCM([]byte{1, 2, 3}); e == nil {
		t.Fatal("unaligned PCM")
	}
	// Closest representable float32 below one must not wrap to negative.
	b := make([]byte, 4)
	bits := math.Float32bits(math.Nextafter32(1, 0))
	for i := range b {
		b[i] = byte(bits >> uint(8*i))
	}
	p, e := decodeVoicePCM(b)
	if e != nil || p[0] != 32767 {
		t.Fatal("PCM overflow")
	}
	var clock videoWireClock
	if _, ok := clock.timestamp(1, false); ok {
		t.Fatal("delta before IDR")
	}
	a, ok := clock.timestamp(0xffffff00, true)
	if !ok || a != 0 {
		t.Fatal("initial clock")
	}
	bts, ok := clock.timestamp(0x100, false)
	if !ok || bts != 512*1000000/90000 {
		t.Fatal("rollover")
	}
}

func TestNativeInstanceCallLimit(t *testing.T) {
	for _, v := range []any{nil, false, "2", 0, -1, 1.25, float64(1 << 53)} {
		if _, ok := nativeInstanceLimit(v); ok {
			t.Fatalf("invalid limit %v", v)
		}
	}
	for _, v := range []any{2, float64(2)} {
		if n, ok := nativeInstanceLimit(v); !ok || n != 2 {
			t.Fatal("positive integer rejected")
		}
	}
	if effectiveNativeLimit(4, Object{"voipMaxConcurrentCalls": float64(2)}) != 2 || effectiveNativeLimit(4, Object{"voipMaxConcurrentCalls": float64(100)}) != 4 || effectiveNativeLimit(4, Object{}) != 4 {
		t.Fatal("instance/global capacity mismatch")
	}
	t.Setenv("CONNECT_NATIVE_VOIP_ENABLED", "true")
	t.Setenv("ZAPO_VOIP_ENABLED", "true")
	if nativeVoIPConfigured() {
		if _, e := mergeSettings(Object{}, Object{"voipMaxConcurrentCalls": float64(2)}, false); e != nil {
			t.Fatal(e)
		}
		if _, e := mergeSettings(Object{}, Object{"voipMaxConcurrentCalls": float64(1.5)}, false); e == nil {
			t.Fatal("invalid setting accepted")
		}
	}
}

func TestVideoChannelClosesBeforeDoneReportsTerminal(t *testing.T) {
	s, f, h := mediaSetup(t)
	ticket := fixtureTicket(t, s, "one", "one-token", true)
	ws := mediaDial(t, h, "/video/media")
	readyMedia(t, ws, ticket)
	// MediaSession's defer order closes Video before Done. Reproduce exactly.
	close(f["one"].stream.outVideo)
	defer f["one"].stream.stop()
	expectMediaClose(t, ws, websocket.CloseNormalClosure)
}
