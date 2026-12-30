package connect

import (
	"context"
	"errors"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"connect-api-go/internal/voip"
	voipAudio "connect-api-go/internal/voip/audio"
	"go.mau.fi/whatsmeow/types"
)

// Experimental until real relay/phone homologation. The codec must actually
// be present; a build without MLow cannot advertise native media.
func nativeVoIPConfigured() bool {
	flag := os.Getenv("CONNECT_NATIVE_VOIP_ENABLED")
	return (flag == "" || strings.EqualFold(flag, "true")) && !strings.EqualFold(os.Getenv("ZAPO_VOIP_ENABLED"), "false") && voipAudio.Available()
}
func nativeVoIPReason() string {
	if !voipAudio.Available() {
		return "codec-unavailable"
	}
	if !nativeVoIPConfigured() {
		return "disabled-by-config"
	}
	return ""
}
func nativeVoIPLimit() int {
	n, err := strconv.Atoi(os.Getenv("ZAPO_VOIP_MAX_CONCURRENT_CALLS"))
	if err != nil || n < 1 {
		return 4
	}
	// Honor the administrator-configured concurrency. Real stress validation
	// is still required for any production sizing claim.
	return n
}

// The per-instance limit is optional, follows the original positive integer
// schema, and cannot exceed the operator's global configured capacity.
func nativeInstanceLimit(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, v > 0
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 1 || v != math.Trunc(v) || v > float64(1<<53-1) || uint64(v) > uint64(^uint(0)>>1) {
			return 0, false
		}
		return int(v), true
	default:
		return 0, false
	}
}
func effectiveNativeLimit(global int, settings Object) int {
	if v, ok := nativeInstanceLimit(settings["voipMaxConcurrentCalls"]); ok && v < global {
		return v
	}
	return global
}
func (w *WA) VoIPEnabled() bool { return w.nativeVoIP && voipAudio.Available() }

type callMediaStream interface {
	FeedPCM([]int16) error
	ReadPCM() ([]int16, bool)
	SendVideo([]byte, uint64) (int, error)
	Video() <-chan voip.VideoFrame
	KeyFrameRequests() <-chan struct{}
	RequestKeyFrame() error
	Done() <-chan struct{}
}
type callMediaBinding struct {
	stream     callMediaStream
	generation uint64
}
type nativeVoIPProvider interface {
	VoIPEnabled() bool
	CallVoIP(context.Context, string, Object) (any, error)
	BindCallMedia(string, bool) (callMediaBinding, error)
}

func (w *WA) BindCallMedia(callID string, video bool) (callMediaBinding, error) {
	if !w.VoIPEnabled() {
		return callMediaBinding{}, ErrUnsupported
	}
	w.mu.RLock()
	gen, tracker, closed := w.generation, w.voipCalls, w.closed
	w.mu.RUnlock()
	if closed || tracker == nil {
		return callMediaBinding{}, ErrDisconnected
	}
	stream, err := tracker.mediaBinding(callID, video)
	if err != nil {
		return callMediaBinding{}, err
	}
	w.mu.RLock()
	same := !w.closed && w.generation == gen && w.voipCalls == tracker
	w.mu.RUnlock()
	if !same {
		return callMediaBinding{}, ErrDisconnected
	}
	return callMediaBinding{stream: stream, generation: gen}, nil
}
func nativeCallSnapshot(r *trackedVoIPCall) Object {
	return nativeCallSnapshotFrom(r.signal, r.call.Snapshot())
}
func nativeCallSnapshotFrom(signal voip.SignalID, v voip.Snapshot) Object {
	status := "unknown"
	switch v.State {
	case voip.Initiating, voip.Ringing, voip.IncomingRinging:
		status = "ringing"
	case voip.Connecting, voip.Active:
		status = "answered"
	case voip.Ended:
		status = "ended"
		switch v.Reason {
		case "rejected", "busy", "unavailable":
			status = "rejected"
		case "timeout":
			if v.Incoming {
				status = "missed"
			} else {
				status = "unanswered"
			}
		case "connection-lost", "media-failed":
			status = "failed"
		case "answered-elsewhere":
			status = "answered_elsewhere"
		}
	}
	state := strings.ReplaceAll(string(v.State), "-", "_")
	direction := "outgoing"
	if v.Incoming {
		direction = "incoming"
	}
	j := signal.Peer.String()
	data := Object{"state": state, "audioMuted": v.Muted, "videoOff": !v.Video}
	if !v.AcceptedAt.IsZero() {
		data["acceptedAt"] = v.AcceptedAt
	}
	if !v.ConnectedAt.IsZero() {
		data["connectedAt"] = v.ConnectedAt
	}
	if !v.EndedAt.IsZero() {
		data["endedAt"] = v.EndedAt
		data["endReason"] = v.Reason
		if !v.ConnectedAt.IsZero() {
			data["durationSecs"] = int64(v.EndedAt.Sub(v.ConnectedAt) / time.Second)
		}
	}
	out := Object{"callId": v.ID, "peerJid": j, "displayPeerJid": j, "peerJidRaw": j, "callCreator": signal.Creator.String(), "callCreatorJid": signal.Creator.String(), "isVideo": v.Video, "direction": direction, "state": state, "stateData": data, "muted": v.Muted, "canAccept": v.State == voip.IncomingRinging, "canReject": v.State == voip.IncomingRinging || v.State == voip.Ringing, "createdAt": v.CreatedAt, "status": status, "providerState": state, "terminal": v.State == voip.Ended}
	if signal.Peer.Server == types.DefaultUserServer {
		out["callerPn"] = signal.Peer.User
		out["callerPnJid"] = j
	}
	if v.Reason != "" {
		out["providerReason"] = v.Reason
	}
	return out
}

