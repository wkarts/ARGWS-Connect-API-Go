package connect

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

func rabbitMediaEnabled() bool {
	return externalEnabled("rabbitmq") && strings.EqualFold(os.Getenv("RABBITMQ_MEDIA_ENABLED"), "true")
}

func dialRabbitBounded(ctx context.Context, uri string) (*amqp.Connection, error) {
	return amqp.DialConfig(uri, amqp.Config{Heartbeat: 30 * time.Second, Dial: func(network, address string) (net.Conn, error) {
		conn, e := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, address)
		if e != nil {
			return nil, e
		}
		// Bound TLS/AMQP handshake; amqp091 clears this handshake deadline.
		if e = conn.SetDeadline(time.Now().Add(8 * time.Second)); e != nil {
			_ = conn.Close()
			return nil, e
		}
		return conn, nil
	}})
}

// Notifications carry no message ID, phone, credentials, or media bytes.
// PostgreSQL/SQL media_jobs is the durable authoritative work queue; a lost,
// duplicated, stale, or malicious Rabbit notification only wakes an SQL poll.
type mediaRabbitWake struct {
	queue  string
	notify chan struct{}
	wake   chan struct{}
}

func newMediaRabbitWake(deployment string) *mediaRabbitWake {
	return &mediaRabbitWake{queue: "connect-api-go.media.wake.v1." + digest(deployment)[:32], notify: make(chan struct{}, 1), wake: make(chan struct{}, 1)}
}
func notifyWake(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
func (b *mediaRabbitWake) run(ctx context.Context, uri string) {
	for ctx.Err() == nil {
		if b.connect(ctx, uri) == nil && ctx.Err() != nil {
			return
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
func (b *mediaRabbitWake) connect(ctx context.Context, uri string) error {
	if uri == "" {
		return errors.New("media RabbitMQ URI missing")
	}
	conn, e := dialRabbitBounded(ctx, uri)
	if e != nil {
		return e
	}
	defer conn.CloseDeadline(time.Now().Add(time.Second))
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.CloseDeadline(time.Now().Add(time.Second))
		case <-stop:
		}
	}()
	pub, e := conn.Channel()
	if e != nil {
		return e
	}
	defer pub.Close()
	sub, e := conn.Channel()
	if e != nil {
		return e
	}
	defer sub.Close()
	_, e = sub.QueueDeclare(b.queue, true, false, false, false, amqp.Table{"x-message-ttl": int32(30000), "x-max-length": int32(1)})
	if e != nil {
		return e
	}
	if e = sub.Qos(1, 0, false); e != nil {
		return e
	}
	deliveries, e := sub.Consume(b.queue, "", false, false, false, false, nil)
	if e != nil {
		return e
	}
	if e = pub.Confirm(false); e != nil {
		return e
	}
	confirms := pub.NotifyPublish(make(chan amqp.Confirmation, 1))
	returned := pub.NotifyReturn(make(chan amqp.Return, 1))
	closed := conn.NotifyClose(make(chan *amqp.Error, 1))
	// Recover any pending SQL work immediately on broker reconnection.
	notifyWake(b.wake)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-closed:
			return errors.New("media RabbitMQ connection closed")
		case d, ok := <-deliveries:
			if !ok {
				return errors.New("media wake consumer closed")
			}
			// Ack only after the wake signal is offered. Even a full local
			// wake channel is safe: one pending poll examines the durable DB.
			notifyWake(b.wake)
			if e = d.Ack(false); e != nil {
				return e
			}
		case <-b.notify:
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			e = pub.PublishWithContext(pctx, "", b.queue, true, false, amqp.Publishing{ContentType: "application/json", DeliveryMode: amqp.Persistent, Body: []byte("{\"wake\":1}")})
			if e == nil {
				select {
				case <-pctx.Done():
					e = pctx.Err()
				case <-returned:
					e = errors.New("media wake unroutable")
				case a, ok := <-confirms:
					if !ok || !a.Ack {
						e = errors.New("media wake confirmation failed")
					}
					if e == nil {
						select {
						case <-returned:
							e = errors.New("media wake unroutable")
						default:
						}
					}
				}
			}
			cancel()
			if e != nil {
				return e
			} // fallback SQL ticker remains active
		}
	}
}
