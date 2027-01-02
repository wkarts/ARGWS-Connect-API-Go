package connect

import (
	"bytes"
	"context"
	"database/sql"

	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
	"strings"
	"time"
)

func s3Enabled() bool { return strings.EqualFold(os.Getenv("S3_ENABLED"), "true") }
func (s *Server) s3Client(public bool) (*s3.Client, string, error) {
	if !s3Enabled() {
		return nil, "", &ResponseError{409, "External S3 storage disabled"}
	}
	bucket, region, key, secret := os.Getenv("S3_BUCKET"), os.Getenv("S3_REGION"), os.Getenv("S3_ACCESS_KEY"), os.Getenv("S3_SECRET_KEY")
	if region == "" {
		region = "us-east-1"
	}
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`).MatchString(bucket) || key == "" || secret == "" {
		return nil, "", bad("S3 bucket and credentials required")
	}
	endpoint := strings.TrimRight(os.Getenv("S3_ENDPOINT"), "/")
	if public && os.Getenv("S3_PUBLIC_ENDPOINT") != "" {
		endpoint = strings.TrimRight(os.Getenv("S3_PUBLIC_ENDPOINT"), "/")
	}
	if endpoint != "" && !strings.Contains(endpoint, "://") {
		scheme := "https"
		if strings.EqualFold(os.Getenv("S3_USE_SSL"), "false") {
			scheme = "http"
		}
		if port := os.Getenv("S3_PORT"); port != "" {
			endpoint += ":" + port
		}
		endpoint = scheme + "://" + endpoint
	}
	network := s.network
	if s3ProxyEnabled() {
		host, e := s3ProxyHost()
		if e != nil || host == "" || s.s3PrivateNetwork == nil || !s.s3PrivateNetwork.allowed[host] {
			return nil, "", bad("Internal S3 proxy requires a valid configured endpoint; restart after configuration changes")
		}
		network = s.s3PrivateNetwork
	}
	cli := *network.Client
	cli.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("S3 redirect blocked") }
	options := s3.Options{Region: region, Credentials: credentials.NewStaticCredentialsProvider(key, secret, os.Getenv("S3_SESSION_TOKEN")), HTTPClient: &cli, RetryMaxAttempts: 1}
	if endpoint != "" {
		if validURL(endpoint) != nil {
			return nil, "", bad("Invalid S3 endpoint")
		}
		u, e := url.Parse(endpoint)
		if e != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, "", bad("Invalid S3 endpoint")
		}
		options.BaseEndpoint = &endpoint
		options.UsePathStyle = true
	}
	return s3.New(options), bucket, nil
}
func (s *Server) mediaQueue(i Instance, m Message) {
	if !s3Enabled() || !isMediaType(m.MessageType) || time.Since(time.Unix(m.Timestamp, 0)) > 5*time.Minute {
		return
	}
	if m.MessageType == "videoMessage" && strings.EqualFold(os.Getenv("S3_SAVE_VIDEO"), "false") {
		return
	}
	id := uuid.NewString()
	result, e := s.store.db.Exec("INSERT OR IGNORE INTO media_jobs(id,instance_id,message_id,jid,status,created,attempts,next_at) SELECT ?,?,?,?,'queued',?,0,? WHERE (SELECT count(*) FROM media_jobs WHERE status IN ('queued','processing'))<200", id, i.ID, str(m.Key, "id"), str(m.Key, "remoteJid"), time.Now().Unix(), time.Now().Unix())
	if e == nil {
		if n, x := result.RowsAffected(); x == nil && n == 1 {
			if s.mediaRabbit != nil {
				notifyWake(s.mediaRabbit.notify)
			} else {
				notifyWake(s.mediaWake)
			}
		}
	}
}
func (s *Server) mediaWorker() {
	defer s.wg.Done()
	_, _ = s.store.db.Exec("UPDATE media_jobs SET status='queued' WHERE status='processing'")
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		case <-s.mediaWake:
		}
		if s.ctx.Err() != nil {
			return
		}
		{
			if !s3Enabled() {
				continue
			}
			var id, instance, messageID, jid string
			var attempts int
			if s.store.db.QueryRow("SELECT id,instance_id,message_id,jid,attempts FROM media_jobs WHERE status='queued' AND next_at<=? ORDER BY created,id LIMIT 1", time.Now().Unix()).Scan(&id, &instance, &messageID, &jid, &attempts) != nil {
				continue
			}
			res, e := s.store.db.Exec("UPDATE media_jobs SET status='processing' WHERE id=? AND status='queued'", id)
			if e != nil {
				continue
			}
			n, _ := res.RowsAffected()
			if n != 1 {
				continue
			}
			ctx, cancel := context.WithTimeout(s.ctx, 90*time.Second)
			e = s.mediaUpload(ctx, id, instance, messageID, jid)
			cancel()
			status := "completed"
			if e != nil {
				attempts++
				status = "failed"
				if attempts < 3 {
					status = "queued"
				}
			}
			_, _ = s.store.db.Exec("UPDATE media_jobs SET status=?,attempts=?,next_at=? WHERE id=?", status, attempts, time.Now().Add(time.Duration(1<<min(attempts, 3))*time.Second).Unix(), id)
		}
	}
}
func (s *Server) mediaUpload(ctx context.Context, id, instance, messageID, jid string) error {
	i, e := scanInstance(s.store.db.QueryRow("SELECT "+cols+" FROM instances WHERE id=?", instance))
	if e != nil {
		return e
	}
	m, e := s.store.Message(instance, messageID, jid)
	if e != nil {
		return e
	}
	if !isMediaType(m.MessageType) {
		return ErrUnsupported
	}
	engine, e := s.engine(i)
	if e != nil {
		return e
	}
	data, mime, e := engine.Download(ctx, m)
	if e != nil {
		return e
	}
	if len(data) == 0 || len(data) > 20<<20 {
		return bad("Media exceeds limit")
	}
	client, bucket, e := s.s3Client(false)
	if e != nil {
		return e
	}
	key := "connect-go/" + instance + "/" + id
	_, e = client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), Body: bytes.NewReader(data), ContentType: aws.String(mime), CacheControl: aws.String("private, no-store")})
	if e != nil {
		return e
	}
	// Metadata only published following a confirmed PUT. No public ACL or bucket policy changes.
	_, e = s.store.db.Exec("INSERT INTO media_objects(id,instance_id,message_id,jid,object_key,kind,mimetype,created,size) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET size=excluded.size,mimetype=excluded.mimetype", id, instance, messageID, jid, key, strings.TrimSuffix(m.MessageType, "Message"), mime, time.Now().Unix(), len(data))
	return e
}
func (s *Server) mediaAction(w http.ResponseWriter, r *http.Request) {
	i, e := s.authorized(r)
	if e != nil {
		writeError(w, e)
		return
	}
	if !s3Enabled() {
		writeError(w, &ResponseError{409, "External S3 storage disabled"})
		return
	}
	var b Object
	if e = decode(w, r, &b); e != nil {
		writeError(w, e)
		return
	}
	for k := range b {
		if k != "id" && k != "type" && k != "messageId" && k != "expiry" {
			writeError(w, bad("Unknown media filter"))
			return
		}
	}
	q := "SELECT id,message_id,jid,object_key,kind,mimetype,created,size FROM media_objects WHERE instance_id=?"
	args := []any{i.ID}
	if str(b, "id") != "" {
		q += " AND id=?"
		args = append(args, str(b, "id"))
	}
	if str(b, "type") != "" {
		q += " AND kind=?"
		args = append(args, str(b, "type"))
	}
	if id := b["messageId"]; id != nil {
		v := str(b, "messageId")
		if v == "" {
			v = cwNumeric(id)
		}
		q += " AND message_id=?"
		args = append(args, v)
	}
	if strings.Contains(r.URL.Path, "getMediaUrl") && str(b, "id") == "" {
		writeError(w, bad("Media id required"))
		return
	}
	rows, e := s.store.db.Query(q+" ORDER BY created DESC LIMIT 100", args...)
	if e != nil {
		writeError(w, e)
		return
	}
	type item struct {
		id, mid, jid, key, kind, mime string
		ts                            int64
		size                          int
	}
	items := []item{}
	for rows.Next() {
		var v item
		if e = rows.Scan(&v.id, &v.mid, &v.jid, &v.key, &v.kind, &v.mime, &v.ts, &v.size); e != nil {
			rows.Close()
			writeError(w, e)
			return
		}
		items = append(items, v)
	}
	rows.Close()
	if len(items) == 0 {
		writeError(w, sql.ErrNoRows)
		return
	}
	out := []Object{}
	for _, v := range items {
		m, e := s.store.Message(i.ID, v.mid, v.jid)
		if e != nil {
			continue
		}
		out = append(out, Object{"id": v.id, "fileName": v.key, "type": v.kind, "mimetype": v.mime, "createdAt": time.Unix(v.ts, 0).UTC().Format(time.RFC3339Nano), "size": v.size, "messageId": v.mid, "Message": m})
	}
	if len(out) == 0 {
		writeError(w, sql.ErrNoRows)
		return
	}
	if strings.Contains(r.URL.Path, "getMediaUrl") {
		expiry := intv(b, "expiry")
		if b["expiry"] == nil {
			expiry = 300
		}
		if expiry < 1 || expiry > 3600 {
			writeError(w, bad("Expiry must be 1–3600 seconds"))
			return
		}
		client, bucket, e := s.s3Client(false)
		if e != nil {
			writeError(w, e)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		key := str(out[0], "fileName")
		if _, e = client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)}); e != nil {
			writeError(w, &ResponseError{404, "Stored media unavailable"})
			return
		}
		if s3ProxyEnabled() {
			base := strings.TrimRight(s.serverURL, "/")
			parsed, x := url.Parse(base)
			if base == "" || validURL(base) != nil || x != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
				writeError(w, &ResponseError{503, "SERVER_URL required for temporary media URL"})
				return
			}
			token, x := s.s3MediaTickets.issue(i.ID, i.TokenHash, str(out[0], "id"), time.Duration(expiry)*time.Second)
			if x != nil {
				writeError(w, x)
				return
			}
			out[0]["mediaUrl"] = base + "/s3/media/" + url.PathEscape(str(out[0], "id")) + "/content?" + url.Values{"ticket": []string{token}}.Encode()
			w.Header().Set("Cache-Control", "no-store")
			write(w, 200, out[0])
			return
		}
		public, bucket, e := s.s3Client(true)
		if e != nil {
			writeError(w, e)
			return
		}
		signed, e := s3.NewPresignClient(public).PresignGetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)}, func(o *s3.PresignOptions) { o.Expires = time.Duration(expiry) * time.Second })
		if e != nil {
			writeError(w, e)
			return
		}
		out[0]["mediaUrl"] = signed.URL
		write(w, 200, out[0])
		return
	}
	write(w, 201, out)
}