// Canonical CALL payload mirrors the original Zapo action/provider/call
// envelope. Snapshot is immutable, and contains no media, key, relay token,
// Signal material or raw node. The event dispatcher will consume only
// authenticated lifecycle transitions, never optimistic REST responses.
func nativeCallEventData(signal voip.SignalID, v voip.Snapshot, initialIncoming bool) Object {
	action := "state"
	if initialIncoming && v.Incoming && v.State == voip.IncomingRinging {
		action = "incoming"
	}
	if v.State == voip.Ended {
		action = "ended"
	}
	return Object{"action": action, "provider": "WHATSAPP-WHATSMEOW", "call": nativeCallSnapshotFrom(signal, v)}
}

func callIDField(b Object) (string, error) {
	id, ok := b["callId"].(string)
	if !ok || id == "" || len(id) > 128 {
		return "", bad("callId is required")
	}
	for _, r := range id {
		if !strings.ContainsRune("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_-", r) {
			return "", bad("Invalid callId")
		}
	}
	return id, nil
}
func parseCallDuration(b Object) (time.Duration, error) {
	v, exists := b["callDuration"]
	if !exists || v == nil {
		return 0, nil
	}
	num, ok := v.(float64)
	if !ok || math.IsNaN(num) || math.IsInf(num, 0) || num < 0 || num > 2147483.647 {
		return 0, bad("Invalid callDuration")
	}
	return time.Duration(num * float64(time.Second)), nil
}
func sanitizedCallError(err error) error {
	if err == nil {
		return nil
	}
	var response *ResponseError
	if errors.As(err, &response) || errors.Is(err, ErrUnsupported) || errors.Is(err, ErrDisconnected) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, voip.ErrTransition) || errors.Is(err, voip.ErrMediaNotReady) {
		return conflict("Call is unavailable in its current state")
	}
	if errors.Is(err, voip.ErrSignal) {
		return bad("Invalid or unsupported call format")
	}
	if errors.Is(err, voip.ErrRelayUnavailable) {
		return &ResponseError{503, "O provedor não forneceu um relay de chamada utilizável. Confira o estado antes de tentar novamente."}
	}
	var rejected *voip.OfferRejected
	if errors.As(err, &rejected) {
		msg := "O WhatsApp rejeitou a oferta de chamada."
		if rejected.Code != 0 {
			msg += " Código do provedor: " + strconv.Itoa(rejected.Code) + "."
		}
		return &ResponseError{502, msg + " Confira o estado antes de tentar novamente."}
	}
	if errors.Is(err, voip.ErrRelayAck) {
		return &ResponseError{502, "A confirmação da oferta de chamada não correspondeu ao protocolo esperado. Confira o estado antes de tentar novamente."}
	}
	if errors.Is(err, errOfferCapacity) {
		return &ResponseError{429, "Há confirmações de chamadas pendentes. Aguarde ou verifique o estado da instância."}
	}
	if errors.Is(err, errEndUnconfirmed) {
		return &ResponseError{504, "Chamada encerrada localmente; o WhatsApp não confirmou a sinalização de encerramento remoto."}
	}
	if errors.Is(err, errOfferUncertain) {
		return &ResponseError{504, "Não foi recebida a confirmação da oferta de chamada. Confira o estado antes de tentar novamente."}
	}
	// Do not reflect raw Signal errors, node contents, tokens or keys.
	return &ResponseError{502, "Call operation could not be confirmed; check call state before retrying"}
}
func (w *WA) CallVoIP(ctx context.Context, op string, b Object) (any, error) {
	if !w.VoIPEnabled() {
		return nil, ErrUnsupported
	}
	if op == "capabilities" {
		return Object{"audio": true, "video": true, "engine": "whatsmeow-connect", "videoCodec": "h264", "videoMedia": videoMediaConfig(), "experimental": true, "connected": w.State() == "open"}, nil
	}
	if ctx == nil || ctx.Err() != nil {
		return nil, context.Canceled
	}
	w.mu.RLock()
	tracker, client, gen, closed := w.voipCalls, w.client, w.generation, w.closed
	w.mu.RUnlock()
	if closed || tracker == nil || client == nil {
		return nil, ErrDisconnected
	}
	if op == "list" {
		out := []Object{}
		for _, r := range tracker.listNativeCalls() {
			snapshot := nativeCallSnapshot(r)
			_, ready := tracker.mediaBinding(r.signal.Call, false)
			snapshot["mediaReady"] = ready == nil
			out = append(out, snapshot)
		}
		return append(out, tracker.recentTerminal()...), nil
	}
	if op != "end" && op != "reject" && (w.State() != "open" || !client.IsConnected() || !client.IsLoggedIn()) {
		return nil, ErrDisconnected
	}
	if op == "offer" {
		number, ok := b["number"].(string)
		if !ok || strings.TrimSpace(number) == "" {
			return nil, bad("number is required")
		}
		j, err := jid(number)
		if err != nil || (j.Server != types.DefaultUserServer && j.Server != types.HiddenUserServer) {
			return nil, bad("Individual phone or LID required")
		}
		video := false
		if v, exists := b["isVideo"]; exists {
			var valid bool
			video, valid = v.(bool)
			if !valid {
				return nil, bad("isVideo must be boolean")
			}
		}
		duration, err := parseCallDuration(b)
		if err != nil {
			return nil, err
		}
		key, err := voip.NewCallKey()
		if err != nil {
			return nil, sanitizedCallError(err)
		}
		defer clear(key[:])
		signal, ack, err := w.prepareNativeOffer(ctx, j, video, key, gen)
		ack.ClearSecrets()
		if err != nil {
			return nil, sanitizedCallError(err)
		}
		w.mu.RLock()
		same := !w.closed && w.generation == gen && w.voipCalls == tracker
		w.mu.RUnlock()
		if !same {
			return nil, ErrDisconnected
		}
		if duration > 0 {
			tracker.setCallDuration(signal.Call, duration, func() {
				w.mu.RLock()
				same := !w.closed && w.generation == gen && w.voipCalls == tracker
				w.mu.RUnlock()
				if same {
					end, cancel := context.WithTimeout(w.ctx, 10*time.Second)
					defer cancel()
					_ = w.endNativeCall(end, signal.Call, "timeout", false)
				}
			})
		}
		return Object{"id": signal.Call, "callId": signal.Call, "jid": j.String(), "isVideo": video, "provider": "WHATSAPP-WHATSMEOW"}, nil
	}
	id, err := callIDField(b)
	if err != nil {
		return nil, err
	}
	entry := tracker.callEntry(id)
	if entry == nil {
		return nil, &ResponseError{404, "Call not found"}
	}
	switch op {
	case "accept":
		_, err = w.acceptNativeIncoming(ctx, id)
	case "reject":
		err = w.endNativeCall(ctx, id, "rejected", true)
	case "end":
		err = w.endNativeCall(ctx, id, "hangup", false)
	case "mute":
		muted, ok := b["muted"].(bool)
		if !ok {
			return nil, bad("muted must be boolean")
		}
		err = w.muteNativeCall(ctx, id, muted)
	default:
		return nil, ErrUnsupported
	}
	if err != nil {
		return nil, sanitizedCallError(err)
	}
	snapshot := nativeCallSnapshot(entry)
	_, ready := tracker.mediaBinding(id, false)
	snapshot["mediaReady"] = ready == nil
	return snapshot, nil
}
func videoMediaConfig() Object {
	return Object{"codec": "h264", "format": "annexb", "mediaPath": "/video/media", "maxFrameBytes": 8 * 1024 * 1024, "maxFps": 30, "width": 640, "height": 480, "bitrate": 800000}
}

