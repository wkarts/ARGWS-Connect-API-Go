package findhub

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"
)

// MCS receiver uses an explicitly authorized device registration and its
// WebPush keys. No startup dialing, account discovery, device spoofing, or
// implicit tracking occurs here. Callers own enrollment and cancellation.
const mcsAddress = "mtalk.google.com:5228"

var errMCSConnection = errors.New("Find Hub push receiver not ready")

type mcsCallbacks struct {
	ready func()
	// Persist the processed notification outcome before the receiver acknowledges
	// it. Both paths must be scoped to the same authorized account.
	payload func(context.Context, []byte) error
	persist func(context.Context, []string) error
}
type mcsResult struct {
	frame mcsFrame
	err   error
}

func openAuthorizedMCS(ctx context.Context, credentials mcsCredentials, keys webPushKeys, callbacks mcsCallbacks) error {
	// Validate local inputs before any outgoing connection.
	if _, e := encodeMCSLogin(credentials); e != nil {
		return e
	}
	if callbacks.payload == nil || callbacks.persist == nil || len(keys.private) != 32 || len(keys.public) != 65 || len(keys.authSecret) != 16 {
		return errMCSConnection
	}
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: &tls.Config{ServerName: "mtalk.google.com", MinVersion: tls.VersionTLS12}}
	conn, e := dialer.DialContext(ctx, "tcp", mcsAddress)
	if e != nil {
		return errMCSConnection
	}
	return runAuthorizedMCS(ctx, conn, credentials, keys, callbacks)
}

func runAuthorizedMCS(ctx context.Context, conn net.Conn, credentials mcsCredentials, keys webPushKeys, callbacks mcsCallbacks) error {
	if conn == nil {
		return errMCSConnection
	}
	defer conn.Close()
	if callbacks.payload == nil || callbacks.persist == nil {
		return errMCSConnection
	}
	login, e := encodeMCSLogin(credentials)
	if e != nil {
		return e
	}
	// One writer in this event loop; reader never writes. Close unblocks
	// both on cancellation, preserving fragmented frame boundaries.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	write := func(tag byte, payload []byte, first bool) error {
		frame, e := encodeMCSFrame(tag, payload, first)
		if e != nil {
			return e
		}
		defer clear(frame)
		if e = conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); e != nil {
			return errMCSConnection
		}
		for len(frame) > 0 {
			n, err := conn.Write(frame)
			if err != nil || n <= 0 {
				return errMCSConnection
			}
			frame = frame[n:]
		}
		return nil
	}
	e = write(2, login, true)
	clear(login)
	if e != nil {
		return e
	}
	results := make(chan mcsResult, 1)
	go func() {
		reader := newMCSReader(conn)
		for {
			f, e := reader.next()
			select {
			case results <- mcsResult{f, e}:
			case <-ctx.Done():
				return
			}
			if e != nil {
				return
			}
		}
	}()
	loginDeadline := time.NewTimer(30 * time.Second)
	defer loginDeadline.Stop()
	heartbeat := time.NewTicker(5 * time.Second)
	defer heartbeat.Stop()
	lastReceived := time.Now()
	var heartbeatSent time.Time
	var lastStream uint64
	ready := false
	seen := map[string]bool{}
	ids := append([]string(nil), credentials.persistentIDs...)
	for _, id := range ids {
		seen[id] = true
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-loginDeadline.C:
			if !ready {
				return errMCSConnection
			}
		case <-heartbeat.C:
			if !ready {
				continue
			}
			if !heartbeatSent.IsZero() {
				if time.Since(heartbeatSent) >= 5*time.Second {
					return errMCSConnection
				}
				continue
			}
			if time.Since(lastReceived) >= 20*time.Second {
				if e = write(0, encodeMCSHeartbeatAck(lastStream), false); e != nil {
					return e
				}
				heartbeatSent = time.Now()
			}
		case result := <-results:
			if result.err != nil {
				if errors.Is(result.err, io.EOF) {
					return errMCSConnection
				}
				return errMCSConnection
			}
			f := result.frame
			lastStream++
			lastReceived = time.Now()
			heartbeatSent = time.Time{}
			switch f.tag {
			case 3:
				if ready || parseMCSLoginResponse(f.payload) != nil {
					return errMCSConnection
				}
				ready = true
				loginDeadline.Stop()
				if callbacks.ready != nil {
					callbacks.ready()
				}
			case 4:
				return errMCSConnection
			case 0:
				if e = write(1, encodeMCSHeartbeatAck(lastStream), false); e != nil {
					return e
				}
			case 1: // heartbeat acknowledgement
			case 8:
				if !ready {
					return errMCSConnection
				}
				notification, e := decodeMCSNotification(f.payload)
				if e != nil {
					return e
				}
				id := notification.persistentID
				if id != "" && seen[id] {
					ack, _ := encodeMCSSelectiveAck(id, lastStream)
					if e = write(7, ack, false); e != nil {
						return e
					}
					continue
				}
				if len(notification.encrypted) > 0 {
					pub, salt, e := webPushParams(notification.appData)
					if e != nil {
						return e
					}
					plain, e := decryptLegacyWebPush(keys, pub, salt, notification.encrypted)
					if e != nil {
						return e
					}
					var body struct {
						Data map[string]json.RawMessage `json:"data"`
					}
					e = json.Unmarshal(plain, &body)
					clear(plain)
					if e != nil {
						return errMCSConnection
					}
					if field, ok := body.Data["com.google.android.apps.adm.FCM_PAYLOAD"]; ok {
						var encoded string
						if json.Unmarshal(field, &encoded) != nil || encoded == "" || len(encoded) > maxMCSFrame {
							return errMCSConnection
						}
						data, e := base64.StdEncoding.Strict().DecodeString(encoded)
						if e != nil {
							return errMCSConnection
						}
						e = callbacks.payload(ctx, data)
						clear(data)
						if e != nil {
							return errMCSConnection
						}
					}
				}
				if id != "" {
					ids = append(ids, id)
					seen[id] = true
					if len(ids) > 512 {
						delete(seen, ids[0])
						ids = ids[1:]
					}
					if callbacks.persist(ctx, append([]string(nil), ids...)) != nil {
						return errMCSConnection
					}
					ack, _ := encodeMCSSelectiveAck(id, lastStream)
					if e = write(7, ack, false); e != nil {
						return e
					}
				}
			}
			clear(f.payload)
		}
	}
}
