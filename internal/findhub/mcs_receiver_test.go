package findhub

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestAuthorizedMCSLoginAndAckOrdering(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	a, b := net.Pipe()
	defer b.Close()
	ready := make(chan struct{}, 1)
	persist := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- runAuthorizedMCS(ctx, a, mcsCredentials{androidID: "42", securityToken: "123"}, webPushKeys{}, mcsCallbacks{
			ready: func() { ready <- struct{}{} }, payload: func(context.Context, []byte) error { return errors.New("unexpected data") },
			persist: func(_ context.Context, ids []string) error { persist <- ids[len(ids)-1]; return nil },
		})
	}()
	r := newMCSReader(b)
	f, e := r.next()
	if e != nil || f.tag != 2 {
		t.Fatal("expected native login")
	}
	_ = b.SetDeadline(time.Now().Add(time.Second))
	write := func(tag byte, body []byte, first bool) {
		frame, _ := encodeMCSFrame(tag, body, first)
		if _, e := b.Write(frame); e != nil {
			t.Fatal(e)
		}
	}
	write(3, protoString(nil, 1, "fixture-login"), true)
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("not ready")
	}
	write(0, nil, false)
	if f, e = r.next(); e != nil || f.tag != 1 {
		t.Fatal("heartbeat not acknowledged")
	}
	write(8, protoString(nil, 9, "fixture-id"), false)
	if f, e = r.next(); e != nil || f.tag != 7 {
		t.Fatal("notification not acknowledged")
	}
	select {
	case id := <-persist:
		if id != "fixture-id" {
			t.Fatal("wrong ID")
		}
	default:
		t.Fatal("ack occurred before persistence")
	}
	// Repeated provider ID gets acknowledged without applying or persisting again.
	write(8, protoString(nil, 9, "fixture-id"), false)
	if f, e = r.next(); e != nil || f.tag != 7 {
		t.Fatal("duplicate not acknowledged")
	}
	select {
	case <-persist:
		t.Fatal("duplicate persisted")
	default:
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("receiver did not cancel")
	}
}
