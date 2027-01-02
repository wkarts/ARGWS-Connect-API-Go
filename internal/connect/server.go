package connect

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Version = "0.6.29"
const maxBody = 30 << 20

// Keep an explicit fan-out bound; the primary is part of this total.
const maxWebhooksPerInstance = 512

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

type Server struct {
	mediaWake         chan struct{}
	mediaRabbit       *mediaRabbitWake
	hot               *hotCache
	metaRequest       metaRequester
	sockets           *SocketRuntime
	callMedia         *mediaGateway
	graphMediaTickets *graphDownloadTickets
	s3MediaTickets    *s3DownloadTickets
	s3PrivateNetwork  *Network
	externalEvents    *EventRuntime
	bots              *BotRuntime
	proxyMu           sync.Mutex
	flowCfgMu         sync.Mutex
	miniappEpoch      string
	miniappWake       chan struct{}
	storage           *ManagerStorage
	diagnostics       *Diagnostics
	operationsNative  *nativeOperations
	speech            *SpeechService
	store             *Store
	factory           Factory
	network           *Network
	tokenHash         string
	dataDir           string
	serverURL         string
	mux               *http.ServeMux
	mu                sync.Mutex
	engines           map[string]Engine
	ctx               context.Context
	cancel            context.CancelFunc
	wg                sync.WaitGroup
	databaseLost      chan struct{}
}

