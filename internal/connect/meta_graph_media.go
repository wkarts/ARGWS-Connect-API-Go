package connect

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Graph media is owned by an instance and stores actual verified bytes in the
// selected application DB. No compulsory Redis/MinIO, no provider traffic on
// upload, no external URL/token stored as proof of media existence.
type graphMedia struct {
	ID, Instance, Origin, Filename, MIME, SHA256 string
	Size, Created                                int64
	Data                                         []byte
}

var graphMediaIDPattern = regexp.MustCompile(`^[A-Za-z0-9._=:+-]{1,191}$`)
var graphUnsafeFilename = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func graphFilename(raw string) string {
	n := path.Base(strings.ReplaceAll(raw, "\\", "/"))
	n = graphUnsafeFilename.ReplaceAllString(n, "_")
	if n == "" || n == "." || n == ".." || n == "/" {
		return "media.bin"
	}
	return n
}
func graphMIME(raw string, data []byte) (string, error) {
	if raw == "" || raw == "application/octet-stream" {
		raw = http.DetectContentType(data)
	}
	typ, _, e := mime.ParseMediaType(raw)
	if e != nil || !strings.Contains(typ, "/") {
		return "", bad("Invalid media MIME type")
	}
	return typ, nil
}
func graphNewMedia(instance, id, origin, name, typ string, data []byte) (graphMedia, error) {
	if !graphMediaIDPattern.MatchString(id) || len(data) == 0 || len(data) > maxMedia {
		return graphMedia{}, bad("Invalid media ID or file")
	}
	m, e := graphMIME(typ, data)
	if e != nil {
		return graphMedia{}, e
	}
	h := sha256.Sum256(data)
	return graphMedia{ID: id, Instance: instance, Origin: origin, Filename: graphFilename(name), MIME: m, SHA256: hex.EncodeToString(h[:]), Size: int64(len(data)), Created: time.Now().Unix(), Data: data}, nil
}
func (s *Store) graphMediaGet(i, id string) (graphMedia, error) {
	var m graphMedia
	e := s.db.QueryRow("SELECT instance_id,id,origin_kind,filename,mimetype,sha256,size,created,data FROM graph_media WHERE instance_id=? AND id=?", i, id).Scan(&m.Instance, &m.ID, &m.Origin, &m.Filename, &m.MIME, &m.SHA256, &m.Size, &m.Created, &m.Data)
	if e != nil {
		return m, e
	}
	h := sha256.Sum256(m.Data)
	if m.Size != int64(len(m.Data)) || m.Size <= 0 || m.Size > maxMedia || !eq(m.SHA256, hex.EncodeToString(h[:])) {
		return graphMedia{}, errors.New("stored media integrity mismatch")
	}
	if _, e = graphMIME(m.MIME, m.Data); e != nil {
		return graphMedia{}, errors.New("stored media MIME invalid")
	}
	return m, nil
}
func (s *Store) graphMediaInsert(m graphMedia) error {
	_, e := s.db.Exec("INSERT INTO graph_media(instance_id,id,origin_kind,filename,mimetype,sha256,size,created,data) VALUES(?,?,?,?,?,?,?,?,?)", m.Instance, m.ID, m.Origin, m.Filename, m.MIME, m.SHA256, m.Size, m.Created, m.Data)
	return e
}
func (s *Server) graphMaterialize(ctx context.Context, i Instance, id string) (graphMedia, error) {
	if !graphMediaIDPattern.MatchString(id) {
		return graphMedia{}, bad("Invalid media ID")
	}
	m, e := s.store.graphMediaGet(i.ID, id)
	if e == nil {
		if m.Origin == "message" {
			if x := s.graphCachedMessageVisible(i.ID, id); x != nil {
				return graphMedia{}, x
			}
		}
		return m, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return graphMedia{}, e
	}
	// Inbound Graph webhook IDs refer to the original message. Search
	// exclusively in the authorized instance; ambiguous IDs fail closed.
	msg, e := s.store.graphMessage(i.ID, id)
	if e != nil {
		return graphMedia{}, e
	}
	if !isMediaType(msg.MessageType) || strings.EqualFold(msg.Status, "DELETED") {
		return graphMedia{}, sql.ErrNoRows
	}
	if e = s.graphCachedMessageVisible(i.ID, id); e != nil {
		return graphMedia{}, e
	}
	engine, e := s.engine(i)
	if e != nil {
		return graphMedia{}, e
	}
	if engine.State() != "open" {
		return graphMedia{}, ErrDisconnected
	}
	bytes, typ, e := engine.Download(ctx, msg)
	if e != nil {
		return graphMedia{}, e
	}
	var body Object
	_ = json.Unmarshal(msg.Message, &body)
	name := str(asObject(body[msg.MessageType]), "fileName")
	if name == "" {
		name = id
	}
	m, e = graphNewMedia(i.ID, id, "message", name, typ, bytes)
	if e != nil {
		return graphMedia{}, e
	}
	if e = s.store.graphMediaInsert(m); e != nil {
		// Two authorized requests may materialize the same media concurrently.
		// Only return a concurrent cache entry with the exact bytes and source.
		prior, x := s.store.graphMediaGet(i.ID, id)
		if x != nil || prior.Origin != "message" || !eq(prior.SHA256, m.SHA256) {
			return graphMedia{}, errors.New("cannot persist materialized media")
		}
		return prior, nil
	}
	return m, nil
}
func (s *Server) graphCachedMessageVisible(instance, id string) error {
	m, e := s.store.graphMessage(instance, id)
	if e != nil {
		return e
	}
	if !isMediaType(m.MessageType) || strings.EqualFold(m.Status, "DELETED") {
		return sql.ErrNoRows
	}
	var removed int
	if e = s.store.db.QueryRow("SELECT count(*) FROM message_updates WHERE instance_id=? AND key_id=? AND remote_jid=? AND status='DELETED'", instance, id, str(m.Key, "remoteJid")).Scan(&removed); e != nil {
		return e
	}
	if removed > 0 {
		return sql.ErrNoRows
	}
	return nil
}
func (s *Server) graphMediaFill(ctx context.Context, i Instance, id string, q *Request) error {
	m, e := s.graphMaterialize(ctx, i, id)
	if e != nil {
		return e
	}
	q.Bytes, q.MIME = m.Data, m.MIME
	if q.Filename == "" {
		q.Filename = m.Filename
	}
	return nil
}

