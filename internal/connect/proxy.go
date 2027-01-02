package connect

import (
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

func (s *Store) openValue(aad, value string) (string, error) {
	b, e := base64.StdEncoding.DecodeString(value)
	if e != nil || len(b) < s.box.NonceSize() {
		return "", errors.New("Encrypted configuration unavailable")
	}
	v, e := s.box.Open(nil, b[:s.box.NonceSize()], b[s.box.NonceSize():], []byte(aad))
	return string(v), e
}
func approvedProxy(host string) bool {
	for _, v := range strings.Split(os.Getenv("ALLOWED_PROXY_HOSTS"), ",") {
		if strings.EqualFold(strings.TrimSpace(v), host) && host != "" {
			return true
		}
	}
	return false
}
func (s *Store) proxyConfig(id string) (Object, string, error) {
	key := "proxy:" + id
	v, e := s.config(key, Object{"version": 1, "enabled": false, "host": "", "port": "", "protocol": "", "username": "", "passwordConfigured": false})
	if e != nil {
		return nil, "", e
	}
	if !boolv(v, "enabled") {
		return v, "", nil
	}
	host, port, protocol := str(v, "host"), str(v, "port"), str(v, "protocol")
	if !approvedProxy(host) {
		return nil, "", errors.New("Configured proxy is not on operator allowlist")
	}
	u := url.URL{Scheme: protocol, Host: net.JoinHostPort(host, port)}
	if user := str(v, "username"); user != "" {
		pass := ""
		if cipher := str(v, "passwordCipher"); cipher != "" {
			pass, e = s.openValue(key, cipher)
			if e != nil {
				return nil, "", e
			}
		}
		u.User = url.UserPassword(user, pass)
	}
	delete(v, "passwordCipher")
	return v, u.String(), nil
}
func (s *Server) proxyAction(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if r.Method == "GET" {
		v, _, e := s.store.proxyConfig(i.ID)
		if e != nil {
			writeError(w, e)
			return
		}
		delete(v, "passwordCipher")
		v["password"] = ""
		write(w, 200, v)
		return
	}
	// Only global operator may change the transport destination.
	if !s.managerAdmin(w, r) {
		return
	}
	var b Object
	if e = decode(w, r, &b); e != nil {
		writeError(w, e)
		return
	}
	enabled, ok := b["enabled"].(bool)
	if !ok {
		writeError(w, bad("enabled is required"))
		return
	}
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	key := "proxy:" + i.ID
	old, e := s.store.config(key, Object{"version": 1})
	if e != nil {
		writeError(w, e)
		return
	}
	v := Object{"enabled": false, "host": "", "port": "", "protocol": "", "username": "", "passwordConfigured": false}
	addr := ""
	if enabled {
		host, protocol, user := strings.ToLower(str(b, "host")), strings.ToLower(str(b, "protocol")), str(b, "username")
		port := str(b, "port")
		if port == "" && intv(b, "port") > 0 {
			port = strconv.Itoa(intv(b, "port"))
		}
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 || !approvedProxy(host) || strings.ContainsAny(host, "/\\@ \t\r\n") || protocol != "http" && protocol != "https" && protocol != "socks5" {
			writeError(w, bad("Proxy host/protocol must be approved by the operator"))
			return
		}
		pass, provided := b["password"].(string)
		if !provided && str(old, "host") == host && str(old, "username") == user && str(old, "port") == port {
			if v := str(old, "passwordCipher"); v != "" {
				pass, e = s.store.openValue(key, v)
				if e != nil {
					writeError(w, e)
					return
				}
			}
		}
		if len(pass) > 1024 || len(user) > 256 || pass != "" && user == "" {
			writeError(w, bad("Invalid proxy credentials"))
			return
		}
		cipher, e := s.store.seal(key, pass)
		if e != nil {
			writeError(w, e)
			return
		}
		v = Object{"enabled": true, "host": host, "port": port, "protocol": protocol, "username": user, "passwordConfigured": pass != "", "passwordCipher": cipher}
		u := url.URL{Scheme: protocol, Host: net.JoinHostPort(host, port)}
		if user != "" {
			u.User = url.UserPassword(user, pass)
		}
		addr = u.String()
	}
	if e = s.store.saveConfig(key, intv(old, "version"), v); e != nil {
		writeError(w, e)
		return
	}
	s.mu.Lock()
	instanceEngine := s.engines[i.ID]
	s.mu.Unlock()
	if wa, ok := instanceEngine.(*WA); ok {
		wa.SetPendingProxy(addr)
	}
	delete(v, "passwordCipher")
	v["password"] = ""
	v["restartRequired"] = true
	write(w, 201, v)
}
func (w *WA) SetPendingProxy(addr string) {
	w.op.Lock()
	defer w.op.Unlock()
	w.pendingProxy = addr
	w.proxyConfigured = true
}
func (w *WA) applyProxy() error {
	if !w.proxyConfigured {
		return nil
	}
	if err := w.client.SetProxyAddress(w.pendingProxy); err != nil {
		return err
	}
	w.catalogAppliedProxy = w.pendingProxy
	w.catalogAppliedProxyConfigured = true
	return nil
}
