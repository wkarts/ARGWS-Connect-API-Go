package connect

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"

	"strconv"
	"strings"
	"time"
)

type EventRuntime struct {
	s      *Server
	rabbit *amqp.Connection
}

func newEvents(s *Server) *EventRuntime { return &EventRuntime{s: s} }
func externalEnabled(p string) bool {
	if p == "websocket" {
		return nativeDefaultEnabled("WEBSOCKET_ENABLED")
	}
	return strings.EqualFold(os.Getenv(strings.ToUpper(p)+"_ENABLED"), "true")
}
func (s *Server) eventConfig(instance, p string) (Object, error) {
	var cipher string
	e := s.store.db.QueryRow("SELECT cipher FROM external_event_config WHERE instance_id=? AND provider=?", instance, p).Scan(&cipher)
	if errors.Is(e, sql.ErrNoRows) {
		return Object{"enabled": p == "websocket" && externalEnabled("websocket")}, nil
	}
	if e != nil {
		return nil, e
	}
	return s.bots.decrypt("event:"+instance+":"+p, cipher)
}

var safeCluster = regexp.MustCompile(`^[a-z0-9-]{1,24}$`)
var safeQueuePart = regexp.MustCompile(`^[A-Za-z0-9_-]{1,55}$`)

func (s *Server) externalEventAction(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if i.Integration != "WHATSAPP-WHATSMEOW" {
		writeError(w, &ResponseError{409, "Local WhatsApp event source required"})
		return
	}
	p := strings.Split(r.URL.Path, "/")[1]
	v, e := s.eventConfig(i.ID, p)
	if e != nil {
		writeError(w, e)
		return
	}
	if r.Method == "POST" {
		var body Object
		if e = decode(w, r, &body); e != nil {
			writeError(w, e)
			return
		}
		in := asObject(body[p])
		if in == nil {
			writeError(w, bad("Event integration object required"))
			return
		}
		enabled, ok := in["enabled"].(bool)
		if !ok {
			writeError(w, bad("enabled required"))
			return
		}
		if enabled && !externalEnabled(p) {
			writeError(w, &ResponseError{409, "External event provider disabled by operator"})
			return
		}
		events := list(in, "events")
		if len(events) > 100 {
			writeError(w, bad("Too many events"))
			return
		}
		for _, ev := range events {
			if !regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`).MatchString(ev) {
				writeError(w, bad("Invalid event"))
				return
			}
		}
		v["enabled"] = enabled
		v["events"] = events
		if p == "pusher" {
			for _, k := range []string{"appId", "key", "secret", "cluster", "channel"} {
				if x := str(in, k); x != "" {
					v[k] = x
				}
			}
			v["useTLS"] = true
			if str(v, "channel") == "" {
				v["channel"] = "private-" + i.Name
			}
			if enabled && (str(v, "appId") == "" || str(v, "key") == "" || str(v, "secret") == "" || !safeCluster.MatchString(str(v, "cluster")) || !strings.HasPrefix(str(v, "channel"), "private-") || len(str(v, "channel")) > 164) {
				writeError(w, bad("Pusher app credentials and private channel required"))
				return
			}
		}
		if enabled && p == "rabbitmq" && os.Getenv("RABBITMQ_URI") == "" {
			writeError(w, bad("External RabbitMQ URI required"))
			return
		}
		if enabled && p == "sqs" && (os.Getenv("SQS_ACCESS_KEY_ID") == "" || os.Getenv("SQS_SECRET_ACCESS_KEY") == "" || os.Getenv("SQS_REGION") == "" || os.Getenv("SQS_ACCOUNT_ID") == "" || !safeQueuePart.MatchString(i.Name)) {
			writeError(w, bad("External SQS credentials and compatible instance name required"))
			return
		}
		cipher, e := s.bots.encrypt("event:"+i.ID+":"+p, v)
		if e != nil {
			writeError(w, e)
			return
		}
		_, e = s.store.db.Exec("INSERT INTO external_event_config(instance_id,provider,cipher) VALUES(?,?,?) ON CONFLICT(instance_id,provider) DO UPDATE SET cipher=excluded.cipher", i.ID, p, cipher)
		if e != nil {
			writeError(w, e)
			return
		}
		out := botMerge(v, Object{"secretConfigured": str(v, "secret") != ""})
		delete(out, "secret")
		write(w, 201, out)
		return
	}
	out := botMerge(v, Object{"secretConfigured": str(v, "secret") != ""})
	delete(out, "secret")
	write(w, 200, out)
}
func eventFingerprint(cfg Object) string { v, _ := json.Marshal(cfg); return digest(string(v)) }
func (e *EventRuntime) enqueue(i Instance, event Event) {
	// Authentication material is never delivered to external messaging services.
	if event.Name == "qrcode.updated" || strings.Contains(strings.ToLower(event.Name), "auth") {
		return
	}
	key := strings.ToUpper(strings.NewReplacer(".", "_", "-", "_").Replace(event.Name))
	raw, x := json.Marshal(Object{"event": event.Name, "instance": i.Name, "data": event.Data, "date_time": nowISO(), "server_url": e.s.serverURL, "sender": event.OwnerJID})
	if x != nil || len(raw) > 256<<10 {
		return
	}
	for _, p := range []string{"pusher", "rabbitmq", "sqs"} {
		if !externalEnabled(p) {
			continue
		}
		cfg, x := e.s.eventConfig(i.ID, p)
		if x != nil || !boolv(cfg, "enabled") {
			continue
		}
		eligible := len(list(cfg, "events")) == 0
		for _, ev := range list(cfg, "events") {
			if strings.EqualFold(key, ev) || strings.EqualFold(event.Name, ev) {
				eligible = true
			}
		}
		if !eligible {
			continue
		}
		if p == "pusher" && len(raw) > 10240 {
			continue
		}
		_, _ = e.s.store.db.Exec("INSERT INTO external_events(id,instance_id,provider,event_name,payload,fingerprint,status,attempts,next_at) SELECT ?,?,?,?,?,?,'queued',0,? WHERE (SELECT count(*) FROM external_events WHERE status='queued')<5000", uuid.NewString(), i.ID, p, event.Name, string(raw), eventFingerprint(cfg), time.Now().Unix())
	}
}
func pusherRequest(now time.Time, cfg Object, event, payload string) (string, []byte, error) {
	app, key, secret, cluster, channel := str(cfg, "appId"), str(cfg, "key"), str(cfg, "secret"), str(cfg, "cluster"), str(cfg, "channel")
	if !safeCluster.MatchString(cluster) || app == "" || key == "" || secret == "" || !strings.HasPrefix(channel, "private-") {
		return "", nil, bad("Invalid Pusher credentials")
	}
	body, _ := json.Marshal(Object{"name": strings.ToLower(strings.ReplaceAll(event, "_", ".")), "channel": channel, "data": payload})
	if len(body) > 10240 {
		return "", nil, bad("Pusher event exceeds limit")
	}
	path := "/apps/" + url.PathEscape(app) + "/events"
	sum := md5.Sum(body)
	// Pusher HTTP API signature: method, path, sorted query, HMAC-SHA256.
	q := url.Values{"auth_key": {key}, "auth_timestamp": {strconv.FormatInt(now.Unix(), 10)}, "auth_version": {"1.0"}, "body_md5": {hex.EncodeToString(sum[:])}}
	canonical := q.Encode()
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("POST\n" + path + "\n" + canonical))
	q.Set("auth_signature", hex.EncodeToString(mac.Sum(nil)))
	return "https://api-" + cluster + ".pusher.com" + path + "?" + q.Encode(), body, nil
}
func (e *EventRuntime) pusher(ctx context.Context, cfg Object, event, payload string) error {
	endpoint, body, x := pusherRequest(time.Now(), cfg, event, payload)
	if x != nil {
		return x
	}
	r, x := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if x != nil {
		return x
	}
	r.Header.Set("Content-Type", "application/json")
	client := *e.s.network.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("redirect blocked") }
	resp, x := client.Do(r)
	if x != nil {
		return x
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 65536))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("Pusher rejected event")
	}
	return nil
}
func (e *EventRuntime) rabbitPublish(ctx context.Context, instance, event, payload, id string) error {
	uri := os.Getenv("RABBITMQ_URI")
	if uri == "" {
		return errors.New("RabbitMQ external URI missing")
	}
	if e.rabbit == nil || e.rabbit.IsClosed() {
		c, x := amqp.DialConfig(uri, amqp.Config{Heartbeat: 30 * time.Second, Dial: func(network, address string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 8 * time.Second}).DialContext(ctx, network, address)
		}})
		if x != nil {
			return x
		}
		e.rabbit = c
	}
	conn := e.rabbit
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.CloseDeadline(time.Now().Add(time.Second))
		case <-done:
		}
	}()
	channel, x := conn.Channel()
	if x != nil {
		return x
	}
	defer channel.Close()
	exchange := instance
	eventName := strings.ToLower(strings.ReplaceAll(event, "_", "."))
	queue := instance + "." + eventName
	if strings.EqualFold(os.Getenv("RABBITMQ_AUTO_DECLARE"), "true") {
		if x = channel.ExchangeDeclare(exchange, "topic", true, false, false, false, nil); x != nil {
			return x
		}
		if _, x = channel.QueueDeclare(queue, true, false, false, false, nil); x != nil {
			return x
		}
		if x = channel.QueueBind(queue, eventName, exchange, false, nil); x != nil {
			return x
		}
	}
	if x = channel.Confirm(false); x != nil {
		return x
	}
	confirms := channel.NotifyPublish(make(chan amqp.Confirmation, 1))
	returns := channel.NotifyReturn(make(chan amqp.Return, 1))
	if x = channel.PublishWithContext(ctx, exchange, eventName, true, false, amqp.Publishing{ContentType: "application/json", DeliveryMode: amqp.Persistent, MessageId: id, Body: []byte(payload)}); x != nil {
		return x
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-returns:
		return errors.New("RabbitMQ event unroutable")
	case c, ok := <-confirms:
		if !ok || !c.Ack {
			return errors.New("RabbitMQ event not confirmed")
		}
		select {
		case <-returns:
			return errors.New("RabbitMQ event unroutable")
		default:
			return nil
		}
	}
}
func (e *EventRuntime) sqsPublish(ctx context.Context, instance, event, payload, id string) error {
	region, account := os.Getenv("SQS_REGION"), os.Getenv("SQS_ACCOUNT_ID")
	if !safeCluster.MatchString(region) || !regexp.MustCompile(`^[0-9]{12}$`).MatchString(account) {
		return errors.New("Invalid SQS account/region")
	}
	queue := instance + "_" + strings.ToLower(strings.NewReplacer(".", "_", "-", "_").Replace(event)) + ".fifo"
	if len(queue) > 80 {
		return errors.New("SQS queue name too long")
	}
	endpoint := "https://sqs." + region + ".amazonaws.com"
	options := sqs.Options{Region: region, Credentials: credentials.NewStaticCredentialsProvider(os.Getenv("SQS_ACCESS_KEY_ID"), os.Getenv("SQS_SECRET_ACCESS_KEY"), os.Getenv("SQS_SESSION_TOKEN")), HTTPClient: e.s.network.Client, RetryMaxAttempts: 1}
	if custom := strings.TrimRight(os.Getenv("SQS_ENDPOINT"), "/"); custom != "" {
		if validURL(custom) != nil {
			return errors.New("Invalid SQS endpoint")
		}
		endpoint = custom
		options.BaseEndpoint = &endpoint
	}
	client := sqs.New(options)
	queueURL := endpoint + "/" + account + "/" + queue
	var v Object
	if json.Unmarshal([]byte(payload), &v) != nil {
		return errors.New("Invalid SQS payload")
	}
	v["dataType"] = "json"
	raw, _ := json.Marshal(v)
	if len(raw) > 256<<10 {
		return errors.New("SQS event too large")
	}
	_, x := client.SendMessage(ctx, &sqs.SendMessageInput{QueueUrl: aws.String(queueURL), MessageBody: aws.String(string(raw)), MessageGroupId: aws.String("connect"), MessageDeduplicationId: aws.String(id)})
	return x
}
func (e *EventRuntime) worker() {
	defer e.s.wg.Done()
	defer func() {
		if e.rabbit != nil {
			_ = e.rabbit.Close()
		}
	}()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	// queued rows survive restart; ambiguous network failure may duplicate externally; stable event id supports dedupe.
	for {
		select {
		case <-e.s.ctx.Done():
			return
		case <-tick.C:
			var id, instance, provider, event, payload, fingerprint string
			var attempts int
			if e.s.store.db.QueryRow("SELECT id,instance_id,provider,event_name,payload,fingerprint,attempts FROM external_events WHERE status='queued' AND next_at<=? ORDER BY next_at,id LIMIT 1", time.Now().Unix()).Scan(&id, &instance, &provider, &event, &payload, &fingerprint, &attempts) != nil {
				continue
			}
			cfg, x := e.s.eventConfig(instance, provider)
			status := "skipped"
			if x == nil && externalEnabled(provider) && boolv(cfg, "enabled") && eventFingerprint(cfg) == fingerprint {
				var name string
				x = e.s.store.db.QueryRow("SELECT name FROM instances WHERE id=?", instance).Scan(&name)
				if x == nil {
					ctx, cancel := context.WithTimeout(e.s.ctx, 30*time.Second)
					switch provider {
					case "pusher":
						x = e.pusher(ctx, cfg, event, payload)
					case "rabbitmq":
						x = e.rabbitPublish(ctx, name, event, payload, id)
					case "sqs":
						x = e.sqsPublish(ctx, name, event, payload, id)
					}
					cancel()
					status = "delivered"
					if x != nil {
						attempts++
						status = "failed"
						if attempts < 3 {
							status = "queued"
						}
					}
				}
			}
			_, _ = e.s.store.db.Exec("UPDATE external_events SET status=?,attempts=?,next_at=? WHERE id=?", status, attempts, time.Now().Add(time.Duration(1<<min(attempts, 3))*time.Second).Unix(), id)
		}
	}
}
