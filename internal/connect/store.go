package connect

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	"os"
	"path/filepath"
	"time"
)

type Store struct {
	db  *portableDB
	box cipher.AEAD
}

func OpenStore(dir string) (*Store, error) {
	if e := refuseIncompleteStorage(dir); e != nil {
		return nil, e
	}
	return openStoreWithOptions(dir, databaseOptions{provider: "sqlite"})
}
func openStoreConfigured(dir string) (*Store, error) {
	if e := refuseIncompleteStorage(dir); e != nil {
		return nil, e
	}
	o, e := databaseOptionsFromEnvironment()
	if e != nil {
		return nil, e
	}
	return openStoreWithOptions(dir, o)
}
func openStoreWithOptions(dir string, o databaseOptions) (*Store, error) {
	if o.provider != "sqlite" && o.provider != "postgresql" && o.provider != "mysql" {
		return nil, errors.New("unsupported database backend")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	pg := o.provider == "postgresql"
	remote := pg || o.provider == "mysql"
	marker, err := markerFor(dir, remote)
	if err != nil {
		return nil, err
	}
	var key []byte
	if marker != "" {
		key, err = os.ReadFile(filepath.Join(dir, "token.key"))
		if err != nil || len(key) != 32 {
			return nil, errors.New("external database installation requires its original token encryption key")
		}
	} else {
		key, err = loadKey(filepath.Join(dir, "token.key"))
	}
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	box, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	var db *portableDB
	path := filepath.Join(dir, "connect.db")
	if pg {
		db, _, err = openPostgres(dir, o, key, marker)
	} else if o.provider == "mysql" {
		db, _, err = openMySQL(dir, o, key, marker)
	} else {
		var native *sql.DB
		native, err = sql.Open("sqlite3", "file:"+path+"?_foreign_keys=on&_journal_mode=WAL&_busy_timeout=5000")
		if err == nil {
			native.SetMaxOpenConns(1)
			db = &portableDB{DB: native}
		}
	}
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, box: box}
	if err = s.init(); err != nil {
		db.Close()
		if o.provider == "mysql" {
			return nil, err
		}
		if remote {
			return nil, errors.New("external database schema initialization failed")
		}
		return nil, err
	}
	if !remote {
		if err = os.Chmod(path, 0600); err != nil {
			db.Close()
			return nil, err
		}
	}
	return s, nil
}

