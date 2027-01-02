package connect

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/lib/pq"
)

// DockerBackupEvidence is an offline verification result, containing no
// credentials, JIDs, plaintext tokens or connection strings.
type DockerBackupEvidence struct {
	Version     string           `json:"version"`
	Tables      map[string]int64 `json:"tables"`
	StateSHA256 string           `json:"state_sha256"`
}

// VerifyDockerBackupStore must be called under exclusive DATA_DIR ownership.
// It uses the application's normal database and device-binding validation,
// but never creates an HTTP listener, engine or worker.
func VerifyDockerBackupStore(dir string) (DockerBackupEvidence, error) {
	var result DockerBackupEvidence
	if !pgSessionsSelected() {
		return result, errors.New("Docker backup requires PostgreSQL WhatsApp authentication")
	}
	for _, name := range []string{backendMarker, pgSessionMarker, "token.key"} {
		st, e := os.Lstat(filepath.Join(dir, name))
		if e != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > 1024 {
			return result, errors.New("Docker backup requires original installation markers and token key")
		}
	}
	s, e := openStoreConfigured(dir)
	if e != nil {
		return result, errors.New("Docker backup store identity or authentication validation failed")
	}
	defer s.Close()
	s.pgSessions, e = initPGSessionStore(dir, s)
	if e != nil {
		return result, errors.New("Docker backup device registry validation failed")
	}
	if s.pgSessions == nil {
		return result, errors.New("Docker backup requires shared PostgreSQL authentication")
	}
	p := s.pgSessions
	instances, e := s.List()
	if e != nil {
		return result, errors.New("Docker backup instance verification failed")
	}
	for _, i := range instances {
		if _, e = s.Token(i.ID); e != nil {
			return result, errors.New("Docker backup token key verification failed")
		}
	}
	// Read each exact mapped device through the SDK decoder, without
	// creating a WhatsApp Client, QR, socket or any remote operation.
	bindings, e := s.db.Query("SELECT device_jid FROM " + p.table() + " WHERE device_jid IS NOT NULL")
	if e != nil {
		return result, errors.New("Docker backup device inventory failed")
	}
	var jids []string
	for bindings.Next() {
		var jid string
		if e = bindings.Scan(&jid); e != nil {
			bindings.Close()
			return result, errors.New("Docker backup device inventory failed")
		}
		jids = append(jids, jid)
	}
	e = bindings.Err()
	bindings.Close()
	if e != nil {
		return result, errors.New("Docker backup device inventory failed")
	}
	for _, raw := range jids {
		jid, e := fullAuthJID(raw)
		if e != nil {
			return result, errors.New("Docker backup device identity invalid")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		d, e := p.container.GetDevice(ctx, jid)
		cancel()
		if e != nil || d == nil || d.ID == nil || d.ID.String() != raw || d.NoiseKey == nil || d.IdentityKey == nil || d.SignedPreKey == nil || d.Account == nil {
			return result, errors.New("Docker backup device key material unavailable")
		}
	}
	// Only the two application schemas may exist in this dedicated database.
	// Reject another application's tables rather than export them.
	var n int
	e = s.db.QueryRow("SELECT count(*) FROM information_schema.schemata WHERE schema_name NOT LIKE 'pg_%' AND schema_name NOT IN ('information_schema','public',?,?)", p.options.schema, p.schemaName).Scan(&n)
	if e != nil || n != 0 {
		return result, errors.New("Docker backup requires a dedicated database")
	}
	e = s.db.QueryRow("SELECT count(*) FROM information_schema.tables WHERE table_schema='public'").Scan(&n)
	if e != nil || n != 0 {
		return result, errors.New("Docker backup refuses unrelated public tables")
	}
	// Compare all application and auth table contents on restore, in stable
	// byte order, including encrypted tokens, Signal records, durable queues
	// and media references. Only a combined digest & counts leave the process.
	result = DockerBackupEvidence{Version: Version, Tables: map[string]int64{}}
	h := sha256.New()
	add := func(data []byte) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(data)))
		h.Write(size[:])
		h.Write(data)
	}
	rows, e := s.db.Query("SELECT table_schema,table_name FROM information_schema.tables WHERE table_schema IN (?,?) AND table_type='BASE TABLE' ORDER BY table_schema COLLATE \"C\",table_name COLLATE \"C\"", p.options.schema, p.schemaName)
	if e != nil {
		return DockerBackupEvidence{}, errors.New("Docker backup table inventory failed")
	}
	var tables [][2]string
	for rows.Next() {
		var x [2]string
		if e = rows.Scan(&x[0], &x[1]); e != nil {
			rows.Close()
			return DockerBackupEvidence{}, errors.New("Docker backup table inventory failed")
		}
		tables = append(tables, x)
	}
	e = rows.Err()
	rows.Close()
	if e != nil || len(tables) == 0 {
		return DockerBackupEvidence{}, errors.New("Docker backup table inventory failed")
	}
	for _, t := range tables {
		name := t[0] + "." + t[1]
		add([]byte(name))
		r, e := s.db.Query("SELECT row_to_json(t)::text FROM " + pq.QuoteIdentifier(t[0]) + "." + pq.QuoteIdentifier(t[1]) + " t ORDER BY row_to_json(t)::text COLLATE \"C\"")
		if e != nil {
			return DockerBackupEvidence{}, errors.New("Docker backup state verification failed")
		}
		var count int64
		for r.Next() {
			var value []byte
			if e = r.Scan(&value); e != nil {
				r.Close()
				return DockerBackupEvidence{}, errors.New("Docker backup state verification failed")
			}
			add(value)
			count++
		}
		e = r.Err()
		r.Close()
		if e != nil {
			return DockerBackupEvidence{}, errors.New("Docker backup state verification failed")
		}
		result.Tables[name] = count
	}
	result.StateSHA256 = hex.EncodeToString(h.Sum(nil))
	return result, nil
}
