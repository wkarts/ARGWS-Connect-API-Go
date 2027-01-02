package connect

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPairingSocketOutlivesHTTPRequest(t *testing.T) {
	request, cancelRequest := context.WithCancel(context.Background())
	lifetime, stopService := context.WithCancel(context.Background())
	var socket context.Context
	stop, e := connectWithSessionContext(request, lifetime, func(ctx context.Context) error {
		socket = ctx
		return nil
	})
	if e != nil || socket == nil || stop == nil {
		t.Fatal("handshake", e)
	}
	defer stop()
	cancelRequest() // HTTP handler wrote QR and returned
	select {
	case <-socket.Done():
		t.Fatal("HTTP request closed the WhatsApp connection")
	case <-time.After(20 * time.Millisecond):
	}
	stopService()
	select {
	case <-socket.Done():
	case <-time.After(time.Second):
		t.Fatal("service stop did not close socket context")
	}
}

func TestPairingHandshakeCancelsOnRequestTimeout(t *testing.T) {
	request, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	lifetime, stop := context.WithCancel(context.Background())
	defer stop()
	cancelSession, e := connectWithSessionContext(request, lifetime, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if cancelSession != nil || !errors.Is(e, context.Canceled) && !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal("handshake not canceled", e)
	}
}

func TestPairingSnapshotExpiresAndNeverRestarts(t *testing.T) {
	w := &WA{state: "connecting", qr: QR{Code: "synthetic", Base64: "data:image/png;base64,fixture", Count: 2}, qrUntil: time.Now().Add(time.Minute)}
	r := state(Instance{Name: "fixture"}, w)
	q, valid := r["qrcode"].(QR)
	if !valid || q.Count != 2 || q.Code != "synthetic" {
		t.Fatal("missing current read-only QR")
	}
	w.qrUntil = time.Now().Add(-time.Second)
	if _, ok := state(Instance{Name: "fixture"}, w)["qrcode"]; ok {
		t.Fatal("expired QR returned")
	}
	w.connectionReason = "pairing-failed"
	if state(Instance{Name: "fixture"}, w)["reason"] != "pairing-failed" {
		t.Fatal("missing sanitized reason")
	}
	w.closed = true
	if _, ok := state(Instance{Name: "fixture"}, w)["qrcode"]; ok {
		t.Fatal("closed QR leaked")
	}
}
