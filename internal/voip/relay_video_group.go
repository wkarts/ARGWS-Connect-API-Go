package voip

import (
	"context"
	"net/netip"
	"sync"
	"time"
)

// RegisteredMediaRelay is the authenticated relay owner used by media. A
// video call may retain multiple provider-announced registered routes; audio
// preserves its single-route behavior.
type RegisteredMediaRelay interface {
	registeredMediaOwner()
	Relay
	Registration() RegistrationView
	WaitAuthenticatedRegistration(context.Context) error
	UpdateStreams(RelayStreams) error
}

// DialCallRegisteredRelay selects the transport policy without changing
// signaling, keying or registration authentication.
func DialCallRegisteredRelay(ctx context.Context, ack RelayAck, streams RelayStreams, video bool, report RelayAttemptReporter) (RegisteredMediaRelay, error) {
	if !video {
		r, e := DialBestRegisteredRelay(ctx, ack, streams, report)
		if e != nil {
			return nil, e
		}
		return r, nil
	}
	return dialVideoRegisteredRelays(ctx, ack, streams, report, DialRegisteredRelay)
}

type videoRelayGroup struct {
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	streams RelayStreams
	routes  []*RegisteredRelay
	done    chan struct{}
	ready   chan struct{}
	packets chan []byte
}

// For video, the Node reference does not cancel late registrations. It
// consumes receive traffic on all routes and broadcasts control. Keep the
// first verified route for outbound RTP (including audio); receive on all
// verified routes so an asymmetric relay cannot hide the second video leg.
// Feedback is protected ONCE in the media session and copied byte-for-byte
// across registered routes, never encrypted again under a reused index.
// Deduplicate the effective endpoint and its negotiated credential
// identity; distinct explicit FNA/SCTP modes or credential IDs remain valid
// separate candidates. Preserve the existing 3 SCTP / 2 FNA budget.
func usableVideoRelayIndices(ack RelayAck) []int {
	type candidateKey struct {
		address netip.AddrPort
		fna     bool
		auth    string
	}
	seen := map[candidateKey]bool{}
	var sctp, fna []int
	for i, c := range ack.Candidates {
		cfg, e := c.TransportConfig()
		if e != nil || !cfg.Address.Addr().Is4() {
			continue
		}
		auth := c.authTokenID
		if auth == "" {
			auth = cfg.AuthToken
		}
		k := candidateKey{cfg.Address, c.FNA, auth}
		if seen[k] {
			continue
		}
		seen[k] = true
		if c.FNA {
			if len(fna) < 2 {
				fna = append(fna, i)
			}
		} else if len(sctp) < 3 {
			sctp = append(sctp, i)
		}
	}
	return append(sctp, fna...)
}

func dialVideoRegisteredRelays(ctx context.Context, ack RelayAck, streams RelayStreams, report RelayAttemptReporter, dial relayDialFunc) (RegisteredMediaRelay, error) {
	indices := usableVideoRelayIndices(ack)
	if ctx == nil || ctx.Err() != nil || len(indices) == 0 {
		return nil, ErrRelayUnavailable
	}
	checked, err := checkedStreams(streams)
	if err != nil {
		return nil, err
	}
	job, cancel := context.WithCancel(ctx)
	g := &videoRelayGroup{ctx: job, cancel: cancel, streams: checked, done: make(chan struct{}), ready: make(chan struct{}), packets: make(chan []byte, 128)}
	result := make(chan relayAttemptResult, len(indices))
	var attempts sync.WaitGroup
	for _, index := range indices {
		attempts.Add(1)
		owned := ack.Clone()
		go func(index int, owned RelayAck) {
			defer attempts.Done()
			defer owned.ClearSecrets()
			candidate := owned.Candidates[index]
			mode := "sctp"
			if candidate.FNA {
				mode = "udp-fna"
			}
			relay, e := dial(job, candidate, owned, checked)
			if report != nil {
				report(mode, "dial", e)
			}
			if e == nil && relay != nil {
				wait, stop := context.WithTimeout(job, 8*time.Second)
				e = relay.WaitAuthenticatedRegistration(wait)
				stop()
				if report != nil {
					report(mode, "registration", e)
				}
			} else if e == nil {
				e = ErrRelayUnavailable
			}
			if e != nil || job.Err() != nil {
				if relay != nil {
					_ = relay.Close()
				}
				if e == nil {
					e = job.Err()
				}
				relay = nil
			}
			result <- relayAttemptResult{index: index, relay: relay, err: e}
		}(index, owned)
	}
	go func() {
		attempts.Wait()
		close(result)
	}()
	go g.collect(result)
	select {
	case <-g.ready:
		return g, nil
	case <-g.done:
		return nil, ErrRelayUnavailable
	case <-ctx.Done():
		_ = g.Close()
		return nil, ctx.Err()
	}
}

