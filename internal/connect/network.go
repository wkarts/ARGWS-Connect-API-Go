package connect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const maxMedia = 20 << 20

type Network struct {
	Client  *http.Client
	allowed map[string]bool
}

func NewNetwork(privateHosts []string) *Network {
	n := &Network{allowed: map[string]bool{}}
	for _, h := range privateHosts {
		if h = strings.TrimSpace(strings.ToLower(h)); h != "" {
			n.allowed[h] = true
		}
	}
	t := &http.Transport{Proxy: nil, MaxIdleConns: 20, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second}
	t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		h, p, e := net.SplitHostPort(address)
		if e != nil {
			return nil, e
		}
		ips, e := net.DefaultResolver.LookupIPAddr(ctx, h)
		if e != nil {
			return nil, e
		}
		if len(ips) == 0 {
			return nil, errors.New("unresolved host")
		}
		for _, ip := range ips {
			if !n.allowed[strings.ToLower(h)] && !publicIP(ip.IP) {
				return nil, errors.New("private or special network address blocked")
			}
		}
		d := net.Dialer{Timeout: 8 * time.Second}
		var last error
		for _, ip := range ips {
			c, e := d.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), p))
			if e == nil {
				return c, nil
			}
			last = e
		}
		return nil, last
	}
	n.Client = &http.Client{Timeout: 30 * time.Second, Transport: t, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 {
			return errors.New("too many redirects")
		}
		if e := validURL(r.URL.String()); e != nil {
			return e
		}
		if len(via) > 0 && via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
			return errors.New("HTTPS downgrade blocked")
		}
		if len(via) > 0 && r.URL.Host != via[0].URL.Host {
			return errors.New("redirect to different host blocked")
		}
		return nil
	}}
	return n
}
func publicIP(ip net.IP) bool {
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	a = a.Unmap()
	for _, raw := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32", "64:ff9b::/96", "64:ff9b:1::/48", "2002::/16"} {
		if netip.MustParsePrefix(raw).Contains(a) {
			return false
		}
	}
	return true
}
func validURL(raw string) error {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return bad("URL must be HTTP(S), without embedded credentials")
	}
	if len(raw) > 4000 {
		return bad("URL too long")
	}
	return nil
}
func (n *Network) Fetch(ctx context.Context, raw string) ([]byte, string, error) {
	if e := validURL(raw); e != nil {
		return nil, "", e
	}
	r, e := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if e != nil {
		return nil, "", e
	}
	resp, e := n.Client.Do(r)
	if e != nil {
		return nil, "", bad("media URL unavailable or not allowed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, "", bad("media server did not return HTTP 200")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, maxMedia+1))
	if e != nil || len(b) > maxMedia {
		return nil, "", bad("media exceeds 20 MiB or could not be read")
	}
	return b, resp.Header.Get("Content-Type"), nil
}
func (n *Network) Deliver(ctx context.Context, j Job) error {
	if e := validURL(j.URL); e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, "POST", j.URL, strings.NewReader(j.Payload))
	if e != nil {
		return e
	}
	req.Header.Set("Content-Type", "application/json")
	h := map[string]string{}
	if e = json.Unmarshal([]byte(j.Headers), &h); e != nil {
		return e
	}
	for k, v := range h {
		switch strings.ToLower(k) {
		case "host", "content-length", "connection", "transfer-encoding", "proxy-authorization":
			continue
		}
		req.Header.Set(k, v)
	}
	r, e := n.Client.Do(req)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 65536))
	if r.StatusCode < 200 || r.StatusCode > 299 {
		return fmt.Errorf("HTTP %d", r.StatusCode)
	}
	return nil
}