// Short-lived opaque tickets are deliberately not the local API key and are
// not migrated or persisted. A restart invalidates outstanding URLs.
type graphDownloadTicket struct {
	instance, id, version string
	expires               time.Time
}
type graphDownloadTickets struct {
	mu      sync.Mutex
	entries map[string]graphDownloadTicket
	now     func() time.Time
}

const graphDownloadTTL = 5 * time.Minute

func newGraphDownloadTickets() *graphDownloadTickets {
	return &graphDownloadTickets{entries: map[string]graphDownloadTicket{}, now: time.Now}
}
func (t *graphDownloadTickets) cleanLocked() {
	now := t.now()
	for k, v := range t.entries {
		if !now.Before(v.expires) {
			delete(t.entries, k)
		}
	}
}
func (t *graphDownloadTickets) issue(i, id, version string) (string, error) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	token := hex.EncodeToString(b)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cleanLocked()
	t.entries[digest(token)] = graphDownloadTicket{instance: i, id: id, version: version, expires: t.now().Add(graphDownloadTTL)}
	return token, nil
}
func (t *graphDownloadTickets) revokeInstance(instance string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, v := range t.entries {
		if v.instance == instance {
			delete(t.entries, k)
		}
	}
}
func (t *graphDownloadTickets) get(token, id, version string) (graphDownloadTicket, bool) {
	if len(token) != 64 {
		return graphDownloadTicket{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cleanLocked()
	v, ok := t.entries[digest(token)]
	return v, ok && eq(v.id, id) && eq(v.version, version)
}
func (s *Server) graphMediaAuthorize(r *http.Request) (Instance, error) {
	if !s.graphEnabled() {
		return Instance{}, ErrUnsupported
	}
	if !graphVersion.MatchString(r.PathValue("version")) {
		return Instance{}, bad("Invalid Graph version")
	}
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") || strings.TrimPrefix(header, "Bearer ") == "" {
		return Instance{}, unauthorized()
	}
	token := strings.TrimPrefix(header, "Bearer ")
	items, e := s.store.List()
	if e != nil {
		return Instance{}, e
	}
	var matches []Instance
	for _, i := range items {
		if !eq(i.TokenHash, digest(token)) {
			continue
		}
		cfg, _, x := s.graphState(i)
		if x != nil || !graphRequestEnabled(cfg) {
			continue
		}
		if _, x = s.graphIdentity(i); x == nil {
			matches = append(matches, i)
		}
	}
	if len(matches) != 1 {
		return Instance{}, unauthorized()
	}
	return matches[0], nil
}
func (s *Server) graphUploadMedia(w http.ResponseWriter, r *http.Request) {
	i, e := s.graphAuthorize(r)
	if e != nil {
		writeError(w, e)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if e = r.ParseMultipartForm(1 << 20); e != nil {
		writeError(w, bad("A multipart file is required"))
		return
	}
	defer r.MultipartForm.RemoveAll()
	if product := r.FormValue("messaging_product"); product != "" && product != "whatsapp" {
		writeError(w, bad("messaging_product must be whatsapp"))
		return
	}
	f, h, e := r.FormFile("file")
	if e != nil {
		writeError(w, bad("A multipart file is required"))
		return
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, maxMedia+1))
	if e != nil || len(b) == 0 || len(b) > maxMedia {
		writeError(w, bad("Invalid media file"))
		return
	}
	typ := r.FormValue("type")
	if typ == "" {
		typ = h.Header.Get("Content-Type")
	}
	idb := make([]byte, 16)
	if _, e = rand.Read(idb); e != nil {
		writeError(w, e)
		return
	}
	m, e := graphNewMedia(i.ID, hex.EncodeToString(idb), "upload", h.Filename, typ, b)
	if e != nil {
		writeError(w, e)
		return
	}
	if e = s.store.graphMediaInsert(m); e != nil {
		writeError(w, e)
		return
	}
	write(w, 200, Object{"id": m.ID})
}
func (s *Server) graphGetMedia(w http.ResponseWriter, r *http.Request) {
	i, e := s.graphMediaAuthorize(r)
	if e != nil {
		writeError(w, e)
		return
	}
	id := r.PathValue("mediaId")
	if !graphMediaIDPattern.MatchString(id) {
		writeError(w, bad("Invalid media ID"))
		return
	}
	// Check installation configuration before a possibly expensive provider
	// download. Never derive a public ticket origin from an inbound Host.
	base := strings.TrimRight(s.serverURL, "/")
	parsed, parseErr := url.Parse(base)
	if base == "" || validURL(base) != nil || parseErr != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		writeError(w, &ResponseError{503, "SERVER_URL required for temporary media URL"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	m, e := s.graphMaterialize(ctx, i, id)
	if e != nil {
		writeError(w, e)
		return
	}
	cfg, _, e := s.graphState(i)
	if e != nil || !graphRequestEnabled(cfg) {
		writeError(w, unauthorized())
		return
	}
	v := r.PathValue("version")
	token, e := s.graphMediaTickets.issue(i.ID, id, v)
	if e != nil {
		writeError(w, e)
		return
	}
	u := base + "/graph/" + url.PathEscape(v) + "/" + url.PathEscape(id) + "/content?" + url.Values{"token": []string{token}}.Encode()
	w.Header().Set("Cache-Control", "no-store")
	write(w, 200, Object{"id": m.ID, "mime_type": m.MIME, "url": u, "sha256": m.SHA256, "file_size": m.Size, "messaging_product": "whatsapp"})
}
func (s *Server) graphDownloadMedia(w http.ResponseWriter, r *http.Request) {
	id, v := r.PathValue("mediaId"), r.PathValue("version")
	if !s.graphEnabled() || !graphVersion.MatchString(v) || !graphMediaIDPattern.MatchString(id) {
		writeError(w, sql.ErrNoRows)
		return
	}
	ticket, ok := s.graphMediaTickets.get(r.URL.Query().Get("token"), id, v)
	if !ok {
		writeError(w, sql.ErrNoRows)
		return
	}
	i, e := scanInstance(s.store.db.QueryRow("SELECT "+cols+" FROM instances WHERE id=?", ticket.instance))
	if e != nil {
		writeError(w, sql.ErrNoRows)
		return
	}
	cfg, _, e := s.graphState(i)
	if e != nil || !graphRequestEnabled(cfg) {
		writeError(w, sql.ErrNoRows)
		return
	}
	m, e := s.store.graphMediaGet(i.ID, id)
	if e != nil {
		writeError(w, sql.ErrNoRows)
		return
	}
	if m.Origin == "message" {
		if e = s.graphCachedMessageVisible(i.ID, id); e != nil {
			writeError(w, sql.ErrNoRows)
			return
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", m.MIME)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": m.Filename}))
	w.WriteHeader(200)
	_, _ = w.Write(m.Data)
}
