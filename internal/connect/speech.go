package connect

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type SpeechJob struct {
	Historical     bool   `json:"historical,omitempty"`
	HistoryCipher  string `json:"historyCipher,omitempty"`
	historyPublic  json.RawMessage
	ID             string `json:"id"`
	InstanceID     string `json:"instanceId,omitempty"`
	MessageID      string `json:"messageId,omitempty"`
	Mode           string `json:"mode"`
	SourceType     string `json:"sourceType"`
	Filename       string `json:"originalFilename,omitempty"`
	Size           int    `json:"sizeBytes"`
	AudioHash      string `json:"audioHash"`
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	Language       string `json:"language"`
	Status         string `json:"status"`
	Stage          string `json:"stage"`
	Progress       int    `json:"progressPercent"`
	Processed      int    `json:"processedDurationMs"`
	Duration       int    `json:"durationMs"`
	DurationKnown  bool   `json:"durationKnown"`
	Text           string `json:"text"`
	ErrorCode      string `json:"errorCode,omitempty"`
	ErrorMessage   string `json:"errorMessage,omitempty"`
	Attempts       int    `json:"attempts"`
	Generation     int    `json:"generation"`
	Created        string `json:"createdAt"`
	Updated        string `json:"updatedAt"`
	Started        string `json:"startedAt,omitempty"`
	Completed      string `json:"completedAt,omitempty"`
	EffectiveModel string `json:"effectiveModel"`
	RequestedModel string `json:"requestedModel"`
	Engine         string `json:"engine"`
	Revision       string `json:"modelRevision"`
}
type SpeechService struct {
	s           *Server
	recognize   recognizer
	mu          sync.Mutex
	cancel      map[string]context.CancelFunc
	admit       chan struct{}
	lastSuccess string
}