const applicationSchemaDDL = `
CREATE TABLE IF NOT EXISTS storage_executions(id TEXT PRIMARY KEY,ts INTEGER NOT NULL,body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS diagnostic_events(seq INTEGER PRIMARY KEY AUTOINCREMENT,ts INTEGER NOT NULL,level TEXT NOT NULL,category TEXT NOT NULL,code TEXT NOT NULL,trace TEXT NOT NULL,call TEXT NOT NULL,instance TEXT NOT NULL,body TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS diagnostic_ts ON diagnostic_events(ts);
CREATE TABLE IF NOT EXISTS speech_jobs(id TEXT PRIMARY KEY,instance_id TEXT NOT NULL,mode TEXT NOT NULL,status TEXT NOT NULL,idem TEXT NOT NULL,fingerprint TEXT NOT NULL,created INTEGER NOT NULL,updated INTEGER NOT NULL,body TEXT NOT NULL,audio BLOB,UNIQUE(instance_id,mode,idem));
CREATE INDEX IF NOT EXISTS speech_queue ON speech_jobs(status,created);
CREATE TABLE IF NOT EXISTS manager_settings(key TEXT PRIMARY KEY,version INTEGER NOT NULL,body TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS instances(id TEXT PRIMARY KEY,name TEXT UNIQUE NOT NULL,integration TEXT NOT NULL,number TEXT NOT NULL,token_hash TEXT UNIQUE NOT NULL,token_cipher TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,owner_jid TEXT NOT NULL DEFAULT '',profile_name TEXT NOT NULL DEFAULT '',settings TEXT NOT NULL DEFAULT '{}',webhook TEXT NOT NULL DEFAULT '{}');
CREATE TABLE IF NOT EXISTS findhub_bindings(instance_id TEXT PRIMARY KEY,remote_name TEXT NOT NULL UNIQUE,token_cipher TEXT NOT NULL,FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS integration_records(instance_id TEXT NOT NULL,record_kind TEXT NOT NULL,id TEXT NOT NULL,remote_id TEXT NOT NULL,record_name TEXT NOT NULL,cipher TEXT NOT NULL,created TEXT NOT NULL,updated TEXT NOT NULL,PRIMARY KEY(instance_id,record_kind,id),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS bot_configs(id TEXT PRIMARY KEY,instance_id TEXT NOT NULL,provider TEXT NOT NULL,enabled INTEGER NOT NULL,cipher TEXT NOT NULL,created INTEGER NOT NULL,FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS bot_instance ON bot_configs(instance_id,provider,enabled);
CREATE TABLE IF NOT EXISTS bot_settings(instance_id TEXT NOT NULL,provider TEXT NOT NULL,cipher TEXT NOT NULL,PRIMARY KEY(instance_id,provider),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS bot_credentials(id TEXT PRIMARY KEY,instance_id TEXT NOT NULL,cipher TEXT NOT NULL,FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS bot_sessions(id TEXT PRIMARY KEY,instance_id TEXT NOT NULL,bot_id TEXT NOT NULL,provider TEXT NOT NULL,jid TEXT NOT NULL,remote_session TEXT NOT NULL,status TEXT NOT NULL,updated INTEGER NOT NULL,history_cipher TEXT NOT NULL,UNIQUE(instance_id,jid),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE,FOREIGN KEY(bot_id) REFERENCES bot_configs(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS bot_jobs(instance_id TEXT NOT NULL,jid TEXT NOT NULL,message_id TEXT NOT NULL,status TEXT NOT NULL,created INTEGER NOT NULL,sent_message TEXT NOT NULL DEFAULT '',PRIMARY KEY(instance_id,jid,message_id),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS bot_job_queue ON bot_jobs(status,created);
CREATE TABLE IF NOT EXISTS chatwoot_config(instance_id TEXT PRIMARY KEY,cipher TEXT NOT NULL,FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS chatwoot_conversations(instance_id TEXT NOT NULL,jid TEXT NOT NULL,conversation_id TEXT NOT NULL,PRIMARY KEY(instance_id,jid),UNIQUE(instance_id,conversation_id),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS chatwoot_jobs(instance_id TEXT NOT NULL,jid TEXT NOT NULL,message_id TEXT NOT NULL,status TEXT NOT NULL,created INTEGER NOT NULL,PRIMARY KEY(instance_id,jid,message_id),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS chatwoot_incoming(instance_id TEXT NOT NULL,message_id TEXT NOT NULL,status TEXT NOT NULL,PRIMARY KEY(instance_id,message_id),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS external_event_config(instance_id TEXT NOT NULL,provider TEXT NOT NULL,cipher TEXT NOT NULL,PRIMARY KEY(instance_id,provider),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS external_events(id TEXT PRIMARY KEY,instance_id TEXT NOT NULL,provider TEXT NOT NULL,event_name TEXT NOT NULL,payload TEXT NOT NULL,fingerprint TEXT NOT NULL,status TEXT NOT NULL,attempts INTEGER NOT NULL,next_at INTEGER NOT NULL,FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS ext_event_pending ON external_events(status,next_at);
CREATE TABLE IF NOT EXISTS media_jobs(id TEXT PRIMARY KEY,instance_id TEXT NOT NULL,message_id TEXT NOT NULL,jid TEXT NOT NULL,status TEXT NOT NULL,created INTEGER NOT NULL,attempts INTEGER NOT NULL,next_at INTEGER NOT NULL,UNIQUE(instance_id,message_id,jid),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS media_job_pending ON media_jobs(status,next_at);
CREATE TABLE IF NOT EXISTS media_objects(id TEXT PRIMARY KEY,instance_id TEXT NOT NULL,message_id TEXT NOT NULL,jid TEXT NOT NULL,object_key TEXT NOT NULL,kind TEXT NOT NULL,mimetype TEXT NOT NULL,created INTEGER NOT NULL,size INTEGER NOT NULL,FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS media_object_instance ON media_objects(instance_id,created);
CREATE TABLE IF NOT EXISTS meta_bindings(instance_id TEXT PRIMARY KEY,phone_id TEXT UNIQUE NOT NULL,business_id TEXT NOT NULL,cipher TEXT NOT NULL,active INTEGER NOT NULL,FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS meta_events(instance_id TEXT NOT NULL,event_id TEXT NOT NULL,PRIMARY KEY(instance_id,event_id),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS meta_flow_endpoints(instance_id TEXT PRIMARY KEY,cipher TEXT NOT NULL,FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS meta_flow_sessions(instance_id TEXT NOT NULL,token_hash TEXT NOT NULL,cipher TEXT NOT NULL,expires INTEGER NOT NULL,PRIMARY KEY(instance_id,token_hash),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS meta_flow_sessions_expiration ON meta_flow_sessions(expires);
CREATE TABLE IF NOT EXISTS meta_flow_requests(instance_id TEXT NOT NULL,request_hash TEXT NOT NULL,state TEXT NOT NULL,response TEXT NOT NULL DEFAULT '',expires INTEGER NOT NULL,PRIMARY KEY(instance_id,request_hash),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS meta_flow_requests_expiration ON meta_flow_requests(expires);
CREATE TABLE IF NOT EXISTS meta_compat(instance_id TEXT PRIMARY KEY,url TEXT NOT NULL,FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS graph_media(instance_id TEXT NOT NULL,id TEXT NOT NULL,origin_kind TEXT NOT NULL,filename TEXT NOT NULL,mimetype TEXT NOT NULL,sha256 TEXT NOT NULL,size INTEGER NOT NULL,created INTEGER NOT NULL,data BLOB NOT NULL,PRIMARY KEY(instance_id,id),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS messages(instance_id TEXT NOT NULL,id TEXT NOT NULL,remote_jid TEXT NOT NULL,ts INTEGER NOT NULL,body TEXT NOT NULL,PRIMARY KEY(instance_id,id,remote_jid),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS message_instance_ts ON messages(instance_id,ts DESC);
CREATE TABLE IF NOT EXISTS message_updates(seq INTEGER PRIMARY KEY AUTOINCREMENT,instance_id TEXT NOT NULL,key_id TEXT NOT NULL,remote_jid TEXT NOT NULL,status TEXT NOT NULL,ts INTEGER NOT NULL,FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE,UNIQUE(instance_id,key_id,remote_jid,status));
CREATE INDEX IF NOT EXISTS message_updates_key ON message_updates(instance_id,key_id,remote_jid,seq);
CREATE TABLE IF NOT EXISTS labels(instance_id TEXT NOT NULL,id TEXT NOT NULL,body TEXT NOT NULL,PRIMARY KEY(instance_id,id),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS status_views(instance_id TEXT NOT NULL,status_id TEXT NOT NULL,viewer TEXT NOT NULL,ts INTEGER NOT NULL,PRIMARY KEY(instance_id,status_id,viewer),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS local_templates(id TEXT PRIMARY KEY,instance_id TEXT NOT NULL,name TEXT NOT NULL,language TEXT NOT NULL,components TEXT NOT NULL,enabled INTEGER NOT NULL,version INTEGER NOT NULL,created TEXT NOT NULL,updated TEXT NOT NULL,deleted INTEGER NOT NULL DEFAULT 0,UNIQUE(instance_id,name,language),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);


CREATE TABLE IF NOT EXISTS outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,url TEXT NOT NULL,headers TEXT NOT NULL,payload TEXT NOT NULL,attempts INTEGER NOT NULL DEFAULT 0,next_at INTEGER NOT NULL,last_error TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS outbox_pending ON outbox(next_at,id);
CREATE TABLE IF NOT EXISTS node_migration_runs(plan_sha256 TEXT PRIMARY KEY,applied_at TEXT NOT NULL,report TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS node_migration_instances(instance_id TEXT PRIMARY KEY,source_provider TEXT NOT NULL,source_state TEXT NOT NULL,FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS node_chat_metadata(instance_id TEXT NOT NULL,remote_jid TEXT NOT NULL,updated_ts INTEGER NOT NULL,body TEXT NOT NULL,PRIMARY KEY(instance_id,remote_jid),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS node_contact_metadata(instance_id TEXT NOT NULL,remote_jid TEXT NOT NULL,source_id TEXT NOT NULL,push_name TEXT NOT NULL,body TEXT NOT NULL,PRIMARY KEY(instance_id,remote_jid),FOREIGN KEY(instance_id) REFERENCES instances(id) ON DELETE CASCADE);`

