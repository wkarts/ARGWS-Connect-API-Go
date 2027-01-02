package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"connect-api-go/internal/backup"
	"connect-api-go/internal/connect"
)

const backupPrefix = "/manager-api/v1/backups"
const backupMaxUpload = (1 << 40) + (1 << 30)

var backupID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// Runtime ownership stays with the main server process. During an explicit
// backup, reject new work, drain requests, close all workers/sockets without
// logout, take an exclusive snapshot, then reopen with the original config.
// Restore always targets a fresh blocked staging directory; never the live DB.
type backupManager struct {
	ctx         context.Context
	cancel      context.CancelFunc
	dir         string
	adminHash   [32]byte
	open        func() (*connect.Server, error)
	mu          sync.Mutex
	server      *connect.Server
	active      int
	maintenance bool
	closing     bool
	job         backupJob
	wg          sync.WaitGroup
	lost        chan struct{}
}
type backupJob struct {
	ID             string         `json:"id,omitempty"`
	Kind           string         `json:"kind,omitempty"`
	State          string         `json:"state"`
	Message        string         `json:"message,omitempty"`
	BackupID       string         `json:"backupId,omitempty"`
	RestoreID      string         `json:"restoreId,omitempty"`
	ActivationPlan string         `json:"activationPlan,omitempty"`
	Result         *backup.Result `json:"result,omitempty"`
}

func newBackupManager(ctx context.Context, dir, key string, server *connect.Server, reopen func() (*connect.Server, error)) *backupManager {
	ctx, cancel := context.WithCancel(ctx)
	m := &backupManager{ctx: ctx, cancel: cancel, dir: dir, adminHash: sha256.Sum256([]byte(key)), server: server, open: reopen, lost: make(chan struct{}, 1), job: backupJob{State: "idle"}}
	m.watch(server)
	return m
}
func (m *backupManager) watch(s *connect.Server) {
	if s.DatabaseLost() == nil {
		return
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		select {
		case <-m.ctx.Done():
			return
		case <-s.Done():
		case <-s.DatabaseLost():
		}
		select {
		case <-s.DatabaseLost():
		default:
			return
		}
		m.mu.Lock()
		current := m.server == s && !m.maintenance
		m.mu.Unlock()
		if current {
			select {
			case m.lost <- struct{}{}:
			default:
			}
		}
	}()
}
func (m *backupManager) DatabaseLost() <-chan struct{} { return m.lost }
func (m *backupManager) Close() error {
	m.mu.Lock()
	m.closing = true
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	m.mu.Lock()
	s := m.server
	m.server = nil
	m.mu.Unlock()
	if s != nil {
		return s.Close()
	}
	return nil
}
func backupJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func backupError(w http.ResponseWriter, code int, msg string) {
	backupJSON(w, code, map[string]any{"error": msg, "response": map[string]any{"message": []string{msg}}})
}
func backupSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	host, _, e := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	if e != nil || ip == nil {
		return false
	}
	h := r.Host
	if v, _, e := net.SplitHostPort(h); e == nil {
		h = v
	}
	h = strings.Trim(h, "[]")
	if ip.IsLoopback() && (h == "localhost" || (net.ParseIP(h) != nil && net.ParseIP(h).IsLoopback())) && r.Header.Get("Forwarded") == "" && r.Header.Get("X-Forwarded-Proto") == "" && r.Header.Get("X-Forwarded-For") == "" {
		return true
	}
	// Never trust a forwarded protocol from arbitrary peers. Operator must
	// configure the exact directly-connected proxy IP, not a wildcard.
	if r.Header.Get("X-Forwarded-Proto") != "https" {
		return false
	}
	for _, raw := range strings.Split(os.Getenv("CONNECT_BACKUP_TRUSTED_PROXY_IPS"), ",") {
		p := net.ParseIP(strings.TrimSpace(raw))
		if p != nil && p.Equal(ip) {
			return true
		}
	}
	return false
}
func (m *backupManager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == backupPrefix || strings.HasPrefix(r.URL.Path, backupPrefix+"/") {
		m.handle(w, r)
		return
	}
	m.mu.Lock()
	if m.maintenance || m.closing || m.server == nil {
		m.mu.Unlock()
		backupError(w, 503, "Manutenção de backup em andamento ou serviço indisponível.")
		return
	}
	s := m.server
	m.active++
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.active--; m.mu.Unlock() }()
	s.ServeHTTP(w, r)
}
func randomBackupID() (string, error) {
	var b [16]byte
	_, e := rand.Read(b[:])
	return hex.EncodeToString(b[:]), e
}
func (m *backupManager) privateDir(name string) (string, error) {
	path := filepath.Join(m.dir, name)
	if e := connect.CreatePrivateBackupDirectory(path); e != nil && !os.IsExist(e) {
		return "", errors.New("diretório protegido indisponível")
	}
	st, e := os.Lstat(path)
	if e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("diretório de backup inválido")
	}
	return path, nil
}
func (m *backupManager) archivePath(id string) (string, error) {
	if !backupID.MatchString(id) {
		return "", errors.New("identificador inválido")
	}
	d, e := m.privateDir("backups")
	if e != nil {
		return "", e
	}
	return filepath.Join(d, id+".connectbak"), nil
}
func backupFile(p string) (*os.File, error) {
	st, e := os.Lstat(p)
	if e != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > backupMaxUpload {
		return nil, errors.New("arquivo indisponível")
	}
	f, e := os.Open(p)
	if e != nil {
		return nil, e
	}
	info, e := f.Stat()
	if e != nil || !os.SameFile(st, info) {
		f.Close()
		return nil, errors.New("arquivo alterado")
	}
	return f, nil
}