func newSpeech(s *Server) *SpeechService {
	return &SpeechService{s: s, recognize: cloudRecognize, cancel: map[string]context.CancelFunc{}, admit: make(chan struct{}, 2)}
}
func nowISO() string { return time.Now().UTC().Format(time.RFC3339Nano) }
func speechConfig() (bool, string, string, bool) {
	flag := os.Getenv("SPEECH_ENABLED")
	if flag == "" {
		flag = os.Getenv("TRANSCRIPTION_ENABLED")
	}
	enabled := strings.TrimSpace(flag) == "" || strings.EqualFold(strings.TrimSpace(flag), "true")
	p, m := os.Getenv("SPEECH_PROVIDER"), os.Getenv("SPEECH_MODEL")
	if p == "" {
		p = "openai"
	}
	if m == "" {
		if p == "google" {
			m = "latest_long"
		} else {
			m = "whisper-1"
		}
	}
	_, ff := exec.LookPath(ffmpegExecutable())
	ready := false
	if p == "openai" {
		ready = os.Getenv("SPEECH_OPENAI_API_KEY") != ""
	} else if p == "google" {
		_, e := googleCredentials()
		ready = e == nil
	}
	return enabled, p, m, enabled && ready && ff == nil
}
func (s *SpeechService) scope(r *http.Request) (string, error) {
	if r.PathValue("instanceName") != "" {
		i, e := s.s.authorized(r)
		return i.ID, e
	}
	if !s.s.admin(r) {
		return "", unauthorized()
	}
	return "", nil
}
func (s *SpeechService) health(scope string) Object {
	enabled, p, m, configured := speechConfig()
	var queued, processing, dq, dp int
	_ = s.s.store.db.QueryRow("SELECT count(*) FROM speech_jobs WHERE status='queued' AND mode='transcription' AND (?='' OR instance_id=?)", scope, scope).Scan(&queued)
	_ = s.s.store.db.QueryRow("SELECT count(*) FROM speech_jobs WHERE status='processing' AND mode='transcription' AND (?='' OR instance_id=?)", scope, scope).Scan(&processing)
	_ = s.s.store.db.QueryRow("SELECT count(*) FROM speech_jobs WHERE status='queued' AND mode='dictation' AND (?='' OR instance_id=?)", scope, scope).Scan(&dq)
	_ = s.s.store.db.QueryRow("SELECT count(*) FROM speech_jobs WHERE status='processing' AND mode='dictation' AND (?='' OR instance_id=?)", scope, scope).Scan(&dp)
	s.mu.Lock()
	success := s.lastSuccess
	s.mu.Unlock()
	ready := configured && success != ""
	state := "offline"
	if configured {
		state = "warming"
		if ready {
			state = "ready"
		}
		if processing+dp > 0 {
			state = "busy"
		}
	}
	return Object{"enabled": enabled, "provider": p, "model": m, "engine": "cloud:" + p, "modelRevision": "cloud:" + p + ":" + m, "processAlive": true, "connected": configured, "brokerConnected": false, "queueBackend": s.s.store.db.provider(), "modelVerified": configured, "engineReady": ready, "workerReady": ready, "dictationWorkerReady": ready, "acceptingJobs": configured && queued+processing+dq+dp < 50, "capabilities": Object{"dictation": configured, "transcription": configured}, "state": state, "queuedJobs": queued, "processingJobs": processing, "dictationQueuedJobs": dq, "dictationProcessingJobs": dp, "pendingLimit": 50, "instancePendingLimit": 5, "maxUploadBytes": 25 << 20, "maxDictationBytes": 5 << 20, "lastSuccessfulInferenceAt": success, "allowRemoteModels": false, "modelDownload": Object{"available": false, "installed": false, "status": "unavailable"}}
}
func (s *SpeechService) instanceID(id string) (string, error) {
	if id == "" {
		return "", nil
	}
	var v string
	e := s.s.store.db.QueryRow("SELECT id FROM instances WHERE id=?", id).Scan(&v)
	return v, e
}
func (s *SpeechService) decodeJob(raw, instance, id string) (SpeechJob, error) {
	var j SpeechJob
	if e := json.Unmarshal([]byte(raw), &j); e != nil {
		return j, errors.New("speech data unavailable")
	}
	if !j.Historical {
		if j.HistoryCipher != "" {
			return j, errors.New("speech history unavailable")
		}
		return j, nil
	}
	if j.InstanceID != instance || j.ID != id || j.HistoryCipher == "" || (j.Status != "completed" && j.Status != "failed" && j.Status != "cancelled") {
		return j, errors.New("speech history unavailable")
	}
	plain, e := s.s.store.openValue(speechHistoryAAD(instance, id), j.HistoryCipher)
	if e != nil {
		return j, errors.New("speech history unavailable")
	}
	var snapshot struct {
		Public json.RawMessage `json:"public"`
	}
	if e = json.Unmarshal([]byte(plain), &snapshot); e != nil || len(snapshot.Public) == 0 {
		return j, errors.New("speech history unavailable")
	}
	j.historyPublic = snapshot.Public
	// Never expose encrypted archiving internals to API consumers.
	j.HistoryCipher = ""
	return j, nil
}

func speechOutput(j SpeechJob) any {
	if j.Historical {
		return j.historyPublic
	}
	return j
}