func (s *Store) init() error {
	if s.db.mysql {
		return initializeMySQL(s.db.DB, applicationSchemaDDL)
	}
	_, e := s.db.Exec(applicationSchemaDDL)
	return e
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Insert(i Instance, token string, settings Object, webhook Webhook) error {
	sealed, e := s.seal(i.ID, token)
	if e != nil {
		return e
	}
	a, _ := json.Marshal(settings)
	b, _ := json.Marshal(webhook)
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec("INSERT INTO instances(id,name,integration,number,token_hash,token_cipher,created_at,settings,webhook) VALUES(?,?,?,?,?,?,?,?,?)", i.ID, i.Name, i.Integration, i.Number, i.TokenHash, sealed, i.Created, string(a), string(b))
	if e != nil {
		return e
	}
	c, _ := json.Marshal([]TemplateComponent{{Type: "BODY", Text: "Olá! Como podemos ajudar?"}})
	_, e = tx.Exec("INSERT INTO local_templates(id,instance_id,name,language,components,enabled,version,created,updated) VALUES(?,?,?,?,?,?,?,?,?)", "lt_"+uuid.NewString(), i.ID, "hello", "pt_BR", string(c), true, 1, i.Created, i.Created)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func scanInstance(r interface{ Scan(...any) error }) (Instance, error) {
	var i Instance
	e := r.Scan(&i.ID, &i.Name, &i.Integration, &i.Number, &i.TokenHash, &i.Created, &i.OwnerJID, &i.ProfileName)
	i.Status = "close"
	return i, e
}

const cols = "id,name,integration,number,token_hash,created_at,owner_jid,profile_name"

func (s *Store) Get(name string) (Instance, error) {
	return scanInstance(s.db.QueryRow("SELECT "+cols+" FROM instances WHERE name=?", name))
}
func (s *Store) List() ([]Instance, error) {
	r, e := s.db.Query("SELECT " + cols + " FROM instances ORDER BY name")
	if e != nil {
		return nil, e
	}
	defer r.Close()
	out := []Instance{}
	for r.Next() {
		i, e := scanInstance(r)
		if e != nil {
			return nil, e
		}
		out = append(out, i)
	}
	return out, r.Err()
}
func (s *Store) Delete(id string) error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM instances WHERE id=?", id); e != nil {
		return e
	}
	if _, e = tx.Exec("DELETE FROM manager_settings WHERE key=?", graphConfigKey(id)); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) Identity(id, jid, name string) error {
	_, e := s.db.Exec("UPDATE instances SET owner_jid=?,profile_name=? WHERE id=?", jid, name, id)
	return e
}
func (s *Store) Settings(id string) (Object, error) {
	var raw string
	e := s.db.QueryRow("SELECT settings FROM instances WHERE id=?", id).Scan(&raw)
	r := Object{}
	if e == nil {
		e = json.Unmarshal([]byte(raw), &r)
	}
	return r, e
}
func (s *Store) SetSettings(id string, v Object) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	_, e = s.db.Exec("UPDATE instances SET settings=? WHERE id=?", string(b), id)
	return e
}
func (s *Store) Webhook(id string) (Webhook, error) {
	var raw string
	e := s.db.QueryRow("SELECT webhook FROM instances WHERE id=?", id).Scan(&raw)
	v := Webhook{Events: []string{}, Additional: []Target{}}
	if e == nil {
		e = json.Unmarshal([]byte(raw), &v)
	}
	return v, e
}
func (s *Store) SetWebhook(id string, v Webhook) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	_, e = s.db.Exec("UPDATE instances SET webhook=? WHERE id=?", string(b), id)
	return e
}
func (s *Store) SaveMessage(i string, m Message) error {
	m.InstanceID = i
	id, _ := m.Key["id"].(string)
	jid, _ := m.Key["remoteJid"].(string)
	if id == "" || jid == "" {
		return errors.New("message key is required")
	}
	b, e := json.Marshal(m)
	if e != nil {
		return e
	}
	_, e = s.db.Exec("INSERT INTO messages(instance_id,id,remote_jid,ts,body) VALUES(?,?,?,?,?) ON CONFLICT(instance_id,id,remote_jid) DO UPDATE SET body=excluded.body,ts=excluded.ts", i, id, jid, m.Timestamp, string(b))
	return e
}
func (s *Store) Message(i, id, jid string) (Message, error) {
	var raw string
	var e error
	if jid != "" {
		e = s.db.QueryRow("SELECT body FROM messages WHERE instance_id=? AND id=? AND remote_jid=?", i, id, jid).Scan(&raw)
	} else {
		e = s.db.QueryRow("SELECT body FROM messages WHERE instance_id=? AND id=? ORDER BY ts DESC LIMIT 1", i, id).Scan(&raw)
	}
	var m Message
	if e == nil {
		e = json.Unmarshal([]byte(raw), &m)
	}
	return m, e
}
func (s *Store) Messages(i, jid string, limit, offset int) ([]Message, error) {
	q := "SELECT body FROM messages WHERE instance_id=?"
	a := []any{i}
	if jid != "" {
		q += " AND remote_jid=?"
		a = append(a, jid)
	}
	q += " ORDER BY ts DESC LIMIT ? OFFSET ?"
	a = append(a, limit, offset)
	r, e := s.db.Query(q, a...)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	out := []Message{}
	for r.Next() {
		var raw string
		var m Message
		if e = r.Scan(&raw); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(raw), &m); e != nil {
			return nil, e
		}
		out = append(out, m)
	}
	return out, r.Err()
}
func (s *Store) Count(i string) int {
	var n int
	_ = s.db.QueryRow("SELECT count(*) FROM messages WHERE instance_id=?", i).Scan(&n)
	return n
}
func (s *Store) Queue(target Target, payload []byte) error {
	h, _ := json.Marshal(target.Headers)
	_, e := s.db.Exec("INSERT INTO outbox(url,headers,payload,next_at) VALUES(?,?,?,?)", target.URL, string(h), string(payload), time.Now().Unix())
	return e
}

