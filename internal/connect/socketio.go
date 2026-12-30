package connect

import (
	"net/http"
	"os"

	"github.com/zishang520/socket.io/v2/socket"
	"strings"
	"sync"
	"time"
)

type SocketRuntime struct {
	mu         sync.RWMutex
	namespaces map[string]socket.Namespace
	s          *Server
	io         *socket.Server
	handler    http.Handler
}

func newSocketRuntime(s *Server) *SocketRuntime {
	opts := socket.DefaultServerOptions()
	opts.SetServeClient(false)
	opts.SetMaxHttpBufferSize(1 << 20)
	opts.SetConnectTimeout(10 * time.Second)
	io := socket.NewServer(nil, opts)
	r := &SocketRuntime{s: s, io: io, namespaces: map[string]socket.Namespace{}}
	r.handler = io.ServeHandler(opts)
	middleware := func(client *socket.Socket, next func(*socket.ExtendedError)) {
		if !externalEnabled("websocket") {
			next(socket.NewExtendedError("Socket.IO disabled", nil))
			return
		}
		h := client.Handshake()
		key := ""
		if m, ok := h.Auth.(map[string]any); ok {
			key = str(m, "apikey")
		}
		if key == "" {
			if x := h.Headers["Apikey"]; len(x) > 0 {
				key = x[0]
			}
			if x := h.Headers["apikey"]; key == "" && len(x) > 0 {
				key = x[0]
			}
		}
		// Prefer auth/header; query is supported for existing clients but can appear in proxy logs.
		if key == "" {
			if x := h.Query["apikey"]; len(x) > 0 {
				key = x[0]
			}
		}
		if key == "" || len(key) > 4096 {
			next(socket.NewExtendedError("Unauthorized", nil))
			return
		}
		admin := eq(s.tokenHash, digest(key))
		ns := strings.TrimPrefix(client.Nsp().Name(), "/")
		if ns != "" {
			instance, e := s.store.Get(ns)
			if e != nil || !admin && !eq(instance.TokenHash, digest(key)) {
				next(socket.NewExtendedError("Unauthorized", nil))
				return
			}
			client.SetData(Object{"instance": instance.ID, "admin": admin})
		} else if admin {
			client.SetData(Object{"admin": true})
		} else {
			var id string
			e := s.store.db.QueryRow("SELECT id FROM instances WHERE token_hash=?", digest(key)).Scan(&id)
			if e != nil {
				next(socket.NewExtendedError("Unauthorized", nil))
				return
			}
			client.SetData(Object{"instance": id, "admin": false})
		}
		next(nil)
	}
	connect := func(args ...any) {
		if len(args) == 0 {
			return
		}
		c, ok := args[0].(*socket.Socket)
		if !ok {
			return
		}
		v := asObject(c.Data())
		if c.Nsp().Name() != "/" {
			if id := str(v, "instance"); id != "" {
				c.Join(socket.Room("instance:" + id))
				r.mu.Lock()
				r.namespaces[c.Nsp().Name()] = c.Nsp()
				r.mu.Unlock()
			}
		} else {
			if boolv(v, "admin") {
				c.Join(socket.Room("admin"))
			} else if id := str(v, "instance"); id != "" {
				c.Join(socket.Room("instance:" + id))
			}
		}
		for _, name := range []string{"voice:subscribe", "voice:audio", "voice:unsubscribe", "sendNode"} {
			c.On(name, func(args ...any) {
				if len(args) > 0 {
					if ack, ok := args[len(args)-1].(socket.Ack); ok {
						ack([]any{Object{"ok": false, "error": "Provider operation unsupported"}}, nil)
					}
				}
			})
		}
	}
	io.Use(middleware)
	io.On("connection", connect)
	// Only provision namespaces for an existing instance, never arbitrary caller strings.
	match := socket.ParentNspNameMatchFn(new(func(string, any, func(error, bool))))
	*match = func(nsp string, _ any, next func(error, bool)) {
		name := strings.TrimPrefix(nsp, "/")
		if !namePattern.MatchString(name) {
			next(nil, false)
			return
		}
		_, e := s.store.Get(name)
		next(nil, e == nil)
	}
	parent := io.Of(match, nil)
	parent.Use(middleware)
	parent.On("connection", connect)
	return r
}
func (r *SocketRuntime) serve(w http.ResponseWriter, req *http.Request) {
	if !externalEnabled("websocket") {
		writeError(w, &ResponseError{409, "Socket.IO disabled"})
		return
	}
	origin := req.Header.Get("Origin")
	if origin != "" {
		allowed := strings.EqualFold(strings.TrimRight(origin, "/"), strings.TrimRight(r.s.serverURL, "/"))
		for _, v := range strings.Split(os.Getenv("WEBSOCKET_ALLOWED_ORIGINS"), ",") {
			if strings.TrimSpace(v) != "" && strings.EqualFold(strings.TrimRight(strings.TrimSpace(v), "/"), strings.TrimRight(origin, "/")) {
				allowed = true
			}
		}
		if !allowed {
			writeError(w, &ResponseError{403, "Socket.IO origin not allowed"})
			return
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Headers", "apikey, content-type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if req.Method == "OPTIONS" {
			w.WriteHeader(204)
			return
		}
	}
	r.handler.ServeHTTP(w, req)
}
func (r *SocketRuntime) emit(i Instance, e Event) {
	if !externalEnabled("websocket") {
		return
	}
	// Scoped namespaces cannot receive material from other instance names. Avoid exposing API credentials.
	payload := Object{"event": e.Name, "instance": i.Name, "data": e.Data, "server_url": r.s.serverURL, "date_time": nowISO(), "sender": e.OwnerJID}
	cfg, x := r.s.eventConfig(i.ID, "websocket")
	if x == nil && boolv(cfg, "enabled") {
		key := strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(e.Name))
		eligible := len(list(cfg, "events")) == 0
		for _, v := range list(cfg, "events") {
			if strings.EqualFold(v, key) || strings.EqualFold(v, e.Name) {
				eligible = true
			}
		}
		if eligible {
			r.mu.RLock()
			ns := r.namespaces["/"+i.Name]
			r.mu.RUnlock()
			if ns != nil {
				_ = ns.To(socket.Room("instance:"+i.ID)).Emit(e.Name, payload)
			}
			_ = r.io.To(socket.Room("instance:"+i.ID)).Emit(e.Name, payload)
		}
	}
	if strings.EqualFold(os.Getenv("WEBSOCKET_GLOBAL_EVENTS"), "true") {
		_ = r.io.To(socket.Room("admin")).Emit(e.Name, payload)
	}
}
func (r *SocketRuntime) close() { r.io.Close(nil) }
