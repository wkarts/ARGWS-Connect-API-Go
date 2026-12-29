package connect

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	amqp "github.com/rabbitmq/amqp091-go"
)

// ProbeConfiguredResources is called by the explicitly requested local
// administrative probe, in a separate process with a validated configuration.
// It does not open the application database, restore sessions, create buckets
// or queues, upload files or publish messages. Do not log provider errors that
// can include URI credentials.
func ProbeConfiguredResources(ctx context.Context) error {
	if e := probeDatabase(ctx); e != nil {
		return e
	}
	if s3Enabled() {
		server := &Server{network: NewNetwork(strings.Split(os.Getenv("ALLOWED_PRIVATE_HOSTS"), ","))}
		client, bucket, err := server.s3Client(false)
		if err != nil {
			return errors.New("S3 configuration invalid")
		}
		probe, cancel := context.WithTimeout(ctx, 10*time.Second)
		_, err = client.HeadBucket(probe, &s3.HeadBucketInput{Bucket: aws.String(bucket)})
		cancel()
		if err != nil {
			return errors.New("S3 bucket access could not be verified")
		}
	}
	if strings.EqualFold(os.Getenv("RABBITMQ_ENABLED"), "true") {
		uri := os.Getenv("RABBITMQ_URI")
		if !strings.HasPrefix(uri, "amqp://") && !strings.HasPrefix(uri, "amqps://") {
			return errors.New("RabbitMQ URI invalid")
		}
		probe, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var raw net.Conn
		var stop func() bool
		defer func() {
			if stop != nil {
				stop()
			}
			if raw != nil {
				raw.Close()
			}
		}()
		client, err := amqp.DialConfig(uri, amqp.Config{Dial: func(network, address string) (net.Conn, error) {
			c, e := (&net.Dialer{}).DialContext(probe, network, address)
			if e != nil {
				return nil, e
			}
			raw = c
			stop = context.AfterFunc(probe, func() { c.Close() })
			deadline, _ := probe.Deadline()
			if e = c.SetDeadline(deadline); e != nil {
				c.Close()
				return nil, e
			}
			return c, nil
		}})
		if err != nil {
			return errors.New("RabbitMQ authentication or connection failed")
		}
		defer client.CloseDeadline(time.Now().Add(time.Second))
		ch, err := client.Channel()
		if err != nil {
			return errors.New("RabbitMQ channel access failed")
		}
		if err = ch.Close(); err != nil {
			return errors.New("RabbitMQ channel could not close")
		}
	}
	return nil
}