type Job struct {
	ID                    int64
	URL, Headers, Payload string
	Attempts              int
}

func (s *Store) Next(ctx context.Context) (Job, error) {
	var j Job
	e := s.db.QueryRowContext(ctx, "SELECT id,url,headers,payload,attempts FROM outbox WHERE next_at<=? AND attempts<6 ORDER BY id LIMIT 1", time.Now().Unix()).Scan(&j.ID, &j.URL, &j.Headers, &j.Payload, &j.Attempts)
	return j, e
}
func (s *Store) Finish(j Job, e error) {
	if e == nil {
		_, _ = s.db.Exec("DELETE FROM outbox WHERE id=?", j.ID)
		return
	}
	_, _ = s.db.Exec("UPDATE outbox SET attempts=attempts+1,next_at=?,last_error=? WHERE id=?", time.Now().Unix()+int64(5<<j.Attempts), fmt.Sprintf("delivery failed (%T)", e), j.ID)
}

func loadKey(path string) ([]byte, error) {
	b, e := os.ReadFile(path)
	if e == nil {
		if len(b) != 32 {
			return nil, errors.New("invalid token encryption key")
		}
		return b, nil
	}
	if !os.IsNotExist(e) {
		return nil, e
	}
	b = make([]byte, 32)
	if _, e = rand.Read(b); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		if os.IsExist(e) {
			return loadKey(path)
		}
		return nil, e
	}
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return nil, e
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return b, nil
}
func (s *Store) seal(id, value string) (string, error) {
	n := make([]byte, s.box.NonceSize())
	if _, e := rand.Read(n); e != nil {
		return "", e
	}
	b := s.box.Seal(n, n, []byte(value), []byte(id))
	return base64.StdEncoding.EncodeToString(b), nil
}
func (s *Store) Token(id string) (string, error) {
	var raw string
	if e := s.db.QueryRow("SELECT token_cipher FROM instances WHERE id=?", id).Scan(&raw); e != nil {
		return "", e
	}
	b, e := base64.StdEncoding.DecodeString(raw)
	if e != nil || len(b) < s.box.NonceSize() {
		return "", errors.New("token encrypted data unavailable")
	}
	v, e := s.box.Open(nil, b[:s.box.NonceSize()], b[s.box.NonceSize():], []byte(id))
	return string(v), e
}
func (s *Store) CountFiltered(i, jid string) int {
	var n int
	if jid == "" {
		return s.Count(i)
	}
	_ = s.db.QueryRow("SELECT count(*) FROM messages WHERE instance_id=? AND remote_jid=?", i, jid).Scan(&n)
	return n
}