type backupRequest struct {
	Passphrase   string `json:"passphrase"`
	Confirmation string `json:"confirmation"`
}

func parseBackupRequest(w http.ResponseWriter, r *http.Request) ([]byte, string, error) {
	var b backupRequest
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(&b); e != nil || d.Decode(new(any)) != io.EOF {
		return nil, "", errors.New("solicitação inválida")
	}
	if len(b.Passphrase) < 16 || len(b.Passphrase) > 1024 {
		return nil, "", errors.New("senha de backup deve ter pelo menos 16 bytes")
	}
	return []byte(b.Passphrase), b.Confirmation, nil
}
func (m *backupManager) handle(w http.ResponseWriter, r *http.Request) {
	h := sha256.Sum256([]byte(r.Header.Get("apikey")))
	if subtle.ConstantTimeCompare(h[:], m.adminHash[:]) != 1 {
		backupError(w, 403, "Acesso administrativo necessário.")
		return
	}
	if !backupSecure(r) {
		backupError(w, 403, "Use HTTPS direto, loopback ou proxy HTTPS explicitamente autorizado.")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, backupPrefix)
	if path == "" && r.Method == "GET" {
		dir, e := m.privateDir("backups")
		if e != nil {
			backupError(w, 503, "Diretório de backup indisponível.")
			return
		}
		entries, e := os.ReadDir(dir)
		if e != nil {
			backupError(w, 503, "Não foi possível consultar backups.")
			return
		}
		files := []map[string]any{}
		for _, entry := range entries {
			id := strings.TrimSuffix(entry.Name(), ".connectbak")
			if !strings.HasSuffix(entry.Name(), ".connectbak") || !backupID.MatchString(id) || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			info, e := entry.Info()
			if e == nil && info.Mode().IsRegular() {
				files = append(files, map[string]any{"id": id, "bytes": info.Size(), "createdAt": info.ModTime().UTC().Format(time.RFC3339)})
			}
		}
		m.mu.Lock()
		j := m.job
		m.mu.Unlock()
		backupJSON(w, 200, map[string]any{"files": files, "job": j})
		return
	}
	if path == "/upload" && r.Method == "POST" {
		_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
		m.upload(w, r)
		return
	}
	if path == "" && r.Method == "POST" {
		m.start(w, r, "create", "")
		return
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) != 2 || !backupID.MatchString(parts[0]) {
		backupError(w, 404, "Operação de backup desconhecida.")
		return
	}
	if r.Method == "POST" && (parts[1] == "verify" || parts[1] == "restore") {
		m.start(w, r, parts[1], parts[0])
		return
	}
	if r.Method == "GET" && parts[1] == "download" {
		p, e := m.archivePath(parts[0])
		if e != nil {
			backupError(w, 404, "Backup não encontrado.")
			return
		}
		f, e := backupFile(p)
		if e != nil {
			backupError(w, 404, "Backup não encontrado.")
			return
		}
		defer f.Close()
		st, _ := f.Stat()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="connect-go-`+parts[0]+`.connectbak"`)
		w.Header().Set("Cache-Control", "no-store")
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		http.ServeContent(w, r, parts[0]+".connectbak", st.ModTime(), f)
		return
	}
	backupError(w, 405, "Operação de backup indisponível.")
}
func (m *backupManager) upload(w http.ResponseWriter, r *http.Request) {
	if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/octet-stream" {
		backupError(w, 400, "Envie um arquivo Go .connectbak criptografado.")
		return
	}
	// One job/upload at a time, so a browser cannot pile up disk copies.
	m.mu.Lock()
	if m.closing || m.job.State == "running" {
		m.mu.Unlock()
		backupError(w, 409, "Já existe uma operação em andamento.")
		return
	}
	id, e := randomBackupID()
	if e != nil {
		m.mu.Unlock()
		backupError(w, 500, "Não foi possível identificar o arquivo.")
		return
	}
	m.job = backupJob{ID: id, Kind: "upload", State: "running"}
	m.mu.Unlock()
	finish := func(state, msg string) {
		m.mu.Lock()
		m.job = backupJob{ID: id, Kind: "upload", State: state, Message: msg, BackupID: id}
		m.mu.Unlock()
	}
	p, e := m.archivePath(id)
	if e != nil {
		finish("failed", "Diretório indisponível.")
		backupError(w, 503, "Diretório indisponível.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, backupMaxUpload)
	header := make([]byte, len(backup.Magic))
	if _, e = io.ReadFull(r.Body, header); e != nil || !bytes.Equal(header, []byte(backup.Magic)) {
		finish("failed", "Formato não suportado.")
		backupError(w, 400, "Formato Go não reconhecido. Para backup Node.js, use a etapa de migração offline.")
		return
	}
	f, e := os.OpenFile(p+".partial", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		finish("failed", "Arquivo indisponível.")
		backupError(w, 503, "Arquivo indisponível.")
		return
	}
	defer os.Remove(p + ".partial")
	if _, e = f.Write(header); e == nil {
		_, e = io.Copy(f, r.Body)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = os.Rename(p+".partial", p)
	}
	if e != nil {
		finish("failed", "Upload não concluído.")
		backupError(w, 400, "Upload não concluído.")
		return
	}
	finish("complete", "Arquivo recebido; execute a verificação com a senha.")
	backupJSON(w, 201, map[string]string{"id": id})
}
func (m *backupManager) start(w http.ResponseWriter, r *http.Request, kind, id string) {
	if kind=="create"||kind=="restore" { if e:=connect.ValidatePortableBackupSupported(m.dir);e!=nil{backupError(w,409,e.Error());return} }
	pass, confirm, e := parseBackupRequest(w, r)
	if e != nil {
		backupError(w, 400, e.Error())
		return
	}
	expected := map[string]string{"create": "CRIAR BACKUP COM MANUTENCAO", "verify": "VERIFICAR BACKUP", "restore": "RESTAURAR EM AREA ISOLADA"}[kind]
	if confirm != expected {
		clear(pass)
		backupError(w, 400, "Confirmação explícita necessária.")
		return
	}
	jobID, e := randomBackupID()
	if e != nil {
		clear(pass)
		backupError(w, 500, "Não foi possível identificar a operação.")
		return
	}
	m.mu.Lock()
	if m.closing || m.job.State == "running" || m.server == nil {
		m.mu.Unlock()
		clear(pass)
		backupError(w, 409, "Já existe uma operação em andamento ou o serviço está indisponível.")
		return
	}
	m.job = backupJob{ID: jobID, Kind: kind, State: "running", BackupID: id, Message: "Preparando operação."}
	if kind == "create" {
		m.maintenance = true
	}
	m.wg.Add(1)
	m.mu.Unlock()
	go m.runJob(jobID, kind, id, pass)
	backupJSON(w, 202, map[string]string{"jobId": jobID})
}
func (m *backupManager) runJob(jobID, kind, id string, pass []byte) {
	defer m.wg.Done()
	defer clear(pass)
	j := backupJob{ID: jobID, Kind: kind, State: "failed", BackupID: id, Message: "Não foi possível concluir a operação."}
	defer func() { m.mu.Lock(); m.job = j; m.maintenance = false; m.mu.Unlock() }()
	if kind == "create" {
		// Do not force close an in-flight request or duplicate a send. A
		// long-lived socket blocks backup until the operator closes clients.
		timer := time.NewTimer(20 * time.Second)
		defer timer.Stop()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			m.mu.Lock()
			count, closing := m.active, m.closing
			m.mu.Unlock()
			if closing || m.ctx.Err() != nil {
				return
			}
			if count == 0 {
				break
			}
			select {
			case <-timer.C:
				j.Message = "Há conexões ou requisições ativas. Feche-as antes de tentar novamente."
				return
			case <-tick.C:
			case <-m.ctx.Done():
				return
			}
		}
		m.mu.Lock()
		s := m.server
		m.server = nil
		m.mu.Unlock()
		// All ordinary handlers drained; close protocol engines without logout.
		closeErr := s.Close()
		defer func() {
			if m.ctx.Err() != nil {
				return
			}
			reopened, e := m.open()
			if e != nil {
				j.Message += " O serviço não pôde reabrir automaticamente; reinicie a instalação."
				return
			}
			m.mu.Lock()
			if m.closing {
				m.mu.Unlock()
				_ = reopened.Close()
				return
			}
			m.server = reopened
			m.watch(reopened)
			m.mu.Unlock()
		}()
		if closeErr != nil {
			j.Message = "Não foi possível estabilizar o armazenamento."
			return
		}
		j.BackupID = jobID
		p, e := m.archivePath(jobID)
		if e != nil {
			return
		}
		f, e := os.OpenFile(p+".partial", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return
		}
		defer os.Remove(p + ".partial")
		result, e := connect.CreatePortableBackup(m.ctx, m.dir, f, pass)
		if e == nil {
			e = f.Sync()
		}
		ce := f.Close()
		if e == nil {
			e = ce
		}
		if e != nil {
			var response *connect.ResponseError
			if errors.As(e, &response) {
				j.Message = response.Message
			}
			return
		}
		verified, e := backupFile(p + ".partial")
		if e != nil {
			return
		}
		check, e := backup.Read(m.ctx, verified, pass, "")
		verified.Close()
		if e != nil || check != result {
			return
		}
		if e = os.Rename(p+".partial", p); e != nil {
			return
		}
		j.Result = &result
		j.State = "complete"
		j.Message = "Backup criptografado e verificado."
		return
	}
	p, e := m.archivePath(id)
	if e != nil {
		return
	}
	f, e := backupFile(p)
	if e != nil {
		return
	}
	defer f.Close()
	if kind == "verify" {
		result, e := backup.Read(m.ctx, f, pass, "")
		if e != nil {
			j.Message = "Arquivo inválido, incompleto ou senha incorreta."
			return
		}
		j.Result = &result
		j.State = "complete"
		j.Message = "Integridade do backup confirmada."
		return
	}
	root, e := m.privateDir("restores")
	if e != nil {
		return
	}
	stage := filepath.Join(root, jobID)
	if e = connect.CreatePrivateBackupDirectory(stage); e != nil {
		return
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(stage)
		}
	}()
	result, plan, e := connect.RestorePortableBackup(m.ctx, f, pass, stage)
	if e != nil {
		j.Message = "Restauração não pôde ser validada. A instalação ativa foi preservada."
		return
	}
	ok = true
	j.Result = &result
	j.RestoreID = jobID
	j.ActivationPlan = plan
	j.State = "complete"
	j.Message = "Restauração validada em área isolada, bloqueada para ativação até o corte explícito."
}
