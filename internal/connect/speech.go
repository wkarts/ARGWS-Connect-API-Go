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
	s                *Server
	recognize        recognizer
	mu               sync.Mutex
	cancel           map[string]context.CancelFunc
	admit            chan struct{}
	admissionMu      sync.Mutex
	providerCooldown time.Time
	catalogDiscover  func(context.Context) (SpeechCatalog, error)
	lastSuccess      string
	lastFailure      string
	lastReadiness    string
	catalogMu        sync.Mutex
	catalogLast      time.Time
	catalogCached    *SpeechCatalog
}

func newSpeech(s *Server) *SpeechService {
	return &SpeechService{s: s, recognize: cloudRecognize, cancel: map[string]context.CancelFunc{}, admit: make(chan struct{}, speechUploadSlots()), catalogDiscover: DiscoverSpeechCatalog}
}
func nowISO() string { return time.Now().UTC().Format(time.RFC3339Nano) }

type speechReadiness struct {
	enabled, credential, ffmpeg bool
	provider, model, reason     string
}

func inspectSpeechConfig() speechReadiness {
	flag := os.Getenv("SPEECH_ENABLED")
	if flag == "" {
		flag = os.Getenv("TRANSCRIPTION_ENABLED")
	}
	c := speechReadiness{enabled: strings.TrimSpace(flag) == "" || strings.EqualFold(strings.TrimSpace(flag), "true")}
	c.provider = strings.ToLower(strings.TrimSpace(os.Getenv("SPEECH_PROVIDER")))
	c.model = strings.TrimSpace(os.Getenv("SPEECH_MODEL"))
	if c.provider == "" {
		c.provider = "openai"
	}
	if c.model == "" {
		if c.provider == "google" {
			c.model = "latest_long"
		} else {
			c.model = "gpt-transcribe"
		}
	}
	_, ff := exec.LookPath(ffmpegExecutable())
	c.ffmpeg = ff == nil
	switch c.provider {
	case "openai":
		c.credential = strings.TrimSpace(os.Getenv("SPEECH_OPENAI_API_KEY")) != ""
	case "google":
		creds, e := googleCredentials()
		if e == nil {
			_, e = googleSigningKey(creds)
		}
		c.credential = e == nil
	}
	switch {
	case !c.enabled:
		c.reason = "SPEECH_DISABLED"
	case c.provider != "openai" && c.provider != "google":
		c.reason = "SPEECH_PROVIDER_INVALID"
	case !c.credential && c.provider == "openai":
		c.reason = "SPEECH_OPENAI_CREDENTIAL_MISSING"
	case !c.credential && c.provider == "google":
		c.reason = "SPEECH_GOOGLE_CREDENTIAL_INVALID"
	case !c.ffmpeg:
		c.reason = "SPEECH_FFMPEG_MISSING"
	}
	return c
}
func speechDefaultLanguage() string {
	v := strings.TrimSpace(os.Getenv("SPEECH_LANGUAGE"))
	if v == "" {
		return "pt-BR"
	}
	return v
}
func speechConfig() (bool, string, string, bool) {
	c := inspectSpeechConfig()
	return c.enabled, c.provider, c.model, c.reason == ""
}
func speechReadinessMessage(code string) string {
	switch code {
	case "SPEECH_DISABLED":
		return "Transcrição desativada nesta instalação."
	case "SPEECH_PROVIDER_INVALID":
		return "Selecione OpenAI ou Google no configurador."
	case "SPEECH_OPENAI_CREDENTIAL_MISSING":
		return "Configure a chave OpenAI no configurador ou SPEECH_OPENAI_API_KEY e reinicie o serviço."
	case "SPEECH_GOOGLE_CREDENTIAL_INVALID":
		return "Configure o JSON válido da conta de serviço Google e reinicie o serviço."
	case "SPEECH_FFMPEG_MISSING":
		return "FFmpeg não foi encontrado. Verifique a instalação e reinicie o serviço."
	}
	return "Transcrição disponível sob demanda; a conexão com o provedor só é confirmada durante um trabalho."
}