func (s *Store) SaveUpdate(i, id, jid, status string) error {
	if id == "" || jid == "" || status == "" {
		return errors.New("invalid status")
	}
	_, e := s.db.Exec("INSERT OR IGNORE INTO message_updates(instance_id,key_id,remote_jid,status,ts) VALUES(?,?,?,?,?)", i, id, jid, status, time.Now().Unix())
	return e
}
func (s *Store) Updates(i, id, jid string, limit, offset int) ([]Object, error) {
	q := "SELECT key_id,remote_jid,status,ts FROM message_updates WHERE instance_id=?"
	args := []any{i}
	if id != "" {
		q += " AND key_id=?"
		args = append(args, id)
	}
	if jid != "" {
		q += " AND remote_jid=?"
		args = append(args, jid)
	}
	q += " ORDER BY seq LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	r, e := s.db.Query(q, args...)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	out := []Object{}
	for r.Next() {
		var key, jid, status string
		var ts int64
		if e = r.Scan(&key, &jid, &status, &ts); e != nil {
			return nil, e
		}
		var created any
		if ts > 0 {
			created = time.Unix(ts, 0).UTC().Format(time.RFC3339)
		}
		out = append(out, Object{"keyId": key, "remoteJid": jid, "status": status, "instanceId": i, "createdAt": created})
	}
	return out, r.Err()
}
func (s *Store) Chats(i, jid string, limit, offset int) ([]Object, error) {
	var imported bool
	if e := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM node_chat_metadata WHERE instance_id=?)", i).Scan(&imported); e != nil {
		return nil, e
	}
	if imported {
		return s.chatsWithImportedMetadata(i, jid, limit, offset)
	}

	q := "SELECT body FROM (SELECT body,remote_jid,ts,row_number() OVER(PARTITION BY remote_jid ORDER BY ts DESC,rowid DESC) AS rank FROM messages WHERE instance_id=?"
	args := []any{i}
	if jid != "" {
		q += " AND remote_jid=?"
		args = append(args, jid)
	}
	q += ") WHERE rank=1 ORDER BY ts DESC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	r, e := s.db.Query(q, args...)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	out := []Object{}
	for r.Next() {
		var b string
		var m Message
		if e = r.Scan(&b); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(b), &m); e != nil {
			return nil, e
		}
		out = append(out, Object{"remoteJid": str(m.Key, "remoteJid"), "pushName": m.PushName, "updatedAt": time.Unix(m.Timestamp, 0).UTC().Format(time.RFC3339), "lastMessage": m, "instanceId": i})
	}
	return out, r.Err()
}