func (s *SpeechService) get(scope, id, mode string) (SpeechJob, error) {
	var raw, instance string
	e := s.s.store.db.QueryRow("SELECT body,instance_id FROM speech_jobs WHERE id=? AND mode=? AND (?='' OR instance_id=?)", id, mode, scope, scope).Scan(&raw, &instance)
	if e != nil {
		return SpeechJob{}, e
	}
	return s.decodeJob(raw, instance, id)
}
func (s *SpeechService) save(j SpeechJob, condition string) (bool, error) {
	if j.Historical {
		return false, errors.New("historical speech job is immutable")
	}
	j.Updated = nowISO()
	b, e := json.Marshal(j)
	if e != nil {
		return false, e
	}
	res, e := s.s.store.db.Exec("UPDATE speech_jobs SET body=?,status=?,updated=? WHERE id=? AND status=?", string(b), j.Status, time.Now().Unix(), j.ID, condition)
	if e != nil {
		return false, e
	}
	n, e := res.RowsAffected()
	return n == 1, e
}
func (s *SpeechService) list(scope string, limit int) ([]SpeechJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rs, e := s.s.store.db.Query("SELECT body,instance_id,id FROM speech_jobs WHERE mode='transcription' AND (?='' OR instance_id=?) ORDER BY created DESC,id DESC LIMIT ?", scope, scope, limit)
	if e != nil {
		return nil, e
	}
	defer rs.Close()
	out := []SpeechJob{}
	for rs.Next() {
		var raw, instance, id string
		if e = rs.Scan(&raw, &instance, &id); e != nil {
			return nil, e
		}
		j, e := s.decodeJob(raw, instance, id)
		if e != nil {
			return nil, e
		}
		out = append(out, j)
	}
	return out, rs.Err()
}
func (s *SpeechService) enqueue(w http.ResponseWriter, r *http.Request, scope, mode string, graphMode ...bool) {
	graph := len(graphMode) > 0 && graphMode[0]
	if mode == "dictation" && strings.EqualFold(os.Getenv("DICTATION_ENABLED"), "false") {
		writeError(w, &ResponseError{409, "Dictation disabled"})
		return
	}
	enabled, p, m, configured := speechConfig()
	if !enabled {
		writeError(w, &ResponseError{409, "Speech disabled"})
		return
	}
	if !configured {
		writeError(w, &ResponseError{503, "Speech provider unavailable"})
		return
	}
	select {
	case s.admit <- struct{}{}:
		defer func() { <-s.admit }()
	default:
		writeError(w, &ResponseError{429, "Speech admission busy"})
		return
	}
	j := SpeechJob{ID: uuid.NewString(), InstanceID: scope, Mode: mode, Provider: p, Model: m, RequestedModel: m, EffectiveModel: m, Engine: "cloud:" + p, Revision: "cloud:" + p + ":" + m, Status: "queued", Stage: "queued", Generation: 1, Created: nowISO(), Updated: nowISO()}
	if scope != "" && r.Header.Get("X-Speech-Instance-Id") != "" && r.Header.Get("X-Speech-Instance-Id") != scope {
		writeError(w, bad("Conflicting instance scope"))
		return
	}
	if scope == "" && r.Header.Get("X-Speech-Instance-Id") != "" {
		v, e := s.instanceID(r.Header.Get("X-Speech-Instance-Id"))
		if e != nil {
			writeError(w, e)
			return
		}
		j.InstanceID = v
	}
	mimeType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var audio []byte
	var language, model, idem, bodyInstance string
	var e error
	if mimeType == "multipart/form-data" {
		limit := int64(25 << 20)
		if mode == "dictation" {
			limit = 5 << 20
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit+(1<<20))
		if e = r.ParseMultipartForm(1 << 20); e != nil {
			writeError(w, &ResponseError{413, "Invalid or oversized upload"})
			return
		}
		defer r.MultipartForm.RemoveAll()
		field := "audio"
		if graph {
			if product := r.FormValue("messaging_product"); product != "" && product != "whatsapp" {
				writeError(w, bad("messaging_product must be whatsapp"))
				return
			}
			audioCount, fileCount := len(r.MultipartForm.File["audio"]), len(r.MultipartForm.File["file"])
			if audioCount+fileCount != 1 {
				writeError(w, bad("Exactly one audio or file part required"))
				return
			}
			if fileCount == 1 {
				field = "file"
			}
		}
		file, h, e := r.FormFile(field)
		if e != nil {
			writeError(w, bad("audio file required"))
			return
		}
		defer file.Close()
		audio, e = io.ReadAll(io.LimitReader(file, limit+1))
		if e != nil || len(audio) == 0 || int64(len(audio)) > limit {
			writeError(w, &ResponseError{413, "Audio exceeds limit"})
			return
		}
		j.SourceType = "upload"
		j.Filename = filepath.Base(h.Filename)
		if len(j.Filename) > 255 {
			writeError(w, bad("Filename too long"))
			return
		}
		language, model, idem, bodyInstance = r.FormValue("language"), r.FormValue("model"), r.FormValue("idempotencyKey"), r.FormValue("instanceId")
	} else {
		if mode == "dictation" {
			writeError(w, bad("Multipart audio required"))
			return
		}
		var b Object
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		if e = decode(w, r, &b); e != nil {
			writeError(w, e)
			return
		}
		j.MessageID = str(b, "messageId")
		if graph {
			if product, exists := b["messaging_product"]; exists && product != "whatsapp" {
				writeError(w, bad("messaging_product must be whatsapp"))
				return
			}
			id := str(b, "message_id")
			if j.MessageID != "" && id != "" && j.MessageID != id {
				writeError(w, bad("Conflicting message ID"))
				return
			}
			if id != "" {
				j.MessageID = id
			}
		}
		bodyInstance = str(b, "instanceId")
		language, model, idem = str(b, "language"), str(b, "model"), str(b, "idempotencyKey")
		j.SourceType = "message"
	}
	if bodyInstance != "" {
		if j.InstanceID != "" && j.InstanceID != bodyInstance {
			writeError(w, bad("Conflicting instance scope"))
			return
		}
		if j.InstanceID == "" {
			v, e := s.instanceID(bodyInstance)
			if e != nil {
				writeError(w, e)
				return
			}
			j.InstanceID = v
		}
	}
	if model != "" && model != m {
		writeError(w, &ResponseError{409, "Only configured cloud model is available"})
		return
	}
	if len(language) > 32 {
		writeError(w, bad("Invalid language"))
		return
	}
	if language == "" {
		language = os.Getenv("SPEECH_LANGUAGE")
		if language == "" {
			language = "pt-BR"
		}
	}
	j.Language = language
	if j.SourceType == "message" {
		if j.MessageID == "" {
			writeError(w, bad("messageId required"))
			return
		}
		var count int
		var instance string
		var raw string
		e = s.s.store.db.QueryRow("SELECT count(*),coalesce(max(instance_id),''),coalesce(max(body),'') FROM messages WHERE id=? AND (?='' OR instance_id=?)", j.MessageID, j.InstanceID, j.InstanceID).Scan(&count, &instance, &raw)
		if e != nil || count != 1 {
			writeError(w, &ResponseError{404, "Unique source audio message not found"})
			return
		}
		var msg Message
		if json.Unmarshal([]byte(raw), &msg) != nil || msg.MessageType != "audioMessage" {
			writeError(w, &ResponseError{415, "Audio message required"})
			return
		}
		j.InstanceID = instance
		var i Instance
		i, e = scanInstance(s.s.store.db.QueryRow("SELECT "+cols+" FROM instances WHERE id=?", instance))
		if e != nil {
			writeError(w, e)
			return
		}
		engine, e := s.s.engine(i)
		if e != nil {
			writeError(w, e)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		audio, _, e = engine.Download(ctx, msg)
		cancel()
		if e != nil || len(audio) == 0 || len(audio) > 25<<20 {
			writeError(w, &ResponseError{502, "Source audio unavailable"})
			return
		}
	}
	j.AudioHash = digest(string(audio))
	j.Size = len(audio)
	if h := r.Header.Get("Idempotency-Key"); h != "" {
		idem = h
	}
	if len(idem) > 128 {
		writeError(w, bad("Idempotency key too long"))
		return
	}
	fingerprint := digest(j.Mode + "\x00" + j.InstanceID + "\x00" + j.SourceType + "\x00" + j.MessageID + "\x00" + j.AudioHash + "\x00" + p + "\x00" + m + "\x00" + language)
	if idem == "" {
		idem = fingerprint
	}
	tx, e := s.s.store.db.Begin()
	if e != nil {
		writeError(w, e)
		return
	}
	defer tx.Rollback()
	var existing, fp string
	e = tx.QueryRow("SELECT body,fingerprint FROM speech_jobs WHERE instance_id=? AND mode=? AND idem=?", j.InstanceID, mode, idem).Scan(&existing, &fp)
	if e == nil {
		if fp != fingerprint {
			writeError(w, &ResponseError{409, "Idempotency key already used for another source"})
			return
		}
		var old SpeechJob
		if json.Unmarshal([]byte(existing), &old) != nil {
			writeError(w, &ResponseError{500, "Speech data unavailable"})
			return
		}
		if old.Historical {
			writeError(w, conflict("Historical job cannot be replayed"))
			return
		}
		writeSpeechQueued(w, old, graph)
		return
	}
	if !errors.Is(e, sql.ErrNoRows) {
		writeError(w, e)
		return
	}
	var total, local int
	var stored int64
	var allStored int64
	if e = tx.QueryRow("SELECT coalesce(sum(length(audio)),0) FROM speech_jobs").Scan(&allStored); e != nil {
		writeError(w, e)
		return
	}
	if allStored+int64(len(audio)) > 2<<30 {
		writeError(w, &ResponseError{429, "Speech storage capacity exhausted"})
		return
	}
	if e = tx.QueryRow("SELECT count(*),coalesce(sum(CASE WHEN instance_id=? THEN 1 ELSE 0 END),0),coalesce(sum(length(audio)),0) FROM speech_jobs WHERE status IN ('queued','processing')", j.InstanceID).Scan(&total, &local, &stored); e != nil {
		writeError(w, e)
		return
	}
	if total >= 50 || local >= 5 || stored+int64(len(audio)) > 1250<<20 {
		w.Header().Set("Retry-After", "15")
		writeError(w, &ResponseError{429, "Speech queue capacity exhausted"})
		return
	}
	// Audio is retained in the protected local database, never exposed by job APIs.
	raw, _ := json.Marshal(j)
	_, e = tx.Exec("INSERT INTO speech_jobs(id,instance_id,mode,status,idem,fingerprint,created,updated,body,audio) VALUES(?,?,?,?,?,?,?,?,?,?)", j.ID, j.InstanceID, mode, j.Status, idem, fingerprint, time.Now().Unix(), time.Now().Unix(), string(raw), audio)
	if e != nil {
		writeError(w, e)
		return
	}
	if e = tx.Commit(); e != nil {
		writeError(w, e)
		return
	}
	if mode == "dictation" {
		write(w, 202, Object{"id": j.ID, "status": j.Status, "mode": mode})
	} else {
		writeSpeechQueued(w, j, graph)
	}
}
func writeSpeechQueued(w http.ResponseWriter, j SpeechJob, graph bool) {
	if graph {
		write(w, 202, Object{"messaging_product": "whatsapp", "id": j.ID, "status": j.Status, "transcription": j, "connect_api": Object{"operation": "transcription", "source": j.SourceType}})
		return
	}
	write(w, 202, j)
}
func (s *SpeechService) worker() {
	defer s.s.wg.Done()
	// A killed process may have billed a provider. Do not replay a processing job automatically.
	rows, e := s.s.store.db.Query("SELECT body FROM speech_jobs WHERE status='processing'")
	if e == nil {
		var jobs []SpeechJob
		for rows.Next() {
			var raw string
			var j SpeechJob
			if rows.Scan(&raw) == nil && json.Unmarshal([]byte(raw), &j) == nil {
				jobs = append(jobs, j)
			}
		}
		rows.Close()
		for _, j := range jobs {
			j.Status = "failed"
			j.Stage = "failed"
			j.ErrorCode = "INTERRUPTED"
			j.ErrorMessage = "Execution interrupted; inspect before manual retry"
			_, _ = s.save(j, "processing")
		}
	}
	lastCleanup := time.Time{}
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-s.s.ctx.Done():
			return
		case <-tick.C:
			if time.Since(lastCleanup) > time.Hour {
				lastCleanup = time.Now()
				_, _ = s.s.store.db.Exec("UPDATE speech_jobs SET audio=NULL WHERE status NOT IN ('queued','processing') AND ((mode='dictation' AND updated<?) OR (mode='transcription' AND updated<?))", time.Now().Add(-5*time.Minute).Unix(), time.Now().Add(-30*24*time.Hour).Unix())
			}
			_, provider, model, ready := speechConfig()
			if !ready {
				continue
			}
			var raw string
			var audio []byte
			if s.s.store.db.QueryRow("SELECT body,audio FROM speech_jobs WHERE status='queued' ORDER BY created,id LIMIT 1").Scan(&raw, &audio) != nil {
				continue
			}
			var j SpeechJob
			if json.Unmarshal([]byte(raw), &j) != nil {
				continue
			}
			if j.Provider != provider || j.Model != model {
				j.Status = "failed"
				j.Stage = "failed"
				j.ErrorCode = "MODEL_CHANGED"
				j.ErrorMessage = "Configured provider/model changed"
				_, _ = s.save(j, "queued")
				continue
			}
			j.Status = "processing"
			j.Stage = "normalizing"
			j.Attempts++
			j.Started = nowISO()
			ok, e := s.save(j, "queued")
			if e != nil || !ok {
				continue
			}
			timeout := 15 * time.Minute
			if j.Mode == "dictation" {
				timeout = 2 * time.Minute
			}
			ctx, cancel := context.WithTimeout(s.s.ctx, timeout)
			s.mu.Lock()
			s.cancel[j.ID] = cancel
			recognize := s.recognize
			s.mu.Unlock()
			// Cancellation between the claim and cancel-map insertion is still observed here.
			if latest, e := s.get(j.InstanceID, j.ID, j.Mode); e != nil || latest.Status != "processing" {
				cancel()
			}
			text, duration, e := transcribeAudio(ctx, audio, j.Mode, j.Provider, j.Model, j.Language, recognize, func(done, total int) {
				j.Stage = "transcribing"
				j.Processed = done
				j.Duration = total
				j.DurationKnown = true
				j.Progress = done * 99 / total
				_, _ = s.save(j, "processing")
			})
			cancel()
			s.mu.Lock()
			delete(s.cancel, j.ID)
			s.mu.Unlock()
			j.Completed = nowISO()
			if e == nil {
				j.Status = "completed"
				j.Stage = "completed"
				j.Progress = 100
				j.Text = text
				j.Duration = duration
				j.Processed = duration
				j.DurationKnown = true
			} else {
				j.Status = "failed"
				j.Stage = "failed"
				j.ErrorCode = "TRANSCRIPTION_FAILED"
				j.ErrorMessage = "Audio recognition failed; check provider configuration and source"
			}
			ok, _ = s.save(j, "processing")
			if ok && e == nil {
				s.mu.Lock()
				s.lastSuccess = j.Completed
				s.mu.Unlock()
			}
			// Dictation sources are short-lived; result remains readable.
			if ok && j.Mode == "dictation" {
				_, _ = s.s.store.db.Exec("UPDATE speech_jobs SET audio=NULL WHERE id=?", j.ID)
			}
		}
	}
}
func (s *SpeechService) action(w http.ResponseWriter, r *http.Request) {
	scope, e := s.scope(r)
	if e != nil {
		writeError(w, e)
		return
	}
	path := r.URL.Path
	mode := "transcription"
	if strings.Contains(path, "/dictation") {
		mode = "dictation"
	}
	if strings.HasSuffix(path, "/live") {
		write(w, 200, Object{"status": "alive"})
		return
	}
	if strings.HasSuffix(path, "/health") || strings.HasSuffix(path, "/ready") {
		v := s.health(scope)
		status := 200
		if strings.HasSuffix(path, "/ready") {
			modeAsked := r.URL.Query().Get("mode")
			if modeAsked != "" && modeAsked != "all" && modeAsked != "dictation" && modeAsked != "transcription" {
				writeError(w, bad("Invalid mode"))
				return
			}
			if boolv(v, "engineReady") {
				v["status"] = "ready"
			} else {
				v["status"] = "not_ready"
				status = 503
			}
		}
		write(w, status, v)
		return
	}
	if strings.Contains(path, "/models") {
		v := s.health(scope)
		if r.Method == "GET" {
			write(w, 200, Object{"provider": v["provider"], "models": []Object{{"id": v["model"], "name": v["model"], "status": "unavailable", "downloadAvailable": false, "installed": false, "active": true, "workerReady": v["workerReady"], "cloudConfigured": v["modelVerified"]}}})
			return
		}
		if !s.s.managerAdmin(w, r) {
			return
		}
		if r.PathValue("modelId") != v["model"] {
			writeError(w, &ResponseError{404, "Model not configured"})
			return
		}
		if strings.HasSuffix(path, "/download") {
			writeError(w, &ResponseError{409, "Cloud model is not downloaded"})
			return
		}
		write(w, 200, Object{"active": true, "id": v["model"], "provider": v["provider"], "downloadAvailable": false})
		return
	}
	if strings.HasSuffix(path, "/cleanup") {
		if !s.s.managerAdmin(w, r) {
			return
		}
		var b Object
		if e = decode(w, r, &b); e != nil || !boolv(b, "confirm") {
			writeError(w, bad("confirm=true required"))
			return
		}
		// Bounded cleanup only removes expired retained upload audio, not transcripts or original WhatsApp sources.
		age := intv(b, "olderThanSeconds")
		if age < 30*86400 {
			age = 30 * 86400
		}
		limit := intv(b, "limit")
		if limit < 1 || limit > 100 {
			limit = 100
		}
		res, e := s.s.store.db.Exec("UPDATE speech_jobs SET audio=NULL WHERE id IN (SELECT id FROM speech_jobs WHERE status NOT IN ('queued','processing') AND audio IS NOT NULL AND updated<? ORDER BY id LIMIT ?)", time.Now().Unix()-int64(age), limit)
		if e != nil {
			writeError(w, e)
			return
		}
		n, _ := res.RowsAffected()
		write(w, 200, Object{"removed": n, "hasMore": n == int64(limit), "nextCursor": nil})
		return
	}
	id := r.PathValue("jobId")
	if id == "" {
		if r.Method == "POST" {
			s.enqueue(w, r, scope, mode)
			return
		}
		n := 30
		fmt.Sscan(r.URL.Query().Get("limit"), &n)
		v, e := s.list(scope, n)
		if e != nil {
			writeError(w, e)
			return
		}
		out := make([]any, 0, len(v))
		for _, j := range v {
			out = append(out, speechOutput(j))
		}
		write(w, 200, out)
		return
	}
	s.jobAction(w, r, scope, mode, id, false)
}
func (s *SpeechService) jobAction(w http.ResponseWriter, r *http.Request, scope, mode, id string, graph bool) {
	path := r.URL.Path
	j, e := s.get(scope, id, mode)
	if e != nil {
		writeError(w, e)
		return
	}
	if j.Historical {
		// Never requeue, resume, or delete an external audio source from a
		// read-only import of historical metadata.
		if strings.HasSuffix(path, "/retry") {
			writeError(w, &ResponseError{410, "Historical audio not recovered; submit a new job"})
			return
		}
		if r.Method == "DELETE" {
			res, e := s.s.store.db.Exec("DELETE FROM speech_jobs WHERE id=? AND instance_id=? AND status=?", j.ID, j.InstanceID, j.Status)
			if e != nil {
				writeError(w, e)
				return
			}
			n, _ := res.RowsAffected()
			if n != 1 {
				writeError(w, conflict("Historical job changed"))
				return
			}
			if graph {
				write(w, 200, Object{"messaging_product": "whatsapp", "id": id, "deleted": true, "cancelled": false, "source_removed": false, "source_retained": nil, "source_available": false})
			} else {
				write(w, 200, Object{"id": id, "deleted": true, "cancelled": false, "sourceRemoved": false, "sourceRetained": nil, "sourceAvailable": false})
			}
			return
		}
		write(w, 200, speechOutput(j))
		return
	}
	if strings.HasSuffix(path, "/cancel") {
		if j.Status == "queued" || j.Status == "processing" {
			old := j.Status
			j.Status = "cancelled"
			j.Stage = "cancelled"
			j.Completed = nowISO()
			ok, e := s.save(j, old)
			if e != nil {
				writeError(w, e)
				return
			}
			if !ok {
				writeError(w, &ResponseError{409, "Job changed"})
				return
			}
			s.mu.Lock()
			if cancel := s.cancel[id]; cancel != nil {
				cancel()
			}
			s.mu.Unlock()
		}
		write(w, 200, j)
		return
	}
	if strings.HasSuffix(path, "/retry") {
		if j.Status != "failed" && j.Status != "cancelled" {
			writeError(w, &ResponseError{409, "Job is not retryable"})
			return
		}
		s.mu.Lock()
		active := s.cancel[id] != nil
		s.mu.Unlock()
		if active {
			writeError(w, &ResponseError{409, "Cancellation is still in progress"})
			return
		}
		var size int
		if e = s.s.store.db.QueryRow("SELECT coalesce(length(audio),0) FROM speech_jobs WHERE id=?", id).Scan(&size); e != nil || size == 0 {
			writeError(w, &ResponseError{410, "Source expired"})
			return
		}
		old := j.Status
		j.Status = "queued"
		j.Stage = "queued"
		j.Generation++
		j.ErrorCode = ""
		j.ErrorMessage = ""
		j.Progress = 0
		j.Processed = 0
		j.Text = ""
		j.Completed = ""
		ok, e := s.save(j, old)
		if e != nil || !ok {
			writeError(w, &ResponseError{409, "Job changed"})
			return
		}
		write(w, 202, j)
		return
	}
	if r.Method == "DELETE" {
		cancelled := j.Status == "cancelled"
		if graph && (j.Status == "queued" || j.Status == "processing") {
			old := j.Status
			j.Status = "cancelled"
			j.Stage = "cancelled"
			j.Completed = nowISO()
			ok, x := s.save(j, old)
			if x != nil || !ok {
				writeError(w, conflict("Job changed"))
				return
			}
			cancelled = true
			s.mu.Lock()
			if cancel := s.cancel[id]; cancel != nil {
				cancel()
			}
			s.mu.Unlock()
			if old == "processing" {
				writeError(w, conflict("Cancellation requested; retry DELETE after the worker stops"))
				return
			}
		}
		s.mu.Lock()
		active := s.cancel[id] != nil
		s.mu.Unlock()
		if active || j.Status == "queued" || j.Status == "processing" {
			writeError(w, &ResponseError{409, "Cancel and await inactive job first"})
			return
		}
		res, e := s.s.store.db.Exec("DELETE FROM speech_jobs WHERE id=? AND status=?", id, j.Status)
		if e != nil {
			writeError(w, e)
			return
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			writeError(w, &ResponseError{409, "Job changed"})
			return
		}
		if graph {
			write(w, 200, Object{"messaging_product": "whatsapp", "id": id, "deleted": true, "cancelled": cancelled, "source_removed": j.SourceType == "upload", "source_retained": j.SourceType == "message"})
		} else {
			write(w, 200, Object{"id": id, "deleted": true, "sourceRemoved": j.SourceType == "upload", "sourceRetained": j.SourceType == "message"})
		}
		return
	}
	write(w, 200, j)
}