// Only emit fixed technical codes. Never include arbitrary errors, names, audio,
// text or credential material. Deduplicate repeated health polls.
func (s *SpeechService) recordSpeechReadiness(c speechReadiness) {
	provider := c.provider
	if provider != "openai" && provider != "google" {
		provider = "unknown"
	}
	code := c.reason
	if code == "" {
		code = "CONFIGURED"
	}
	key := provider + ":" + code
	s.mu.Lock()
	changed := s.lastReadiness != key
	if changed {
		s.lastReadiness = key
	}
	s.mu.Unlock()
	if changed && s.s.diagnostics != nil {
		level := "info"
		if c.reason != "" && c.enabled {
			level = "warn"
		}
		s.s.diagnostics.record(level, "speech", "speech.configuration", "Estado da configuração de transcrição", Object{"details": Object{"provider": provider, "reason": code, "ffmpegAvailable": c.ffmpeg, "credentialConfigured": c.credential, "enabled": c.enabled}})
	}
}
func speechFailureReason(e error) (string, string) {
	if errors.Is(e, context.DeadlineExceeded) {
		return "SPEECH_TIMEOUT", "Tempo de processamento esgotado. Confira o trabalho antes de tentar novamente."
	}
	if errors.Is(e, context.Canceled) {
		return "SPEECH_INTERRUPTED", "Processamento interrompido."
	}
	switch e.Error() {
	case "CLOUD_CREDENTIALS":
		return "CLOUD_CREDENTIALS", "Credencial do provedor ausente ou inválida."
	case "CLOUD_HTTP_401", "CLOUD_HTTP_403":
		return e.Error(), "Credencial rejeitada ou sem permissão no provedor."
	case "CLOUD_HTTP_429":
		return "CLOUD_HTTP_429", "O provedor limitou as solicitações ou a cota. Confira a conta antes de tentar novamente."
	case "SPEECH_LANGUAGE_INVALID":
		return e.Error(), "Idioma inválido. Selecione um código no Configurador: por exemplo, pt para OpenAI ou pt-BR para Google."
	case "CLOUD_LANGUAGE_REJECTED":
		return e.Error(), "O provedor rejeitou o idioma. Confira os idiomas do modelo no Configurador."
	case "CLOUD_MODEL_REJECTED":
		return e.Error(), "O provedor rejeitou o modelo ou não o disponibilizou para esta credencial. Confira o modelo no Configurador."
	case "CLOUD_AUDIO_REJECTED":
		return e.Error(), "O provedor rejeitou o arquivo de áudio enviado após a conversão para WAV."
	case "CLOUD_HTTP_400", "CLOUD_HTTP_404", "CLOUD_HTTP_422":
		return e.Error(), "O provedor rejeitou o modelo, idioma ou formato do áudio. Confira a configuração."
	case "CLOUD_NETWORK":
		return "CLOUD_NETWORK", "Não foi possível comunicar com o provedor de transcrição."
	case "CLOUD_RESPONSE":
		return "CLOUD_RESPONSE", "Resposta de transcrição inválida do provedor."
	case "INVALID_AUDIO":
		return "INVALID_AUDIO", "Não foi possível decodificar áudio neste arquivo. Confira o formato, se há uma faixa de áudio e se o arquivo está íntegro."
	case "EMPTY_AUDIO":
		return "EMPTY_AUDIO", "O arquivo não contém amostras de áudio. Grave novamente ou confira o arquivo."
	case "AUDIO_DECODED_LIMIT":
		return "AUDIO_DECODED_LIMIT", "O áudio decodificado excede a capacidade temporária configurada desta instalação. Amplie TRANSCRIPTION_MAX_DECODED_BYTES e o espaço disponível."
	case "AUDIO_TEMP_STORAGE":
		return "AUDIO_TEMP_STORAGE", "Não foi possível gravar ou ler a área temporária de áudio. Verifique o espaço em disco e as permissões."
	case "AUDIO_NORMALIZATION_TIMEOUT":
		return "AUDIO_NORMALIZATION_TIMEOUT", "Tempo de decodificação esgotado. Confira o formato ou amplie TRANSCRIPTION_NORMALIZE_TIMEOUT_SECONDS."
	case "AUDIO_DURATION_LIMIT":
		return "AUDIO_DURATION_LIMIT", "A duração do áudio excede a política configurada nesta instalação."
	case "CLOUD_PROVIDER":
		return "CLOUD_PROVIDER", "Provedor de transcrição inválido."
	}
	// A numeric HTTP status is safe, but arbitrary provider errors are not.
	if e.Error() == "CLOUD_HTTP_500" || e.Error() == "CLOUD_HTTP_502" || e.Error() == "CLOUD_HTTP_503" || e.Error() == "CLOUD_HTTP_504" {
		return e.Error(), "O provedor está temporariamente indisponível."
	}
	return "TRANSCRIPTION_FAILED", "Falha no processamento do áudio. Confira o diagnóstico e a configuração."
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
	c := inspectSpeechConfig()
	s.recordSpeechReadiness(c)
	enabled, p, m, configured := c.enabled, c.provider, c.model, c.reason == ""
	dictation := nativeDefaultEnabled("DICTATION_ENABLED")
	var queued, processing, dq, dp int
	_ = s.s.store.db.QueryRow("SELECT count(*) FROM speech_jobs WHERE status='queued' AND mode='transcription' AND (?='' OR instance_id=?)", scope, scope).Scan(&queued)
	_ = s.s.store.db.QueryRow("SELECT count(*) FROM speech_jobs WHERE status='processing' AND mode='transcription' AND (?='' OR instance_id=?)", scope, scope).Scan(&processing)
	_ = s.s.store.db.QueryRow("SELECT count(*) FROM speech_jobs WHERE status='queued' AND mode='dictation' AND (?='' OR instance_id=?)", scope, scope).Scan(&dq)
	_ = s.s.store.db.QueryRow("SELECT count(*) FROM speech_jobs WHERE status='processing' AND mode='dictation' AND (?='' OR instance_id=?)", scope, scope).Scan(&dp)
	s.mu.Lock()
	success, failure := s.lastSuccess, s.lastFailure
	s.mu.Unlock()
	ready := configured && success != "" && failure == ""
	state := "offline"
	if !enabled {
		state = "disabled"
	}
	if configured {
		state = "warming"
		if ready {
			state = "ready"
		}
		if processing+dp > 0 {
			state = "busy"
		}
	}
	var pendingBytes, storedBytes int64
	capacityOK := s.s.store.db.QueryRow("SELECT coalesce(sum(CASE WHEN status IN ('queued','processing') THEN length(audio) ELSE 0 END),0),coalesce(sum(length(audio)),0) FROM speech_jobs").Scan(&pendingBytes, &storedBytes) == nil
	capacityOK = capacityOK && pendingBytes < speechPendingBudget() && storedBytes < speechStorageBudget()
	if configured && !capacityOK {
		state = "capacity_exhausted"
	}
	return Object{"enabled": enabled, "dictationEnabled": dictation, "provider": p, "model": m, "language": speechDefaultLanguage(), "configurationReason": c.reason, "configurationMessage": speechReadinessMessage(c.reason), "credentialConfigured": c.credential, "ffmpegAvailable": c.ffmpeg, "brokerRequired": false, "lastFailureCode": failure, "recognitionVerified": ready, "engine": "cloud:" + p, "modelRevision": "cloud:" + p + ":" + m, "processAlive": true, "connected": configured, "brokerConnected": false, "queueBackend": s.s.store.db.provider(), "modelVerified": configured, "engineReady": ready, "workerReady": ready, "dictationWorkerReady": ready && dictation, "acceptingJobs": configured && capacityOK, "capabilities": Object{"dictation": configured && dictation, "transcription": configured}, "state": state, "queuedJobs": queued, "processingJobs": processing, "dictationQueuedJobs": dq, "dictationProcessingJobs": dp, "pendingLimit": 0, "instancePendingLimit": 0, "globalConcurrency": speechWorkerCount(), "pendingAudioBytes": pendingBytes, "pendingAudioBytesLimit": speechPendingBudget(), "storedAudioBytes": storedBytes, "storedAudioBytesLimit": speechStorageBudget(), "activeAudioBytesLimit": speechActiveBudget(), "maxUploadBytes": speechUploadLimit("transcription"), "maxDictationBytes": speechUploadLimit("dictation"), "maxDurationSeconds": speechDurationLimit("transcription"), "maxDecodedBytes": speechDecodedLimit(), "lastSuccessfulInferenceAt": success, "allowRemoteModels": false, "modelDownload": Object{"available": false, "installed": false, "status": "unavailable"}}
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
	if mode == "dictation" && !nativeDefaultEnabled("DICTATION_ENABLED") {
		writeError(w, &ResponseError{409, "Dictation disabled"})
		return
	}
	c := inspectSpeechConfig()
	s.recordSpeechReadiness(c)
	enabled, p, m, configured := c.enabled, c.provider, c.model, c.reason == ""
	if !enabled {
		writeError(w, &ResponseError{409, "Speech disabled"})
		return
	}
	if !configured {
		writeError(w, &ResponseError{503, speechReadinessMessage(c.reason)})
		return
	}
	select {
	case s.admit <- struct{}{}:
		defer func() { <-s.admit }()
	case <-r.Context().Done():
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
		limit := speechUploadLimit(mode)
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
		if e != nil {
			writeError(w, bad("Não foi possível ler o arquivo de áudio."))
			return
		}
		if len(audio) == 0 {
			writeError(w, bad("O arquivo de áudio está vazio."))
			return
		}
		if int64(len(audio)) > limit {
			writeError(w, &ResponseError{413, "O áudio excede a capacidade de upload configurada."})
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
		language = speechDefaultLanguage()
	}
	if p == "google" && strings.EqualFold(language, "auto") {
		writeError(w, bad("Google Speech V1 requer um idioma; selecione um código de idioma compatível."))
		return
	}
	if _, ok := normalizedSpeechLanguage(p, m, language); !ok {
		_, message := speechFailureReason(errors.New("SPEECH_LANGUAGE_INVALID"))
		writeError(w, bad(message))
		return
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
		if e != nil {
			writeError(w, &ResponseError{502, "Source audio unavailable"})
			return
		}
		if len(audio) == 0 {
			writeError(w, bad("O áudio de origem está vazio."))
			return
		}
		if int64(len(audio)) > speechUploadLimit(mode) {
			writeError(w, &ResponseError{413, "O áudio de origem excede a capacidade de upload configurada."})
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
	s.admissionMu.Lock()
	defer s.admissionMu.Unlock()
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
	var stored int64
	var allStored int64
	if e = tx.QueryRow("SELECT coalesce(sum(length(audio)),0) FROM speech_jobs").Scan(&allStored); e != nil {
		writeError(w, e)
		return
	}
	if allStored+int64(len(audio)) > speechStorageBudget() {
		writeError(w, &ResponseError{429, "Speech storage capacity exhausted"})
		return
	}
	if e = tx.QueryRow("SELECT coalesce(sum(length(audio)),0) FROM speech_jobs WHERE status IN ('queued','processing')").Scan(&stored); e != nil {
		writeError(w, e)
		return
	}
	if stored+int64(len(audio)) > speechPendingBudget() {
		w.Header().Set("Retry-After", "15")
		writeError(w, &ResponseError{429, "Speech pending audio storage capacity exhausted"})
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
	if s.s.diagnostics != nil {
		s.s.diagnostics.record("info", "speech", "speech.queued", "Trabalho de voz aceito", Object{"instanceId": j.InstanceID, "details": Object{"provider": j.Provider, "mode": j.Mode, "sourceType": j.SourceType}})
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
	if e := cleanSpeechSpool(s.s.dataDir); e != nil {
		if s.s.diagnostics != nil {
			s.s.diagnostics.record("warn", "speech", "speech.spool_recovery", "Área temporária de voz indisponível", Object{"details": Object{"reason": "AUDIO_TEMP_STORAGE"}})
		}
	}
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
	workers := speechWorkerCount()
	done := make(chan int64, workers)
	var running sync.WaitGroup
	defer running.Wait()
	active := 0
	var activeBytes int64
	for {
		select {
		case <-s.s.ctx.Done():
			return
		case size := <-done:
			active--
			activeBytes -= size
		case <-tick.C:
		}
		if time.Since(lastCleanup) > time.Hour {
			lastCleanup = time.Now()
			_, _ = s.s.store.db.Exec("UPDATE speech_jobs SET audio=NULL WHERE status NOT IN ('queued','processing') AND ((mode='dictation' AND updated<?) OR (mode='transcription' AND updated<?))", time.Now().Add(-5*time.Minute).Unix(), time.Now().Add(-30*24*time.Hour).Unix())
		}
		for active < workers && s.s.ctx.Err() == nil {
			_, provider, model, ready := speechConfig()
			if !ready {
				break
			}
			s.mu.Lock()
			paused := time.Now().Before(s.providerCooldown)
			s.mu.Unlock()
			if paused {
				break
			}
			var raw string
			var size int64
			if s.s.store.db.QueryRow("SELECT body,coalesce(length(audio),0) FROM speech_jobs WHERE status='queued' ORDER BY created,id LIMIT 1").Scan(&raw, &size) != nil {
				break
			}
			if size < 0 || active > 0 && size+activeBytes > speechActiveBudget() {
				break
			}
			var j SpeechJob
			if json.Unmarshal([]byte(raw), &j) != nil {
				break
			}
			if j.Provider != provider || j.Model != model {
				j.Status = "failed"
				j.Stage = "failed"
				j.ErrorCode = "MODEL_CHANGED"
				j.ErrorMessage = "Configured provider/model changed"
				ok, e := s.save(j, "queued")
				if e != nil || !ok {
					break
				}
				continue
			}
			var audio []byte
			if e := s.s.store.db.QueryRow("SELECT audio FROM speech_jobs WHERE id=? AND status='queued'", j.ID).Scan(&audio); e != nil {
				break
			}
			if int64(len(audio)) != size {
				break
			}
			var ctx context.Context
			var cancel context.CancelFunc
			if j.Mode == "dictation" {
				ctx, cancel = context.WithTimeout(s.s.ctx, 2*time.Minute)
			} else {
				ctx, cancel = context.WithCancel(s.s.ctx)
			}
			j.Status = "processing"
			j.Stage = "normalizing"
			j.Attempts++
			j.Started = nowISO()
			// Dispatcher is the single claiming goroutine. Register ownership
			// while claiming so cancellation/retry cannot race a new generation.
			s.mu.Lock()
			ok, e := s.claimSpeech(j, raw)
			if e != nil || !ok {
				s.mu.Unlock()
				cancel()
				break
			}
			s.cancel[j.ID] = cancel
			recognize := s.recognize
			s.mu.Unlock()
			active++
			activeBytes += size
			running.Add(1)
			go func(ctx context.Context, cancel context.CancelFunc, j SpeechJob, data []byte, size int64, r recognizer) {
				defer running.Done()
				defer func() { done <- size }()
				s.processClaimedSpeech(ctx, cancel, j, data, r)
			}(ctx, cancel, j, audio, size, recognize)
		}
	}
}

// Comparing the original body prevents a stale queued generation from
// overwriting a cancel/retry cycle that happened between SELECT and claim.
func (s *SpeechService) claimSpeech(j SpeechJob, oldBody string) (bool, error) {
	j.Updated = nowISO()
	b, e := json.Marshal(j)
	if e != nil {
		return false, e
	}
	r, e := s.s.store.db.Exec("UPDATE speech_jobs SET body=?,status='processing',updated=? WHERE id=? AND status='queued' AND body=?", string(b), time.Now().Unix(), j.ID, oldBody)
	if e != nil {
		return false, e
	}
	n, e := r.RowsAffected()
	return n == 1, e
}

func (s *SpeechService) processClaimedSpeech(ctx context.Context, cancel context.CancelFunc, j SpeechJob, audio []byte, recognize recognizer) {
	defer func() { cancel(); s.mu.Lock(); delete(s.cancel, j.ID); s.mu.Unlock() }()
	// Cancellation between the claim and cancel-map insertion is still observed here.
	if latest, e := s.get(j.InstanceID, j.ID, j.Mode); e != nil || latest.Status != "processing" {
		cancel()
	}
	text, duration, e := transcribeAudioInSpool(ctx, s.s.dataDir, audio, j.Mode, j.Provider, j.Model, j.Language, recognize, func(done, total int) {
		j.Stage = "transcribing"
		j.Processed = done
		j.Duration = total
		j.DurationKnown = true
		if total > 0 {
			j.Progress = int(int64(done) * 99 / int64(total))
		}
		_, _ = s.save(j, "processing")
	})
	cancel()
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
		j.ErrorCode, j.ErrorMessage = speechFailureReason(e)
		if j.ErrorCode == "CLOUD_HTTP_429" {
			s.mu.Lock()
			s.providerCooldown = time.Now().Add(15 * time.Second)
			s.mu.Unlock()
		}
	}
	ok, _ := s.save(j, "processing")
	if ok {
		s.mu.Lock()
		if e == nil {
			s.lastSuccess = j.Completed
			s.lastFailure = ""
		} else {
			s.lastFailure = j.ErrorCode
		}
		s.mu.Unlock()
		if s.s.diagnostics != nil {
			level, code := "info", "speech.completed"
			if e != nil {
				level, code = "warn", "speech.failed"
			}
			s.s.diagnostics.record(level, "speech", code, "Resultado técnico de voz", Object{"instanceId": j.InstanceID, "details": Object{"provider": j.Provider, "mode": j.Mode, "reason": j.ErrorCode, "durationMs": j.Duration}})
		}
	}
	// Dictation sources are short-lived; result remains readable.
	if ok && j.Mode == "dictation" {
		_, _ = s.s.store.db.Exec("UPDATE speech_jobs SET audio=NULL WHERE id=?", j.ID)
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
		s.admissionMu.Lock()
		defer s.admissionMu.Unlock()
		var pending int64
		if e = s.s.store.db.QueryRow("SELECT coalesce(sum(length(audio)),0) FROM speech_jobs WHERE status IN ('queued','processing')").Scan(&pending); e != nil {
			writeError(w, e)
			return
		}
		if pending+int64(size) > speechPendingBudget() {
			w.Header().Set("Retry-After", "15")
			writeError(w, &ResponseError{429, "Speech pending audio storage capacity exhausted"})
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