func NewServer(dir, key, serverURL string, factory Factory, network *Network) (*Server, error) {
	if e := refuseIncompleteStorage(dir); e != nil {
		return nil, e
	}
	if len(key) < 16 {
		return nil, errors.New("AUTHENTICATION_API_KEY must contain at least 16 characters")
	}
	store, e := openStoreConfigured(dir)
	if e != nil {
		return nil, e
	}
	sessions, e := initPGSessionStore(dir, store)
	if e != nil {
		_ = store.Close()
		return nil, e
	}
	store.pgSessions = sessions
	if factory == nil {
		factory = whatsMeowFactory(dir, sessions)
	}
	if network == nil {
		network = NewNetwork(nil)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{store: store, factory: factory, network: network, tokenHash: digest(key), dataDir: dir, serverURL: serverURL, mux: http.NewServeMux(), engines: map[string]Engine{}, ctx: ctx, cancel: cancel}
	s.s3MediaTickets = newS3DownloadTickets()
	if host, e := s3ProxyHost(); e == nil && host != "" {
		s.s3PrivateNetwork = NewNetwork([]string{host})
	}
	if s3Enabled() && s3ProxyEnabled() {
		if e = s.s3ProxyReadiness(); e != nil {
			cancel()
			_ = store.Close()
			return nil, errors.New("Private S3 storage not ready; verify bucket and credentials")
		}
	}
	s.hot = newHotCache(time.Now)
	s.mediaWake = make(chan struct{}, 1)
	if store.db.postgres || store.db.mysql {
		s.databaseLost = make(chan struct{})
		s.wg.Add(1)
		go s.watchDatabase()
	}
	ensureManagerMenuConfig(dir)
	s.metaRequest = s.metaHTTPRequest
	s.bots = newBots(s)
	s.externalEvents = newEvents(s)
	s.wg.Add(1)
	go s.externalEvents.worker()
	if s3Enabled() && rabbitMediaEnabled() {
		deployment := s.hot.namespace
		if store.db.postgres {
			if e := store.db.QueryRow("SELECT id FROM store_identity WHERE singleton=1").Scan(&deployment); e != nil {
				deployment = s.hot.namespace
			}
		}
		s.mediaRabbit = newMediaRabbitWake(deployment)
		s.mediaWake = s.mediaRabbit.wake
		s.wg.Add(1)
		go func() { defer s.wg.Done(); s.mediaRabbit.run(s.ctx, os.Getenv("RABBITMQ_URI")) }()
	}
	s.wg.Add(1)
	go s.mediaWorker()
	s.wg.Add(1)
	go s.bots.worker()
	s.wg.Add(1)
	go s.cwWorker()
	s.speech = newSpeech(s)
	s.diagnostics = newDiagnostics(s)
	s.operationsNative = newNativeOperations(s)
	s.wg.Add(1)
	go s.operationsNative.worker()
	s.storage = newManagerStorage(s)
	s.wg.Add(1)
	go s.storage.worker()
	s.sockets = newSocketRuntime(s)
	s.callMedia = newMediaGateway(s)
	s.graphMediaTickets = newGraphDownloadTickets()
	s.miniappEpoch = uuid.NewString()
	s.miniappWake = make(chan struct{}, 4)
	s.routes()
	s.wg.Add(3)
	for range 3 {
		go s.miniappWorker()
	}
	s.wg.Add(1)
	go s.speech.worker()
	s.wg.Add(1)
	go s.outbox()
	return s, nil
}
func digest(k string) string { v := sha256.Sum256([]byte(k)); return hex.EncodeToString(v[:]) }
func eq(a, b string) bool    { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
func (s *Server) admin(r *http.Request) bool {
	return r.Header.Get("apikey") != "" && eq(s.tokenHash, digest(r.Header.Get("apikey")))
}
func (s *Server) Close() error {
	s.cancel()
	if s.callMedia != nil {
		s.callMedia.close()
	}
	if s.sockets != nil {
		s.sockets.close()
	}
	s.wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	var closeErrors error
	for _, e := range s.engines {
		closeErrors = errors.Join(closeErrors, e.Close())
	}
	return errors.Join(closeErrors, s.store.Close())
}
func (s *Server) Restore(ctx context.Context) error {
	items, e := s.store.List()
	if e != nil {
		return e
	}
	for _, i := range items {
		// Historical unsupported provider records remain inert; never create a WhatsApp engine for them.
		if i.Integration != "WHATSAPP-WHATSMEOW" {
			continue
		}
		engine, e := s.engine(i)
		if e != nil {
			return e
		}
		if k, ok := engine.(*WA); ok && k.registered() {
			s.wg.Add(1)
			go func(e Engine) {
				defer s.wg.Done()
				ctx, cancel := context.WithTimeout(s.ctx, 45*time.Second)
				defer cancel()
				if _, err := e.Connect(ctx, ""); err != nil {
					slog.Warn("registered instance reconnect failed")
				}
			}(engine)
		}
	}
	return nil
}

// DatabaseLost is closed if an external metadata connection can no longer
// prove ownership. The executable shuts down rather than reconnecting behind
// the advisory lock. For the embedded database it is nil.
func (s *Server) DatabaseLost() <-chan struct{} { return s.databaseLost }
func (s *Server) Done() <-chan struct{}         { return s.ctx.Done() }
func (s *Server) watchDatabase() {
	defer s.wg.Done()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
			e := s.store.db.PingContext(ctx)
			cancel()
			if e == nil && s.store.pgSessions != nil {
				e = s.pingPGAuthConnections()
			}
			if e != nil && s.ctx.Err() == nil {
				close(s.databaseLost)
				s.cancel()
				return
			}
		}
	}
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	select {
	case <-s.databaseLost:
		write(w, 503, Object{"status": "down"})
		return
	default:
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	defer func() {
		if recover() != nil {
			writeError(w, &ResponseError{500, "Internal server error"})
		}
	}()
	if strings.HasPrefix(r.URL.Path, "/socket.io/") || r.URL.Path == "/voice/media" || r.URL.Path == "/video/media" {
		s.mux.ServeHTTP(w, r)
		return
	}
	started := time.Now()
	rec := &statusWriter{ResponseWriter: w, status: 200}
	s.mux.ServeHTTP(rec, r)
	if s.operationsNative != nil && r.Pattern != "" && !strings.HasPrefix(r.URL.Path, "/manager/") && !strings.HasPrefix(r.URL.Path, "/operations/") {
		s.operationsNative.observe(rec.status, time.Since(started))
	}
	if rec.status >= 500 && !strings.HasPrefix(r.URL.Path, "/diagnostics/") && r.Pattern != "" {
		s.diagnostics.record("error", "http", "http.failure", "API request failed", Object{"details": Object{"operation": r.Pattern, "status": rec.status}})
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func writeError(w http.ResponseWriter, e error) {
	code := 502
	msg := "Provider operation failed"
	var h *ResponseError
	switch {
	case errors.As(e, &h):
		code = h.Code
		msg = h.Message
	case errors.Is(e, ErrUnsupported):
		code = 501
		msg = "Operation not implemented for WhatsMeow"
	case errors.Is(e, ErrDisconnected):
		code = 409
		msg = "Instance is not connected"
	case errors.Is(e, sql.ErrNoRows):
		code = 404
		msg = "Instance or record not found"
	case errors.Is(e, context.DeadlineExceeded):
		code = 504
		msg = "Operation timed out; verify state before retrying"
	}
	write(w, code, Object{"status": code, "error": http.StatusText(code), "response": Object{"message": []string{msg}}})
}
func unauthorized() error { return &ResponseError{401, "Unauthorized"} }
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	d := json.NewDecoder(r.Body)
	if e := d.Decode(v); e != nil {
		return bad("Invalid JSON request")
	}
	if e := d.Decode(new(any)); e != io.EOF {
		return bad("Invalid JSON request")
	}
	return nil
}
func (s *Server) authorized(r *http.Request) (Instance, error) {
	i, e := s.store.Get(r.PathValue("instanceName"))
	if e != nil {
		if !s.admin(r) {
			return Instance{}, unauthorized()
		}
		return Instance{}, e
	}
	k := r.Header.Get("apikey")
	if !s.admin(r) && (k == "" || !eq(i.TokenHash, digest(k))) {
		return Instance{}, unauthorized()
	}
	return i, nil
}
func (s *Server) engine(i Instance) (Engine, error) {
	if i.Integration != "WHATSAPP-WHATSMEOW" {
		return nil, ErrUnsupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.engines[i.ID]; e != nil {
		return e, nil
	}
	current, err := s.store.Get(i.Name)
	if err != nil || current.ID != i.ID {
		return nil, sql.ErrNoRows
	}
	e, x := s.factory(i, func(v Event) { s.event(i, v) })
	if x != nil {
		return nil, x
	}
	if configurable, ok := e.(interface{ Configure(Object) }); ok {
		v, err := s.store.Settings(i.ID)
		if err != nil {
			_ = e.Close()
			return nil, err
		}
		configurable.Configure(v)
	}
	if wa, ok := e.(*WA); ok {
		cfg, addr, err := s.store.proxyConfig(i.ID)
		if err != nil {
			_ = e.Close()
			return nil, err
		}
		if intv(cfg, "version") > 1 {
			wa.SetPendingProxy(addr)
		}
	}
	s.engines[i.ID] = e
	return e, nil
}
func (s *Server) state(i Instance) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.engines[i.ID]; e != nil {
		return e.State()
	}
	return "close"
}
func (s *Server) connectionReason(i Instance) string {
	s.mu.Lock()
	e := s.engines[i.ID]
	s.mu.Unlock()
	if provider, ok := e.(interface{ ConnectionReason() string }); ok {
		return provider.ConnectionReason()
	}
	return ""
}
func (s *Server) event(i Instance, e Event) {
	if e.Name == "internal.call.diagnostic" {
		if v, ok := e.Data.(Object); ok {
			phase := str(v, "phase")
			outcome := str(v, "outcome")
			callID := str(v, "callId")
			allowed := map[string]bool{"recipient": true, "offer-build": true, "offer-prepared": true, "offer-ack": true, "caller-preaccept": true, "remote-preaccept": true, "remote-accept": true, "remote-accept-unmatched": true, "remote-reject": true, "remote-terminate": true, "relay-latency": true, "initial-transport": true, "relay-plan": true, "relay-candidates": true, "relay-dial": true, "relay-registration": true, "media-initialization": true, "video-receive": true, "end-signal": true}
			if allowed[phase] && (outcome == "ok" || outcome == "failed") && len(callID) <= 128 {
				level := "info"
				if outcome == "failed" {
					level = "error"
				}
				details := Object{"phase": phase, "outcome": outcome}
				if mode := str(v, "mode"); mode == "sctp" || mode == "udp-fna" {
					details["mode"] = mode
				}
				if code := str(v, "failureCode"); len(code) > 0 && len(code) <= 96 {
					valid := true
					for _, c := range code {
						if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789-", c) {
							valid = false
							break
						}
					}
					if valid {
						details["failureCode"] = code
					}
				}
				if phase == "media-initialization" {
					if b, ok := v["video"].(bool); ok {
						details["video"] = b
					}
				}
				if phase == "video-receive" {
					for _, key := range []string{"videoRTP", "videoAuthenticated", "videoAuthFailed", "videoFrames", "videoFramesQueued", "videoTimestampFrames", "videoAssemblyGaps", "videoDamagedUnits", "videoAwaitIDR", "videoLatePackets", "videoReorderBuffered", "videoReorderExpired", "videoQueueDrops", "videoStreamSwitches", "videoRTX", "videoFeedback", "videoReplay", "registeredRelays", "videoNALSingle", "videoNALSTAP", "videoNALFU", "videoNALOther", "videoKeyframeHints", "videoKeyframesAssembled", "videoIncompleteFU", "videoMalformedNAL", "videoFragmentMismatch", "videoFeedbackTargets"} {
						if n, ok := v[key].(uint64); ok && n <= 1<<40 {
							details[key] = n
						}
					}
				}
				if phase == "relay-candidates" {
					for _, key := range []string{"sctp", "fna"} {
						if n, ok := v[key].(int); ok && n >= 0 && n <= 64 {
							details[key] = n
						}
					}
					for _, key := range []string{"hasSelfPID", "hasPeerPID"} {
						if b, ok := v[key].(bool); ok {
							details[key] = b
						}
					}
				}
				if phase == "remote-terminate" || phase == "remote-reject" {
					switch reason := str(v, "reason"); reason {
					case "", "busy", "declined", "rejected", "unavailable", "timeout", "failed", "accepted_elsewhere", "hangup", "user_ended", "normal", "call-ended", "other":
						details["reason"] = reason
					}
				}
				s.diagnostics.record(level, "call", "call."+phase, "Etapa da chamada nativa", Object{"instanceId": i.ID, "callId": callID, "details": details})
			}
		}
		return // never pass internal diagnostics through webhook, socket, or Graph
	}
	if e.Name == "call" {
		if envelope, ok := e.Data.(Object); ok {
			if call, ok := envelope["call"].(Object); ok {
				state := str(call, "providerState")
				reason := str(call, "providerReason")
				switch state {
				case "initiating", "ringing", "incoming_ringing", "connecting", "active", "ended":
					switch reason {
					case "", "rejected", "busy", "unavailable", "media-failed", "timeout", "connection-lost", "terminated", "answered-elsewhere":
					default:
						reason = "other"
					}
					s.diagnostics.record("info", "call", "call.lifecycle", "Estado da chamada", Object{"instanceId": i.ID, "callId": str(call, "callId"), "details": Object{"state": state, "reason": reason}})
				}
			}
		}
	}

	if e.OwnerJID != "" {
		if err := s.store.Identity(i.ID, e.OwnerJID, e.ProfileName); err != nil {
			slog.Warn("instance identity persistence failed")
		}
	}
	settings, _ := s.store.Settings(i.ID)
	if e.Name == "labels.edit" {
		if v, ok := e.Data.(map[string]any); ok {
			_ = s.store.SaveLabel(i.ID, v)
		}
	}
	if e.Name == "messages.set" {
		if batch, ok := e.Data.([]Message); ok {
			accepted := []Message{}
			for _, m := range batch {
				remote := str(m.Key, "remoteJid")
				if boolv(settings, "groupsIgnore") && (strings.HasSuffix(remote, "@g.us") || strings.HasSuffix(remote, "@broadcast")) {
					continue
				}
				if err := s.store.SaveMessage(i.ID, m); err == nil {
					accepted = append(accepted, m)
				}
			}
			if len(accepted) == 0 {
				return
			}
			e.Data = accepted
		}
	}
	if e.Message != nil {
		remote := str(e.Message.Key, "remoteJid")
		if boolv(settings, "groupsIgnore") && (strings.HasSuffix(remote, "@g.us") || strings.HasSuffix(remote, "@broadcast")) {
			return
		}
		if x := s.store.SaveMessage(i.ID, *e.Message); x != nil {
			slog.Warn("message persistence failed")
			return
		}
	}
	if e.Name == "messages.update" {
		if updates, ok := e.Data.([]Object); ok {
			for _, v := range updates {
				k, _ := v["key"].(map[string]any)
				u, _ := v["update"].(map[string]any)
				if str(k, "remoteJid") == "status@broadcast" && str(u, "status") == "READ" {
					_ = s.store.StatusView(i.ID, str(k, "id"), str(u, "participant"), int64(intv(u, "timestamp")))
				}
				if err := s.saveReceiptHint(i.ID, str(k, "id"), str(k, "remoteJid"), str(u, "status")); err != nil {
					slog.Warn("message status persistence failed")
				}
			}
		}
	}
	if e.Name == "messages.upsert" && e.Message != nil {
		if !s.miniappInput(i, *e.Message) {
			s.bots.enqueue(i, *e.Message)
		}
	}
	if e.Message != nil && (e.Name == "messages.upsert" && !boolv(e.Message.Key, "fromMe") || e.Name == "send.message") {
		s.cwQueue(i, *e.Message)
	}
	if e.Message != nil && (e.Name == "messages.upsert" || e.Name == "send.message") {
		s.mediaQueue(i, *e.Message)
	}
	s.enqueue(i, e)
}
func (s *Server) enqueue(i Instance, e Event) {
	s.graphEvent(i, e)
	s.externalEvents.enqueue(i, e)
	if s.sockets != nil {
		s.sockets.emit(i, e)
	}
	cfg, err := s.store.Webhook(i.ID)
	if err != nil {
		return
	}
	primary := Target{PhoneNumbers: cfg.PhoneNumbers, Enabled: cfg.Enabled, URL: cfg.URL, Headers: cfg.Headers, ByEvents: cfg.ByEvents, Events: cfg.Events}
	targets := append([]Target{primary}, cfg.Additional...)
	key := strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(e.Name))
	payload := Object{"event": e.Name, "instance": i.Name, "data": e.Data, "date_time": time.Now().UTC().Format(time.RFC3339Nano), "sender": e.OwnerJID, "server_url": s.serverURL}
	if cfg.Base64 && e.Message != nil && isMediaType(e.Message.MessageType) {
		if engine, err := s.engine(i); err == nil {
			ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
			data, mime, err := engine.Download(ctx, *e.Message)
			cancel()
			if err == nil && len(data) <= 10<<20 {
				raw, _ := json.Marshal(e.Data)
				m := Object{}
				if json.Unmarshal(raw, &m) == nil {
					m["base64"] = base64.StdEncoding.EncodeToString(data)
					m["mimetype"] = mime
					payload["data"] = m
				}
			} else {
				payload["mediaEnrichmentError"] = "media unavailable or above 10 MiB"
			}
		} else {
			payload["mediaEnrichmentError"] = "instance unavailable"
		}
	}

	for _, t := range targets {
		if !t.Enabled || t.URL == "" {
			continue
		}
		if len(t.Events) > 0 {
			found := false
			for _, x := range t.Events {
				if strings.EqualFold(x, key) || strings.EqualFold(x, e.Name) {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		if t.ByEvents {
			t.URL = strings.TrimRight(t.URL, "/") + "/" + strings.ToLower(strings.ReplaceAll(key, "_", "-"))
		}
		filtered := filterWebhookPayload(payload, key, t.PhoneNumbers)
		if filtered == nil {
			continue
		}
		b, err := json.Marshal(filtered)
		if err != nil {
			continue
		}
		if err = s.store.Queue(t, b); err != nil {
			slog.Warn("webhook enqueue failed")
		}
	}
}
func (s *Server) outbox() {
	defer s.wg.Done()
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			j, e := s.store.Next(s.ctx)
			if e != nil {
				continue
			}
			ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
			e = s.network.Deliver(ctx, j)
			cancel()
			s.store.Finish(j, e)
		}
	}
}
func state(i Instance, e Engine) Object {
	out := Object{"instance": Object{"instanceName": i.Name, "state": e.State()}}
	if provider, ok := e.(interface{ PairingSnapshot() (QR, string) }); ok {
		q, reason := provider.PairingSnapshot()
		if reason != "" {
			out["reason"] = reason
		}
		if q.Base64 != "" || q.PairingCode != "" {
			out["qrcode"] = q
		}
	}
	return out
}
func (s *Server) routes() {
	s.miniappRoutes()
	s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		write(w, 200, s.rootInfo(r))
	})
	s.mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if e := s.store.db.PingContext(r.Context()); e != nil {
			write(w, 503, Object{"status": "down"})
			return
		}
		write(w, 200, Object{"status": "ok", "provider": "WHATSAPP-WHATSMEOW", "version": Version})
	})
	s.mux.HandleFunc("POST /verify-creds", func(w http.ResponseWriter, r *http.Request) {
		if !s.admin(r) {
			writeError(w, unauthorized())
			return
		}
		write(w, 200, Object{"status": 200, "message": "Credentials are valid"})
	})
	s.mux.HandleFunc("POST /instance/create", s.create)
	s.mux.HandleFunc("GET /instance/fetchInstances", s.fetch)
	for op, method := range map[string]string{"connect": "GET", "connectionState": "GET", "restart": "POST", "logout": "DELETE", "delete": "DELETE"} {
		op := op
		s.mux.HandleFunc(method+" /instance/"+op+"/{instanceName}", func(w http.ResponseWriter, r *http.Request) { s.instanceAction(w, r, op) })
	}
	for _, op := range []string{"sendText", "sendMedia", "sendWhatsAppAudio", "sendReaction", "sendLocation", "sendPoll", "sendContact", "sendSticker", "sendPtv", "sendButtons", "sendList", "sendStatus"} {
		op := op
		s.mux.HandleFunc("POST /message/"+op+"/{instanceName}", func(w http.ResponseWriter, r *http.Request) { s.send(w, r, op) })
	}
	for _, x := range []struct{ Method, Group, Op string }{{"POST", "chat", "whatsappNumbers"}, {"POST", "chat", "fetchProfilePictureUrl"}, {"POST", "chat", "fetchProfile"}, {"POST", "chat", "findContacts"}, {"POST", "chat", "updateMessage"}, {"GET", "chat", "fetchPrivacySettings"}, {"POST", "chat", "updateBlockStatus"}, {"GET", "group", "inviteInfo"}, {"POST", "group", "updateGroupDescription"}, {"POST", "chat", "sendPresence"}, {"POST", "instance", "setPresence"}, {"POST", "chat", "markMessageAsRead"}, {"POST", "chat", "markMessageAsPlayed"}, {"DELETE", "chat", "deleteMessageForEveryone"}, {"GET", "group", "fetchAllGroups"}, {"GET", "group", "findGroupInfos"}, {"GET", "group", "participants"}, {"POST", "group", "create"}, {"POST", "group", "updateGroupSubject"}, {"DELETE", "group", "leaveGroup"}, {"GET", "group", "inviteCode"}, {"POST", "group", "revokeInviteCode"}, {"POST", "group", "updateSetting"}, {"POST", "group", "updateParticipant"}, {"POST", "group", "toggleEphemeral"}, {"GET", "group", "acceptInviteCode"}} {
		x := x
		s.mux.HandleFunc(x.Method+" /"+x.Group+"/"+x.Op+"/{instanceName}", func(w http.ResponseWriter, r *http.Request) { s.call(w, r, x.Op) })
	}
	for _, x := range []struct{ Method, Group, Op string }{{"POST", "chat", "archiveChat"}, {"POST", "chat", "markChatUnread"}, {"POST", "chat", "updateProfileName"}, {"POST", "chat", "updateProfileStatus"}, {"POST", "chat", "updatePrivacySettings"}, {"POST", "chat", "fetchBusinessProfile"}, {"POST", "chat", "updateProfilePicture"}, {"DELETE", "chat", "removeProfilePicture"}, {"POST", "group", "updateGroupPicture"}, {"POST", "group", "sendInvite"}, {"POST", "label", "handleLabel"}} {
		x := x
		s.mux.HandleFunc(x.Method+" /"+x.Group+"/"+x.Op+"/{instanceName}", func(w http.ResponseWriter, r *http.Request) { s.call(w, r, x.Op) })
	}
	for op, method := range map[string]string{"offer": "POST", "accept": "POST", "end": "POST", "reject": "POST", "mute": "POST", "mediaTicket": "POST", "videoMediaTicket": "POST", "list": "GET", "capabilities": "GET"} {
		op := op
		s.mux.HandleFunc(method+" /call/"+op+"/{instanceName}", func(w http.ResponseWriter, r *http.Request) { s.callVoIP(w, r, op) })
	}
	s.mux.HandleFunc("GET /voice/media", func(w http.ResponseWriter, r *http.Request) { s.callMedia.serve(w, r, false) })
	s.mux.HandleFunc("GET /video/media", func(w http.ResponseWriter, r *http.Request) { s.callMedia.serve(w, r, true) })
	s.mux.HandleFunc("GET /label/findLabels/{instanceName}", s.labels)
	for op, method := range map[string]string{"find": "GET", "create": "POST", "edit": "POST", "delete": "DELETE"} {
		op := op
		s.mux.HandleFunc(method+" /localTemplate/"+op+"/{instanceName}", func(w http.ResponseWriter, r *http.Request) { s.localTemplate(w, r, op) })
	}
	s.mux.HandleFunc("POST /message/sendTemplate/{instanceName}", s.sendTemplate)
	s.mux.HandleFunc("GET /chat/findPublishedStatuses/{instanceName}", s.publishedStatus)
	s.mux.HandleFunc("GET /chat/findPublishedStatusViews/{instanceName}/{statusId}", s.statusViews)
	s.mux.HandleFunc("DELETE /chat/deleteStatus/{instanceName}/{statusId}", s.statusDelete)
	s.mux.HandleFunc("POST /chat/getBase64FromMediaMessage/{instanceName}", s.download)
	s.mux.HandleFunc("POST /chat/findMessages/{instanceName}", s.findMessages)
	s.mux.HandleFunc("POST /chat/findStatusMessage/{instanceName}", s.findStatus)
	s.mux.HandleFunc("POST /chat/findChats/{instanceName}", s.findChats)
	s.mux.HandleFunc("GET /chat/findChatByRemoteJid/{instanceName}", s.findChats)
	s.mux.HandleFunc("POST /webhook/set/{instanceName}", s.webhookSet)
	s.mux.HandleFunc("GET /webhook/find/{instanceName}", s.webhookFind)
	s.mux.HandleFunc("POST /settings/set/{instanceName}", s.settingsSet)
	s.mux.HandleFunc("GET /settings/find/{instanceName}", s.settingsFind)
	for _, route := range upstreamRoutes() {
		if strings.HasPrefix(strings.SplitN(route, " ", 2)[1], "/manager-api/v1/storage/") {
			s.mux.HandleFunc(route, s.storage.action)
		}
	}
	for op, method := range map[string]string{"onWhatsapp": "baileysOnWhatsapp", "profilePictureUrl": "baileysProfilePictureUrl", "getUSyncDevices": "baileysGetUSyncDevices", "generateMessageTag": "baileysGenerateMessageTag", "getAuthState": "baileysGetAuthState", "assertSessions": "baileysAssertSessions"} {
		op, method := op, method
		s.mux.HandleFunc("POST /baileys/"+op+"/{instanceName}", func(w http.ResponseWriter, r *http.Request) { s.call(w, r, method) })
	}
	s.mux.HandleFunc("GET /proxy/find/{instanceName}", s.proxyAction)
	s.mux.HandleFunc("POST /proxy/set/{instanceName}", s.proxyAction)
	s.mux.HandleFunc("GET /metrics", s.metrics)
	s.mux.HandleFunc("GET /manager", s.managerView)
	s.mux.HandleFunc("GET /manager/", s.managerView)
	s.mux.HandleFunc("GET /v1/speech/catalog", s.speech.catalogAction)
	s.mux.HandleFunc("GET /manager-api/v1/migration/node-exporter", s.nodeSessionExportDownload)
	s.mux.HandleFunc("GET /manager-api/v1/embedding", s.embedding)
	s.mux.HandleFunc("PUT /manager-api/v1/embedding", s.embedding)
	for _, op := range []string{"snapshot", "statistics", "history", "archives", "export"} {
		s.mux.HandleFunc("GET /operations/"+op, s.operations)
	}
	for _, route := range upstreamRoutes() {
		if strings.HasPrefix(strings.SplitN(route, " ", 2)[1], "/diagnostics/") {
			s.mux.HandleFunc(route, s.diagnostics.action)
		}
	}
	for _, route := range upstreamRoutes() {
		if strings.HasPrefix(strings.SplitN(route, " ", 2)[1], "/v1/speech") || strings.HasPrefix(strings.SplitN(route, " ", 2)[1], "/v1/transcriptions") {
			s.mux.HandleFunc(route, s.speech.action)
		}
	}
	for _, route := range upstreamRoutes() {
		if isBotProvider(strings.Split(strings.SplitN(route, " ", 2)[1], "/")[1]) {
			s.mux.HandleFunc(route, s.bots.action)
		}
	}
	for _, route := range upstreamRoutes() {
		if strings.HasPrefix(strings.SplitN(route, " ", 2)[1], "/chatwoot/") {
			s.mux.HandleFunc(route, s.cwAction)
		}
	}
	for _, route := range []string{"GET /connecthub/find/{instanceName}", "POST /connecthub/set/{instanceName}", "POST /connecthub/webhook/{instanceName}"} {
		s.mux.HandleFunc(route, s.cwAction)
	}
	for _, p := range []string{"pusher", "rabbitmq", "sqs"} {
		s.mux.HandleFunc("GET /"+p+"/find/{instanceName}", s.externalEventAction)
		s.mux.HandleFunc("POST /"+p+"/set/{instanceName}", s.externalEventAction)
	}
	s.mux.HandleFunc("POST /s3/getMedia/{instanceName}", s.mediaAction)
	s.mux.HandleFunc("POST /s3/getMediaUrl/{instanceName}", s.mediaAction)
	s.mux.HandleFunc("GET /s3/media/{mediaId}/content", s.s3DownloadMedia)
	s.mux.Handle("/socket.io/", http.HandlerFunc(s.sockets.serve))
	s.mux.HandleFunc("GET /websocket/find/{instanceName}", s.externalEventAction)
	s.mux.HandleFunc("POST /websocket/set/{instanceName}", s.externalEventAction)
	for _, route := range upstreamRoutes() {
		path := strings.SplitN(route, " ", 2)[1]
		if strings.HasPrefix(path, "/template/") {
			s.mux.HandleFunc(route, s.externalMetaDisabled)
		} else if strings.HasPrefix(path, "/business/") {
			s.mux.HandleFunc(route, s.externalMetaDisabled)
		}
	}
	s.mux.HandleFunc("GET /meta/flow-endpoint/{instanceName}", s.externalMetaDisabled)
	s.mux.HandleFunc("PUT /meta/flow-endpoint/{instanceName}", s.externalMetaDisabled)
	s.mux.HandleFunc("POST /meta/flow-endpoint/{instanceName}", s.externalMetaDisabled)
	s.mux.HandleFunc("POST /meta/flows/session/{instanceName}", s.externalMetaDisabled)
	s.mux.HandleFunc("POST /webhook/meta/flows/{instanceName}", s.externalMetaDisabled)
	s.mux.HandleFunc("GET /webhook/meta", s.externalMetaDisabled)
	s.mux.HandleFunc("POST /webhook/meta", s.externalMetaDisabled)
	s.mux.HandleFunc("GET /compat/meta/{instanceName}", s.graphConfig)
	s.mux.HandleFunc("PUT /compat/meta/{instanceName}", s.graphConfig)
	s.mux.HandleFunc("POST /graph/{version}/{phoneNumberId}/messages", s.graphSend)
	s.mux.HandleFunc("POST /graph/{version}/{phoneNumberId}/transcriptions", s.graphTranscription)
	s.mux.HandleFunc("GET /graph/{version}/{phoneNumberId}/transcriptions/{jobId}", s.graphTranscription)
	s.mux.HandleFunc("POST /graph/{version}/{phoneNumberId}/transcriptions/{jobId}/retry", s.graphTranscription)
	s.mux.HandleFunc("DELETE /graph/{version}/{phoneNumberId}/transcriptions/{jobId}", s.graphTranscription)
	s.mux.HandleFunc("POST /graph/{version}/{phoneNumberId}/media", s.graphUploadMedia)
	s.mux.HandleFunc("GET /graph/{version}/{mediaId}", s.graphGetMedia)
	s.mux.HandleFunc("GET /graph/{version}/{mediaId}/content", s.graphDownloadMedia)
	s.mux.HandleFunc("POST /graph/{version}/{phoneNumberId}/status", s.graphPublishStatus)
	s.mux.HandleFunc("GET /graph/{version}/{phoneNumberId}/statuses", s.graphListStatuses)
	s.mux.HandleFunc("GET /graph/{version}/{phoneNumberId}/statuses/{statusId}/views", s.graphStatusItem)
	s.mux.HandleFunc("DELETE /graph/{version}/{phoneNumberId}/statuses/{statusId}", s.graphStatusItem)
	s.mux.HandleFunc("GET /graph/{version}/{businessAccountId}/message_templates", s.graphTemplates)
	s.mux.HandleFunc("GET /graph/{version}/{businessAccountId}/flows", s.externalMetaDisabled)
	s.mux.HandleFunc("POST /graph/{version}/{businessAccountId}/flows", s.externalMetaDisabled)
	s.mux.HandleFunc("GET /meta/flows/{flowAction}/{instanceName}", s.externalMetaDisabled)
	s.mux.HandleFunc("POST /meta/flows/{flowAction}/{instanceName}", s.externalMetaDisabled)
	s.mux.HandleFunc("GET /meta/flows/{flowAction}/{instanceName}/{flowId}", s.externalMetaDisabled)
	s.mux.HandleFunc("POST /meta/flows/{flowAction}/{instanceName}/{flowId}", s.externalMetaDisabled)
	s.mux.HandleFunc("PUT /meta/flows/{flowAction}/{instanceName}/{flowId}", s.externalMetaDisabled)
	s.mux.HandleFunc("DELETE /meta/flows/{flowAction}/{instanceName}/{flowId}", s.externalMetaDisabled)
	// All known upstream paths not implemented here return explicit 501, never fake success.
	for _, route := range upstreamRoutes() {
		if supportedRoutes[route] {
			continue
		}
		s.mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			if r.PathValue("instanceName") != "" {
				if _, e := s.authorized(r); e != nil {
					writeError(w, e)
					return
				}
			} else if !s.admin(r) {
				writeError(w, unauthorized())
				return
			}
			writeError(w, ErrUnsupported)
		})
	}
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { writeError(w, &ResponseError{404, "Route not found"}) })
}
func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, unauthorized())
		return
	}
	var b struct {
		InstanceName    string        `json:"instanceName"`
		Integration     string        `json:"integration"`
		Token           string        `json:"token"`
		Number          string        `json:"number"`
		QR              bool          `json:"qrcode"`
		Webhook         *WebhookInput `json:"webhook"`
		SyncFullHistory bool          `json:"syncFullHistory"`
	}
	var raw Object
	if e := decode(w, r, &raw); e != nil {
		writeError(w, e)
		return
	}
	data, _ := json.Marshal(raw)
	if e := json.Unmarshal(data, &b); e != nil {
		writeError(w, bad("invalid instance data"))
		return
	}
	if !namePattern.MatchString(b.InstanceName) {
		writeError(w, bad("invalid instanceName"))
		return
	}
	if b.Integration == "" {
		b.Integration = "WHATSAPP-WHATSMEOW"
	}
	// WHATSAPP-BAILEYS and WHATSAPP-ZAPO do not represent equivalent session formats.
	if b.Integration == "WHATSAPP-BAILEYS" && os.Getenv("ALLOW_LEGACY_BAILEYS_ALIAS") == "true" {
		b.Integration = "WHATSAPP-WHATSMEOW"
	}
	if b.Integration == metaProvider {
		s.externalMetaDisabled(w, r)
		return
	}
	if b.Integration != "WHATSAPP-WHATSMEOW" {
		writeError(w, ErrUnsupported)
		return
	}
	if b.Number != "" && !phonePattern.MatchString(b.Number) {
		writeError(w, bad("invalid pairing number"))
		return
	}
	for _, k := range []string{"typebot_url", "typebot", "websocket", "rabbitmq", "nats", "sqs", "proxyHost", "chatwootAccountId", "connectHubAccountId", "businessId"} {
		if v := raw[k]; v != nil && v != false && v != "" {
			writeError(w, ErrUnsupported)
			return
		}
	}
	if b.Token == "" {
		random := make([]byte, 32)
		if _, e := rand.Read(random); e != nil {
			writeError(w, e)
			return
		}
		b.Token = hex.EncodeToString(random)
	} else if len(b.Token) > 512 {
		writeError(w, bad("token too long"))
		return
	}
	i := Instance{ID: uuid.NewString(), Name: b.InstanceName, Integration: b.Integration, Number: b.Number, TokenHash: digest(b.Token), Status: "close", Created: time.Now().UTC().Format(time.RFC3339Nano)}
	cfg := Webhook{Events: []string{}, Additional: []Target{}}
	if b.Webhook != nil {
		v, e := webhookConfig(cfg, *b.Webhook)
		if e != nil {
			writeError(w, e)
			return
		}
		cfg = v
	}
	settings := Object{"rejectCall": false, "msgCall": "", "groupsIgnore": true, "alwaysOnline": false, "readMessages": false, "readStatus": false, "syncFullHistory": false}
	settings, e := mergeSettings(settings, raw, true)
	if e != nil {
		writeError(w, e)
		return
	}
	if _, ok := raw["groupsIgnore"]; !ok {
		raw["groupsIgnore"] = raw["groups_ignore"]
	}
	if v, ok := raw["groupsIgnore"].(bool); ok {
		settings["groupsIgnore"] = v
	}
	if e := s.store.Insert(i, b.Token, settings, cfg); e != nil {
		writeError(w, conflict("instance name or token already exists"))
		return
	}
	engine, e := s.engine(i)
	if e != nil {
		_ = s.store.Delete(i.ID)
		writeError(w, e)
		return
	}
	s.enqueue(i, Event{Name: "instance.create", Data: Object{"instanceName": i.Name, "instanceId": i.ID}})
	resp := Object{"instance": Object{"instanceName": i.Name, "instanceId": i.ID, "integration": i.Integration, "status": engine.State()}, "hash": b.Token, "settings": settings, "webhook": Object{"webhookUrl": cfg.URL, "webhookHeaders": cfg.Headers, "webhookByEvents": cfg.ByEvents, "webhookBase64": cfg.Base64}, "provider": "WHATSAPP-WHATSMEOW"}
	if b.QR {
		ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
		defer cancel()
		qr, e := engine.Connect(ctx, strings.TrimPrefix(b.Number, "+"))
		if e != nil {
			resp["connectionError"] = "Instance created; connect separately to retry"
		} else {
			resp["qrcode"] = qr
		}
		resp["instance"].(Object)["status"] = engine.State()
	}
	write(w, 201, resp)
}
func (s *Server) fetch(w http.ResponseWriter, r *http.Request) {
	k := r.Header.Get("apikey")
	if k == "" {
		writeError(w, unauthorized())
		return
	}
	items, e := s.store.List()
	if e != nil {
		writeError(w, e)
		return
	}
	out := []Object{}
	authorized := s.admin(r)
	for _, i := range items {
		if !s.admin(r) && !eq(i.TokenHash, digest(k)) {
			continue
		}
		authorized = true
		q := r.URL.Query()
		if v := q.Get("instanceName"); v != "" && v != i.Name {
			continue
		}
		if v := q.Get("instanceId"); v != "" && v != i.ID {
			continue
		}
		if v := q.Get("number"); v != "" && v != i.Number {
			continue
		}
		if i.Integration != "WHATSAPP-WHATSMEOW" && i.Integration != metaProvider {
			continue // retain retired provider rows only in storage/backups
		}
		i.Status = s.state(i)
		settings, _ := s.store.Settings(i.ID)
		token, err := s.store.Token(i.ID)
		if err != nil {
			writeError(w, err)
			return
		}
		out = append(out, Object{"token": token, "clientName": "connect-api-go", "id": i.ID, "name": i.Name, "integration": i.Integration, "number": i.Number, "ownerJid": i.OwnerJID, "profileName": i.ProfileName, "connectionStatus": i.Status, "connectionReason": s.connectionReason(i), "createdAt": i.Created, "Setting": settings, "_count": Object{"Message": s.cachedMessageCount(r.Context(), i.ID)}})
	}
	if !authorized {
		writeError(w, unauthorized())
		return
	}
	if len(out) == 0 && (r.URL.Query().Get("instanceName") != "" || r.URL.Query().Get("instanceId") != "" || r.URL.Query().Get("number") != "") {
		writeError(w, &ResponseError{404, "Instance not found"})
		return
	}
	write(w, 200, out)
}
func (s *Server) instanceAction(w http.ResponseWriter, r *http.Request, op string) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	// Historical Business records remain readable and explicitly inactive.
	// Status is a local, tenant-scoped lookup; never instantiate that provider.
	if i.Integration == metaProvider && op == "connectionState" {
		write(w, 200, Object{"instance": Object{"instanceName": i.Name, "state": "close"}, "reason": "external-provider-retired"})
		return
	}
	engine, e := s.engine(i)
	if e != nil {
		writeError(w, e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
	defer cancel()
	switch op {
	case "connectionState":
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		write(w, 200, state(i, engine))
	case "connect":
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		phone := r.URL.Query().Get("number")
		if phone != "" && !phonePattern.MatchString(phone) {
			writeError(w, bad("invalid pairing phone"))
			return
		}
		if engine.State() == "open" {
			write(w, 200, state(i, engine))
			return
		}
		qr, e := engine.Connect(ctx, strings.TrimPrefix(phone, "+"))
		if e != nil {
			writeError(w, e)
			return
		}
		if qr.Code == "" && qr.PairingCode == "" {
			write(w, 200, state(i, engine))
			return
		}
		write(w, 200, qr)
	case "restart":
		if e = engine.Restart(ctx); e != nil {
			writeError(w, e)
			return
		}
		write(w, 200, state(i, engine))
	case "logout":
		if e = engine.Logout(ctx); e != nil {
			writeError(w, e)
			return
		}
		_ = s.store.Identity(i.ID, "", "")
		write(w, 200, Object{"status": "SUCCESS", "error": false, "response": Object{"message": "Instance logged out"}})
	case "delete":
		if engine.State() == "open" {
			if e = engine.Logout(ctx); e != nil {
				writeError(w, e)
				return
			}
		}
		s.enqueue(i, Event{Name: "instance.delete", Data: Object{"instanceName": i.Name, "instanceId": i.ID}})
		s.mu.Lock()
		e = engine.Close()
		if e == nil {
			delete(s.engines, i.ID)
		}
		s.mu.Unlock()
		if e != nil {
			writeError(w, e)
			return
		}
		if e = s.store.Delete(i.ID); e != nil {
			writeError(w, e)
			return
		}
		if _, e = uuid.Parse(i.ID); e == nil {
			if e = os.RemoveAll(filepath.Join(s.dataDir, "sessions", i.ID)); e != nil {
				slog.Warn("local session cleanup failed")
			}
		}
		write(w, 200, Object{"status": "SUCCESS", "error": false, "response": Object{"message": "Instance deleted"}})
	}
}
func (s *Server) send(w http.ResponseWriter, r *http.Request, op string) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	engine, e := s.engine(i)
	if e != nil {
		writeError(w, e)
		return
	}
	if engine.State() != "open" {
		writeError(w, ErrDisconnected)
		return
	}
	req, e := s.messageRequest(w, r, op)
	if e != nil {
		writeError(w, e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if op == "sendStatus" && (!req.AllContacts || len(req.StatusJIDs) > 0) {
		writeError(w, ErrUnsupported)
		return
	}
	if op == "sendStatus" && req.StatusType != "text" {
		req.Media = req.Content
		req.MediaType = req.StatusType
		if e = s.resolveMedia(ctx, &req, "sendMedia"); e != nil {
			writeError(w, e)
			return
		}
	}
	if op == "sendButtons" && req.ThumbnailURL != "" {
		data, mime, e := s.network.Fetch(ctx, req.ThumbnailURL)
		if e != nil {
			writeError(w, e)
			return
		}
		req.Bytes = data
		req.MIME = strings.Split(mime, ";")[0]
		if !strings.HasPrefix(req.MIME, "image/") {
			writeError(w, bad("thumbnail image required"))
			return
		}
	}
	if op == "sendMedia" || op == "sendWhatsAppAudio" || op == "sendSticker" || op == "sendPtv" {
		if e = s.resolveMedia(ctx, &req, op); e != nil {
			writeError(w, e)
			return
		}
	}
	m, e := engine.Send(ctx, op, req)
	if e != nil {
		writeError(w, e)
		return
	}
	m.InstanceID = i.ID
	if e = s.store.SaveMessage(i.ID, m); e != nil {
		slog.Warn("message accepted by provider but persistence failed")
		write(w, 202, Object{"key": m.Key, "message": m.Message, "status": "ACCEPTED", "warning": "Local persistence failed; do not resend automatically"})
		return
	}
	_ = s.store.SaveUpdate(i.ID, str(m.Key, "id"), str(m.Key, "remoteJid"), "SERVER_ACK")
	s.mediaQueue(i, m) // after confirmed provider acceptance and durable message save; duplicate upserts are deduped
	s.enqueue(i, Event{Name: "send.message", Data: m})
	write(w, 201, m)
}
func (s *Server) messageRequest(w http.ResponseWriter, r *http.Request, op string) (Request, error) {
	var req Request
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	content, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if content == "multipart/form-data" {
		if e := r.ParseMultipartForm(1 << 20); e != nil {
			return req, bad("invalid multipart form")
		}
		defer r.MultipartForm.RemoveAll()
		req.Number = r.FormValue("number")
		req.MediaType = r.FormValue("mediatype")
		req.MIME = r.FormValue("mimetype")
		req.Caption = r.FormValue("caption")
		req.Filename = r.FormValue("fileName")
		req.Intent = r.FormValue("intent")
		req.StatusType = r.FormValue("type")
		req.Content = r.FormValue("content")
		req.AllContacts = r.FormValue("allContacts") == "true"
		req.BackgroundColor = r.FormValue("backgroundColor")
		if raw := r.FormValue("statusJidList"); raw != "" {
			if json.Unmarshal([]byte(raw), &req.StatusJIDs) != nil {
				req.StatusJIDs = strings.Fields(raw)
			}
		}
		if v := r.FormValue("delay"); v != "" {
			n, e := strconv.Atoi(v)
			if e != nil {
				return req, bad("invalid delay")
			}
			req.Delay = n
		}
		for _, field := range []string{"ptt", "recordedByMicrophone", "encoding"} {
			v := r.FormValue(field)
			if v == "" {
				continue
			}
			if v != "true" && v != "false" {
				return req, bad("invalid boolean")
			}
			b := v == "true"
			switch field {
			case "ptt":
				req.PTT = &b
			case "recordedByMicrophone":
				req.Recorded = b
			case "encoding":
				req.Encoding = &b
			}
		}
		f, h, e := r.FormFile("file")
		if e != nil {
			return req, bad("file is required")
		}
		defer f.Close()
		req.Bytes, e = io.ReadAll(io.LimitReader(f, maxMedia+1))
		if e != nil || len(req.Bytes) > maxMedia {
			return req, bad("media limit 20 MiB")
		}
		if req.Filename == "" {
			req.Filename = h.Filename
		}
		if req.MIME == "" {
			req.MIME = h.Header.Get("Content-Type")
		}
		return req, nil
	}
	var raw Object
	if e := decode(w, r, &raw); e != nil {
		return req, e
	}
	raw = normalizePayload(raw)
	if raw["webhookUrl"] != nil && raw["webhookUrl"] != "" {
		return req, ErrUnsupported
	}

	b, _ := json.Marshal(raw)
	if e := json.Unmarshal(b, &req); e != nil {
		return req, bad("invalid message request")
	}
	return req, nil
}
func (s *Server) resolveMedia(ctx context.Context, r *Request, op string) error {
	if len(r.Bytes) > 0 {
		if r.MIME == "" {
			r.MIME = http.DetectContentType(r.Bytes)
		}
		return nil
	}
	v := r.Media
	switch op {
	case "sendWhatsAppAudio":
		v = r.Audio
	case "sendSticker":
		v = r.Sticker
	case "sendPtv":
		v = r.Video
	}
	if strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "http://") {
		b, t, e := s.network.Fetch(ctx, v)
		if e != nil {
			return e
		}
		r.Bytes = b
		if r.MIME == "" {
			r.MIME = strings.Split(t, ";")[0]
		}
		return nil
	}
	if strings.HasPrefix(v, "data:") {
		a, b, ok := strings.Cut(v, ",")
		if !ok || !strings.HasSuffix(a, ";base64") {
			return bad("invalid media data URI")
		}
		if r.MIME == "" {
			r.MIME = strings.TrimSuffix(strings.TrimPrefix(a, "data:"), ";base64")
		}
		v = b
	}
	if len(v) > base64.StdEncoding.EncodedLen(maxMedia)+4 {
		return bad("media exceeds 20 MiB")
	}
	b, e := base64.StdEncoding.DecodeString(v)
	if e != nil || len(b) == 0 || len(b) > maxMedia {
		return bad("media must be URL, multipart or base64")
	}
	r.Bytes = b
	if r.MIME == "" {
		r.MIME = http.DetectContentType(b)
	}
	return nil
}
func (s *Server) call(w http.ResponseWriter, r *http.Request, op string) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	body := Object{}
	if r.Method != "GET" && r.Body != nil && r.ContentLength != 0 {
		if e = decode(w, r, &body); e != nil {
			writeError(w, e)
			return
		}
	}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			body[k] = v[0]
		}
	}
	if op == "findContacts" && s.state(i) != "open" {
		contacts, imported, x := s.store.importedContacts(i.ID, body)
		if x != nil {
			writeError(w, x)
			return
		}
		if imported {
			write(w, 200, contacts)
			return
		}
	}
	engine, e := s.engine(i)
	if e != nil {
		writeError(w, e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if op == "updateGroupPicture" || op == "updateProfilePicture" {
		key := "picture"
		if op == "updateGroupPicture" {
			key = "image"
		}
		req := Request{Media: str(body, key)}
		if e = s.resolveMedia(ctx, &req, "sendMedia"); e != nil {
			writeError(w, e)
			return
		}
		if len(req.Bytes) < 4 || req.Bytes[0] != 0xff || req.Bytes[1] != 0xd8 || req.Bytes[2] != 0xff {
			writeError(w, bad("JPEG image required"))
			return
		}
		body["imageData"] = base64.StdEncoding.EncodeToString(req.Bytes)
	}
	v, e := engine.Call(ctx, op, body)
	if e != nil {
		writeError(w, e)
		return
	}
	status := 200
	if r.Method == "POST" {
		status = 201
		switch op {
		case "whatsappNumbers", "fetchProfilePictureUrl", "fetchProfile", "findStatusMessage", "findContacts", "updateMessage", "fetchBusinessProfile":
			status = 200
		}
	}
	if op == "deleteMessageForEveryone" {
		status = 201
	}
	if m, ok := v.(map[string]any); ok {
		if boolv(m, "partial") {
			status = 207
		} else if op == "sendInvite" && !boolv(m, "send") {
			status = 502
		}
	}
	write(w, status, v)
}
func (s *Server) findMessages(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	b := Object{}
	if r.Body != nil && r.ContentLength != 0 {
		if e = decode(w, r, &b); e != nil {
			writeError(w, e)
			return
		}
	}
	query, e := parseMessageQuery(b)
	if e != nil {
		writeError(w, e)
		return
	}
	result, e := s.store.findMessagesPage(i.ID, query)
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, Object{"messages": result})
}
func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	var b struct {
		Message Message `json:"message"`
		Convert bool    `json:"convertToMp4"`
	}
	if e = decode(w, r, &b); e != nil {
		writeError(w, e)
		return
	}
	if b.Convert {
		writeError(w, ErrUnsupported)
		return
	}
	// Only allow media belonging to this instance's persisted messages, never arbitrary CDN objects.
	if id := str(b.Message.Key, "id"); id != "" {
		b.Message, e = s.store.Message(i.ID, id, str(b.Message.Key, "remoteJid"))
		if e != nil {
			writeError(w, e)
			return
		}
	} else {
		writeError(w, bad("message key required"))
		return
	}
	engine, e := s.engine(i)
	if e != nil {
		writeError(w, e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	data, mime, e := engine.Download(ctx, b.Message)
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 201, Object{"base64": base64.StdEncoding.EncodeToString(data), "mimetype": mime, "mediaType": b.Message.MessageType})
}
func webhookConfig(old Webhook, b WebhookInput) (Webhook, error) {

	if b.Enabled {
		if e := validURL(b.URL); e != nil {
			return old, e
		}
	}
	if len(b.URL) > 500 {
		return old, bad("webhook URL too long")
	}
	v := Webhook{PhoneNumbers: old.PhoneNumbers, Enabled: b.Enabled, URL: b.URL, Headers: b.Headers, ByEvents: b.ByEvents, Base64: b.Base64, Events: b.Events, Additional: old.Additional}
	if b.PhoneNumbers != nil {
		nums, err := normalizeWebhookNumbers(b.PhoneNumbers)
		if err != nil {
			return old, err
		}
		v.PhoneNumbers = nums
	}
	if v.PhoneNumbers == nil {
		v.PhoneNumbers = []string{}
	}
	if v.Events == nil {
		v.Events = []string{}
	}
	if b.Additional != nil {
		if len(*b.Additional) >= maxWebhooksPerInstance {
			return old, bad(fmt.Sprintf("at most %d additional targets", maxWebhooksPerInstance-1))
		}
		v.Additional = append([]Target{}, (*b.Additional)...)
		hasFilters := false
		for _, t := range old.Additional {
			if len(t.PhoneNumbers) > 0 {
				hasFilters = true
			}
		}
		for i := range v.Additional {
			t := &v.Additional[i]
			t.URL = strings.TrimSpace(t.URL)
			t.Name = strings.TrimSpace(t.Name)
			if t.PhoneNumbers == nil && hasFilters {
				matches := 0
				for _, prev := range old.Additional {
					if prev.URL == t.URL && prev.Name == t.Name {
						matches++
						t.PhoneNumbers = prev.PhoneNumbers
					}
				}
				if matches != 1 {
					return old, bad("Specify phoneNumbers explicitly when changing targets with existing filters")
				}
			}
			nums, err := normalizeWebhookNumbers(t.PhoneNumbers)
			if err != nil {
				return old, err
			}
			t.PhoneNumbers = nums
		}
	}
	for _, t := range v.Additional {
		if t.Enabled {
			if e := validURL(t.URL); e != nil {
				return old, e
			}
		}
	}
	return v, nil
}
func (s *Server) webhookSet(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	var b struct {
		Webhook *WebhookInput `json:"webhook"`
	}
	if e = decode(w, r, &b); e != nil {
		writeError(w, e)
		return
	}
	if b.Webhook == nil {
		writeError(w, bad("webhook configuration required"))
		return
	}
	old, e := s.store.Webhook(i.ID)
	if e != nil {
		writeError(w, e)
		return
	}
	v, e := webhookConfig(old, *b.Webhook)
	if e != nil {
		writeError(w, e)
		return
	}
	if e = s.store.SetWebhook(i.ID, v); e != nil {
		writeError(w, e)
		return
	}
	write(w, 201, v)
}
func (s *Server) webhookFind(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	v, e := s.store.Webhook(i.ID)
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, v)
}
func (s *Server) settingsFind(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	v, e := s.store.Settings(i.ID)
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, v)
}
func (s *Server) settingsSet(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	b := Object{}
	if e = decode(w, r, &b); e != nil {
		writeError(w, e)
		return
	}
	old, e := s.store.Settings(i.ID)
	if e != nil {
		writeError(w, e)
		return
	}
	next, e := mergeSettings(old, b, false)
	if e != nil {
		writeError(w, e)
		return
	}
	if e = s.store.SetSettings(i.ID, next); e != nil {
		writeError(w, e)
		return
	}
	if engine, e := s.engine(i); e == nil {
		if configurable, ok := engine.(interface{ Configure(Object) }); ok {
			configurable.Configure(next)
		}
	}
	write(w, 201, next)
}