func (s *Store) SaveLabel(i string, b Object) error {
	id := str(b, "id")
	if id == "" {
		return errors.New("missing label id")
	}
	if boolv(b, "deleted") {
		_, e := s.db.Exec("DELETE FROM labels WHERE instance_id=? AND id=?", i, id)
		return e
	}
	raw, _ := json.Marshal(b)
	_, e := s.db.Exec("INSERT INTO labels(instance_id,id,body) VALUES(?,?,?) ON CONFLICT(instance_id,id) DO UPDATE SET body=excluded.body", i, id, string(raw))
	return e
}
func (s *Store) Labels(i string) ([]Object, error) {
	r, e := s.db.Query("SELECT body FROM labels WHERE instance_id=? ORDER BY id", i)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	out := []Object{}
	for r.Next() {
		var raw string
		var b Object
		if e = r.Scan(&raw); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(raw), &b); e != nil {
			return nil, e
		}
		out = append(out, b)
	}
	return out, r.Err()
}
func (s *Store) StatusView(i, id, viewer string, ts int64) error {
	if id == "" || viewer == "" {
		return errors.New("invalid status view")
	}
	_, e := s.db.Exec("INSERT INTO status_views(instance_id,status_id,viewer,ts) VALUES(?,?,?,?) ON CONFLICT(instance_id,status_id,viewer) DO UPDATE SET ts=MAX(ts,excluded.ts)", i, id, viewer, ts)
	return e
}
func (s *Store) StatusViews(i, id string) ([]Object, error) {
	r, e := s.db.Query("SELECT viewer,ts FROM status_views WHERE instance_id=? AND status_id=? ORDER BY ts", i, id)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	out := []Object{}
	for r.Next() {
		var viewer string
		var ts int64
		if e = r.Scan(&viewer, &ts); e != nil {
			return nil, e
		}
		out = append(out, Object{"remoteJid": viewer, "viewedAt": time.Unix(ts, 0).UTC().Format(time.RFC3339)})
	}
	return out, r.Err()
}
func (s *Store) PublishedStatuses(i string, limit, offset int) ([]Message, int, error) {
	r, e := s.db.Query("SELECT body FROM messages WHERE instance_id=? AND remote_jid='status@broadcast' AND json_extract(body,'$.key.fromMe')=1 AND COALESCE(json_extract(body,'$.status'),'')<>'DELETED' ORDER BY ts DESC LIMIT ? OFFSET ?", i, limit, offset)
	if e != nil {
		return nil, 0, e
	}
	out := []Message{}
	for r.Next() {
		var raw string
		var m Message
		if e = r.Scan(&raw); e != nil {
			r.Close()
			return nil, 0, e
		}
		if e = json.Unmarshal([]byte(raw), &m); e != nil {
			r.Close()
			return nil, 0, e
		}
		out = append(out, m)
	}
	e = r.Err()
	r.Close()
	if e != nil {
		return nil, 0, e
	}
	var count int
	e = s.db.QueryRow("SELECT count(*) FROM messages WHERE instance_id=? AND remote_jid='status@broadcast' AND json_extract(body,'$.key.fromMe')=1 AND COALESCE(json_extract(body,'$.status'),'')<>'DELETED'", i).Scan(&count)
	return out, count, e
}
func (s *Store) DeleteStatus(i, id string) error {
	_, e := s.db.Exec("DELETE FROM messages WHERE instance_id=? AND id=? AND remote_jid='status@broadcast'", i, id)
	return e
}
