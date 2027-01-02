package voip

import (
	"context"
	"time"
)

type RelayAttemptReporter func(mode, phase string, err error)
type relayAttemptResult struct {
	index int
	relay *RegisteredRelay
	err   error
}

func usableRelayIndices(ack RelayAck) []int {
	// The reference opens the authenticated candidate set concurrently. Keep a
	// bounded selection for desktop/server concurrency, preserving offered order
	// and reserving capacity for explicit FNA instead of excluding it.
	var sctp, fna []int
	for i, c := range ack.Candidates {
		if !c.Address.Addr().Is4() {
			continue
		}
		if _, e := c.TransportConfig(); e != nil {
			continue
		}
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

type relayDialFunc func(context.Context, RelayCandidate, RelayAck, RelayStreams) (*RegisteredRelay, error)

// DialBestRegisteredRelay races only authenticated provider-announced
// transports of the same call. No offer retry, no arbitrary or unverified
// endpoints. The first verified registration wins; other sockets are closed.
func DialBestRegisteredRelay(ctx context.Context, ack RelayAck, streams RelayStreams, report RelayAttemptReporter) (*RegisteredRelay, error) {
	return dialBestRegisteredRelay(ctx, ack, streams, report, DialRegisteredRelay)
}
func dialBestRegisteredRelay(ctx context.Context, ack RelayAck, streams RelayStreams, report RelayAttemptReporter, dial relayDialFunc) (*RegisteredRelay, error) {
	indices := usableRelayIndices(ack)
	if ctx == nil || ctx.Err() != nil || len(indices) == 0 {
		return nil, ErrRelayUnavailable
	}
	result := make(chan relayAttemptResult, len(indices))
	cancels := make([]context.CancelFunc, len(indices))
	for i, index := range indices {
		child, cancel := context.WithCancel(ctx)
		cancels[i] = cancel
		owned := ack.Clone()
		go func() {
			defer owned.ClearSecrets()
			c := owned.Candidates[index]
			mode := "sctp"
			if c.FNA {
				mode = "udp-fna"
			}
			relay, e := dial(child, c, owned, streams)
			if report != nil {
				report(mode, "dial", e)
			}
			if e == nil && relay != nil {
				wait, stop := context.WithTimeout(child, 8*time.Second)
				e = relay.WaitAuthenticatedRegistration(wait)
				stop()
				if report != nil {
					report(mode, "registration", e)
				}
			} else if e == nil {
				e = ErrRelayUnavailable
			}
			if e != nil {
				if relay != nil {
					_ = relay.Close()
				}
				cancel()
				result <- relayAttemptResult{index: i, err: e}
				return
			}
			if child.Err() != nil {
				_ = relay.Close()
				result <- relayAttemptResult{index: i, err: child.Err()}
				return
			}
			result <- relayAttemptResult{index: i, relay: relay}
		}()
	}
	stopExcept := func(winner int) {
		for i, c := range cancels {
			if i != winner {
				c()
			}
		}
	}
	var last error
	for range indices {
		select {
		case <-ctx.Done():
			stopExcept(-1)
			return nil, ctx.Err()
		case v := <-result:
			if v.err == nil && v.relay != nil {
				stopExcept(v.index)
				return v.relay, nil
			}
			last = v.err
		}
	}
	stopExcept(-1)
	if last == nil {
		last = ErrRelayUnavailable
	}
	return nil, last
}