func (s *Server) findStatus(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	b := Object{}
	if e = decode(w, r, &b); e != nil {
		writeError(w, e)
		return
	}
	where, _ := b["where"].(map[string]any)
	limit := intv(b, "offset")
	if limit < 1 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	page := intv(b, "page")
	if page < 1 {
		page = 1
	}
	if page > 10000 {
		writeError(w, bad("page exceeds limit"))
		return
	}
	v, e := s.store.Updates(i.ID, str(where, "id"), str(where, "remoteJid"), limit, (page-1)*limit)
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, v)
}
func (s *Server) findChats(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	b := Object{}
	if r.Method == "POST" {
		if e = decode(w, r, &b); e != nil {
			writeError(w, e)
			return
		}
	} else {
		remote := r.URL.Query().Get("remoteJid")
		if remote == "" {
			writeError(w, bad("remoteJid required"))
			return
		}
		b["where"] = Object{"remoteJid": remote}
		b["take"] = float64(1)
	}
	q, e := parseChatQuery(b)
	if e != nil {
		writeError(w, e)
		return
	}
	v, e := s.store.findChats(i.ID, q)
	if e != nil {
		writeError(w, e)
		return
	}
	if r.Method == "GET" {
		if len(v) == 0 {
			write(w, 200, nil)
		} else {
			write(w, 200, v[0])
		}
		return
	}
	write(w, 200, v)
}