func (g *videoRelayGroup) collect(results <-chan relayAttemptResult) {
	defer close(g.done)
	defer close(g.packets)
	defer g.cancel()
	closed := make(chan *RegisteredRelay, 5)
	var readers sync.WaitGroup
	remaining := results
	active := 0
	ready := false
	defer func() {
		g.cancel()
		// Cancel contexts before joining all candidate goroutines and readers.
		if remaining != nil {
			for v := range remaining {
				if v.relay != nil {
					_ = v.relay.Close()
				}
			}
		}
		g.mu.Lock()
		routes := append([]*RegisteredRelay(nil), g.routes...)
		g.routes = nil
		g.mu.Unlock()
		for _, route := range routes {
			_ = route.Close()
		}
		readers.Wait()
	}()
	for {
		if remaining == nil && active == 0 {
			return
		}
		select {
		case <-g.ctx.Done():
			return
		case v, ok := <-remaining:
			if !ok {
				remaining = nil
				continue
			}
			if v.err != nil || v.relay == nil {
				continue
			}
			// Latest subscriptions may have changed while this route dialed.
			g.mu.Lock()
			_ = v.relay.UpdateStreams(g.streams)
			g.routes = append(g.routes, v.relay)
			g.mu.Unlock()
			active++
			if !ready {
				ready = true
				close(g.ready)
			}
			readers.Add(1)
			go func(r *RegisteredRelay) {
				defer readers.Done()
				defer func() {
					select {
					case closed <- r:
					case <-g.ctx.Done():
					}
				}()
				for {
					select {
					case <-g.ctx.Done():
						return
					case <-r.Done():
						return
					case packet, ok := <-r.Packets():
						if !ok {
							return
						}
						// A single SRTP context processes all merged frames. Duplicate
						// sequence indices from two paths cannot bypass its replay window.
						select {
						case g.packets <- packet:
						default:
						}
					}
				}
			}(v.relay)
		case r := <-closed:
			active--
			g.mu.Lock()
			for i, item := range g.routes {
				if item == r {
					g.routes = append(g.routes[:i], g.routes[i+1:]...)
					break
				}
			}
			g.mu.Unlock()
		}
	}
}
func (g *videoRelayGroup) liveRoutes() []*RegisteredRelay {
	g.mu.Lock()
	defer g.mu.Unlock()
	var routes []*RegisteredRelay
	for _, r := range g.routes {
		select {
		case <-r.Done():
		default:
			routes = append(routes, r)
		}
	}
	return routes
}
func (g *videoRelayGroup) Send(p []byte) error {
	routes := g.liveRoutes()
	if len(routes) == 0 {
		return ErrRelayClosed
	}
	if len(p) < 2 {
		return ErrPacket
	}
	// RTP goes only on the first still-live registered route. SRTCP feedback
	// and sender reports reach remote endpoints on every registered route.
	if p[1] < 192 || p[1] > 223 {
		return routes[0].Send(p)
	}
	var first error
	sent := false
	for _, r := range routes {
		if e := r.Send(p); e == nil {
			sent = true
		} else if first == nil {
			first = e
		}
	}
	if sent {
		return nil
	}
	return first
}
func (g *videoRelayGroup) Registration() RegistrationView {
	routes := g.liveRoutes()
	if len(routes) == 0 {
		return RegistrationView{}
	}
	return routes[0].Registration()
}
func (g *videoRelayGroup) WaitAuthenticatedRegistration(ctx context.Context) error {
	if ctx == nil {
		return ErrRelayClosed
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-g.done:
		return ErrRelayClosed
	case <-g.ready:
	}
	if !g.Registration().Authenticated {
		return ErrRelayClosed
	}
	return nil
}
func (g *videoRelayGroup) UpdateStreams(s RelayStreams) error {
	checked, e := checkedStreams(s)
	if e != nil {
		return e
	}
	g.mu.Lock()
	g.streams = checked
	routes := append([]*RegisteredRelay(nil), g.routes...)
	g.mu.Unlock()
	if len(routes) == 0 {
		return ErrRelayClosed
	}
	var first error
	updated := false
	for _, r := range routes {
		if e := r.UpdateStreams(checked); e == nil {
			updated = true
		} else if first == nil {
			first = e
		}
	}
	if updated {
		return nil
	}
	return first
}
func (g *videoRelayGroup) Packets() <-chan []byte { return g.packets }
func (g *videoRelayGroup) Done() <-chan struct{}  { return g.done }
func (g *videoRelayGroup) Close() error           { g.cancel(); <-g.done; return nil }

func (g *videoRelayGroup) RegisteredRouteCount() uint64 { return uint64(len(g.liveRoutes())) }

// Seal the owner interface: media can only start on our authenticated registration implementations.
func (*registeredRelay) registeredMediaOwner() {}
func (*videoRelayGroup) registeredMediaOwner() {}