// Call REST routes use the same authorization and legacy unsupported behavior
// as the remainder of the server. Experimental native media is explicit.
func (s *Server) callVoIP(w http.ResponseWriter, r *http.Request, op string) {
	i, err := s.authorized(r)
	if err != nil {
		writeError(w, err)
		return
	}
	eng, err := s.engine(i)
	if err != nil {
		writeError(w, err)
		return
	}
	p, ok := eng.(nativeVoIPProvider)
	if !ok || !p.VoIPEnabled() {
		// Preserve the existing signaling-only list/capabilities/reject.
		if op == "capabilities" || op == "list" || op == "reject" {
			s.call(w, r, op)
			return
		}
		writeError(w, ErrUnsupported)
		return
	}
	b := Object{}
	if r.Method == "POST" {
		if r.Body != nil && r.ContentLength != 0 {
			if err = decode(w, r, &b); err != nil {
				writeError(w, err)
				return
			}
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	var result any
	status := 200
	switch op {
	case "mediaTicket", "videoMediaTicket":
		id, e := callIDField(b)
		if e != nil {
			writeError(w, e)
			return
		}
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		w.Header().Set("Pragma", "no-cache")
		result, err = s.callMedia.newTicket(i, p, id, op == "videoMediaTicket")
		status = 201
	default:
		result, err = p.CallVoIP(ctx, op, b)
		if op == "offer" {
			status = 201
		}
	}
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, status, result)
}