func mergeSettings(old, b Object, allowOther bool) (Object, error) {
	aliases := map[string]string{"reject_call": "rejectCall", "groups_ignore": "groupsIgnore", "always_online": "alwaysOnline", "read_messages": "readMessages", "read_status": "readStatus", "sync_full_history": "syncFullHistory", "msg_call": "msgCall"}
	for k, v := range b {
		if next, ok := aliases[k]; ok {
			if _, exists := b[next]; !exists {
				b[next] = v
			}
			delete(b, k)
		}
	}
	for k, v := range b {
		switch k {
		case "groupsIgnore", "rejectCall", "alwaysOnline", "readMessages", "readStatus", "syncFullHistory":
			if _, ok := v.(bool); !ok {
				return nil, bad("setting must be boolean")
			}
			old[k] = v
		case "voipMaxConcurrentCalls":
			if !nativeVoIPConfigured() {
				if !allowOther {
					return nil, ErrUnsupported
				}
				continue
			}
			if _, ok := nativeInstanceLimit(v); !ok {
				return nil, bad("voipMaxConcurrentCalls must be a positive integer")
			}
			old[k] = v
		case "msgCall":
			t, ok := v.(string)
			if !ok || len([]rune(t)) > 4096 {
				return nil, bad("invalid msgCall")
			}
			old[k] = t
		default:
			if !allowOther {
				return nil, ErrUnsupported
			}
		}
	}
	return old, nil
}
func isMediaType(v string) bool {
	switch v {
	case "imageMessage", "videoMessage", "audioMessage", "documentMessage", "stickerMessage", "ptvMessage":
		return true
	}
	return false
}
func (s *Server) labels(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	v, e := s.store.Labels(i.ID)
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, v)
}

var statusPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func (s *Server) publishedStatus(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit < 1 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	if page > 10000 {
		writeError(w, bad("page limit exceeded"))
		return
	}
	v, n, e := s.store.PublishedStatuses(i.ID, limit, (page-1)*limit)
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, Object{"messages": Object{"total": n, "pages": (n + limit - 1) / limit, "currentPage": page, "records": v}})
}
func (s *Server) statusViews(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	id := r.PathValue("statusId")
	if !statusPattern.MatchString(id) {
		writeError(w, bad("invalid status id"))
		return
	}
	m, e := s.store.Message(i.ID, id, "status@broadcast")
	if e != nil || !boolv(m.Key, "fromMe") {
		writeError(w, &ResponseError{404, "published status not found"})
		return
	}
	v, e := s.store.StatusViews(i.ID, id)
	if e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, Object{"statusId": id, "views": v, "total": len(v)})
}
func (s *Server) statusDelete(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	id := r.PathValue("statusId")
	if !statusPattern.MatchString(id) {
		writeError(w, bad("invalid status id"))
		return
	}
	m, e := s.store.Message(i.ID, id, "status@broadcast")
	if e != nil || !boolv(m.Key, "fromMe") {
		writeError(w, &ResponseError{404, "published status not found"})
		return
	}
	engine, e := s.engine(i)
	if e != nil {
		writeError(w, e)
		return
	}
	v, e := engine.Call(r.Context(), "deleteMessageForEveryone", Object{"id": id, "remoteJid": "status@broadcast", "fromMe": true})
	if e != nil {
		writeError(w, e)
		return
	}
	_ = s.store.DeleteStatus(i.ID, id)
	write(w, 200, v)
}

func (s *Server) pingPGAuthConnections() error {
	s.mu.Lock()
	var engines []*WA
	for _, e := range s.engines {
		if w, ok := e.(*WA); ok && w.pgSession != nil {
			engines = append(engines, w)
		}
	}
	s.mu.Unlock()
	for _, w := range engines {
		ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
		e := w.pgSession.connection.PingContext(ctx)
		cancel()
		if e != nil {
			w.mu.RLock()
			closed := w.closed
			w.mu.RUnlock()
			if !closed {
				return errors.New("PostgreSQL auth connection ownership lost")
			}
		}
	}
	return nil
}
