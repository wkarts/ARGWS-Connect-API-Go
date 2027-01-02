package connect

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
)

func s3ProxyEnabled() bool { return strings.EqualFold(os.Getenv("S3_INTERNAL_PROXY"), "true") }

// The operator-provided endpoint is not a request parameter. Only this
// dedicated S3 client may access its private hostname; the ordinary media
// downloader/webhooks retain the existing private-network policy.
func s3ProxyHost() (string, error) {
	if !s3ProxyEnabled() {
		return "", nil
	}
	raw := strings.TrimRight(os.Getenv("S3_ENDPOINT"), "/")
	if os.Getenv("S3_PUBLIC_ENDPOINT") != "" || raw == "" || validURL(raw) != nil {
		return "", bad("Internal S3 proxy requires one explicit HTTP(S) endpoint")
	}
	u, e := url.Parse(raw)
	if e != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || u.User != nil {
		return "", bad("Invalid internal S3 endpoint")
	}
	return strings.ToLower(u.Hostname()), nil
}

type s3DownloadTicket struct {
	instance, tokenHash, id string
	expires                 time.Time
}
type s3DownloadTickets struct {
	mu      sync.Mutex
	entries map[string]s3DownloadTicket
	now     func() time.Time
}

func newS3DownloadTickets() *s3DownloadTickets {
	return &s3DownloadTickets{entries: map[string]s3DownloadTicket{}, now: time.Now}
}
func (t *s3DownloadTickets) cleanLocked() {
	now := t.now()
	for k, v := range t.entries {
		if !now.Before(v.expires) {
			delete(t.entries, k)
		}
	}
}
func (t *s3DownloadTickets) issue(instance, tokenHash, id string, ttl time.Duration) (string, error) {
	if instance == "" || tokenHash == "" || ttl < time.Second || ttl > time.Hour {
		return "", bad("Invalid media ticket scope")
	}
	if _, e := uuid.Parse(id); e != nil {
		return "", bad("Invalid media identity")
	}
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	token := hex.EncodeToString(b)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cleanLocked()
	if len(t.entries) >= 2048 {
		return "", &ResponseError{429, "Too many active media download tickets"}
	}
	t.entries[digest(token)] = s3DownloadTicket{instance, tokenHash, id, t.now().Add(ttl)}
	return token, nil
}
func (t *s3DownloadTickets) get(token, id string) (s3DownloadTicket, bool) {
	if len(token) != 64 {
		return s3DownloadTicket{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cleanLocked()
	v, ok := t.entries[digest(token)]
	return v, ok && eq(v.id, id)
}
func (s *Server) s3DownloadMedia(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	id := r.PathValue("mediaId")
	if !s3Enabled() || !s3ProxyEnabled() {
		writeError(w, sql.ErrNoRows)
		return
	}
	if _, e := uuid.Parse(id); e != nil {
		writeError(w, sql.ErrNoRows)
		return
	}
	if len(r.URL.Query()) != 1 || len(r.URL.Query()["ticket"]) != 1 {
		writeError(w, sql.ErrNoRows)
		return
	}
	ticket, ok := s.s3MediaTickets.get(r.URL.Query().Get("ticket"), id)
	if !ok {
		writeError(w, sql.ErrNoRows)
		return
	}
	i, e := scanInstance(s.store.db.QueryRow("SELECT "+cols+" FROM instances WHERE id=?", ticket.instance))
	if e != nil || !eq(i.TokenHash, ticket.tokenHash) {
		writeError(w, sql.ErrNoRows)
		return
	}
	var object, mid, jid, mediaType string
	var size int64
	e = s.store.db.QueryRow("SELECT object_key,message_id,jid,mimetype,size FROM media_objects WHERE instance_id=? AND id=?", ticket.instance, id).Scan(&object, &mid, &jid, &mediaType, &size)
	if e != nil || object != "connect-go/"+ticket.instance+"/"+id || size < 1 || size > maxMedia {
		writeError(w, sql.ErrNoRows)
		return
	}
	if _, e = s.store.Message(ticket.instance, mid, jid); e != nil {
		writeError(w, sql.ErrNoRows)
		return
	}
	client, bucket, e := s.s3Client(false)
	if e != nil {
		writeError(w, &ResponseError{503, "Stored media unavailable"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	result, e := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(object)})
	if e != nil {
		writeError(w, sql.ErrNoRows)
		return
	}
	defer result.Body.Close()
	// Bound bytes before returning a successful response. No arbitrary paths or
	// URLs, bucket listing or upload is exposed through the download ticket.
	data, e := io.ReadAll(io.LimitReader(result.Body, maxMedia+1))
	if e != nil || int64(len(data)) != size || len(data) > maxMedia {
		writeError(w, &ResponseError{502, "Stored media size mismatch"})
		return
	}
	mediaType, _, e = mime.ParseMediaType(mediaType)
	if e != nil || mediaType == "" {
		mediaType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "media-" + id}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// Startup is fail-closed only for explicit private proxy mode. Existing
// external S3 behavior remains opt-in and does not change startup contracts.
func (s *Server) s3ProxyReadiness() error {
	client, bucket, e := s.s3Client(false)
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_, e = client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)})
	return e
}
