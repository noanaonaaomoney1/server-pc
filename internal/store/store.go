package store

import (
	"context"
	"crypto/sha256"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/crypto/argon2"
)

type Store struct{ DB *sql.DB }

func Open(ctx context.Context, dsn string) (*Store, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil { return nil, err }
	db.SetMaxOpenConns(5)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err := db.PingContext(ctx); err != nil { db.Close(); return nil, err }
	s := &Store{DB: db}
	if err := s.migrate(ctx); err != nil { db.Close(); return nil, err }
	return s, nil
}
func (s *Store) Close() error { return s.DB.Close() }

func (s *Store) migrate(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS admins (
 id BIGSERIAL PRIMARY KEY, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS sessions (
 token_hash TEXT PRIMARY KEY, csrf_token TEXT NOT NULL, expires_at TIMESTAMPTZ NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS sessions_expiry_idx ON sessions(expires_at);
CREATE TABLE IF NOT EXISTS enrollments (
 token_hash TEXT PRIMARY KEY, expires_at TIMESTAMPTZ NOT NULL, used_at TIMESTAMPTZ
);
CREATE TABLE IF NOT EXISTS devices (
 id UUID PRIMARY KEY, name TEXT NOT NULL, device_token_hash TEXT NOT NULL UNIQUE,
 app_version TEXT NOT NULL DEFAULT '', consented BOOLEAN NOT NULL DEFAULT FALSE,
 last_seen TIMESTAMPTZ NOT NULL DEFAULT now(), created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS audit_events (
 id BIGSERIAL PRIMARY KEY, actor TEXT NOT NULL, action TEXT NOT NULL,
 details TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
`
	_, err := s.DB.ExecContext(ctx, schema)
	return err
}

func (s *Store) EnsureAdmin(ctx context.Context, password string) error {
	var exists bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admins WHERE username='admin')`).Scan(&exists)
	if err != nil { return err }
	if exists { return nil }
	hash, err := HashPassword(password)
	if err != nil { return err }
	_, err = s.DB.ExecContext(ctx, `INSERT INTO admins(username,password_hash) VALUES('admin',$1) ON CONFLICT(username) DO NOTHING`, hash)
	return err
}

func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil { return "", err }
	key := argon2.IDKey([]byte(password), salt, 2, 64*1024, 2, 32)
	return fmt.Sprintf("argon2id$2$65536$2$%s$%s", hex.EncodeToString(salt), hex.EncodeToString(key)), nil
}
func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "argon2id" { return false }
	salt, e1 := hex.DecodeString(parts[4]); expected, e2 := hex.DecodeString(parts[5])
	if e1 != nil || e2 != nil { return false }
	actual := argon2.IDKey([]byte(password), salt, 2, 64*1024, 2, uint32(len(expected)))
	if len(actual) != len(expected) { return false }
	var diff byte
	for i := range actual { diff |= actual[i] ^ expected[i] }
	return diff == 0
}

func RandomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil { return "", err }
	return hex.EncodeToString(b), nil
}
func TokenHash(token string) string {
	// SHA-256 is sufficient for uniformly random, high-entropy bearer tokens.
	sum := sha256Sum([]byte(token))
	return hex.EncodeToString(sum)
}
func sha256Sum(b []byte) []byte {
	h := sha256.New()
	h.Write(b)
	return h.Sum(nil)
}

func (s *Store) Login(ctx context.Context, username, password string) (string, string, error) {
	var hash string
	err := s.DB.QueryRowContext(ctx, `SELECT password_hash FROM admins WHERE username=$1`, username).Scan(&hash)
	if err != nil { return "", "", errors.New("invalid username or password") }
	if !VerifyPassword(hash, password) { return "", "", errors.New("invalid username or password") }
	token, err := RandomToken(32); if err != nil { return "", "", err }
	csrf, err := RandomToken(24); if err != nil { return "", "", err }
	_, err = s.DB.ExecContext(ctx, `INSERT INTO sessions(token_hash,csrf_token,expires_at) VALUES($1,$2,$3)`,
		TokenHash(token), csrf, time.Now().Add(12*time.Hour))
	return token, csrf, err
}
func (s *Store) Session(ctx context.Context, token string) (string, bool) {
	var csrf string
	err := s.DB.QueryRowContext(ctx, `SELECT csrf_token FROM sessions WHERE token_hash=$1 AND expires_at>now()`, TokenHash(token)).Scan(&csrf)
	return csrf, err == nil
}
func (s *Store) Logout(ctx context.Context, token string) {
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=$1`, TokenHash(token))
}
func (s *Store) Audit(ctx context.Context, actor, action, details string) {
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO audit_events(actor,action,details) VALUES($1,$2,$3)`, actor, action, details)
}
func (s *Store) CreateEnrollment(ctx context.Context) (string, error) {
	token, err := RandomToken(32); if err != nil { return "", err }
	_, err = s.DB.ExecContext(ctx, `INSERT INTO enrollments(token_hash,expires_at) VALUES($1,$2)`, TokenHash(token), time.Now().Add(30*time.Minute))
	return token, err
}
func (s *Store) Enroll(ctx context.Context, token, name, version string, consent bool) (string, string, error) {
	if !consent { return "", "", errors.New("explicit user consent is required") }
	tx, err := s.DB.BeginTx(ctx, nil); if err != nil { return "", "", err }
	defer tx.Rollback()
	var used sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT used_at FROM enrollments WHERE token_hash=$1 AND expires_at>now() FOR UPDATE`, TokenHash(token)).Scan(&used)
	if err != nil || used.Valid { return "", "", errors.New("invalid or expired enrollment code") }
	if strings.TrimSpace(name) == "" || len(name) > 100 { return "", "", errors.New("device name must be 1-100 characters") }
	deviceToken, err := RandomToken(32); if err != nil { return "", "", err }
	idHex, err := RandomToken(16); if err != nil { return "", "", err }
	// UUID-compatible ID generated from 16 random bytes.
	idHex = idHex[:32]
	id := fmt.Sprintf("%s-%s-%s-%s-%s", idHex[:8], idHex[8:12], idHex[12:16], idHex[16:20], idHex[20:32])
	_, err = tx.ExecContext(ctx, `INSERT INTO devices(id,name,device_token_hash,app_version,consented) VALUES($1,$2,$3,$4,true)`,
		id, name, TokenHash(deviceToken), version)
	if err != nil { return "", "", err }
	_, err = tx.ExecContext(ctx, `UPDATE enrollments SET used_at=now() WHERE token_hash=$1`, TokenHash(token))
	if err != nil { return "", "", err }
	if err = tx.Commit(); err != nil { return "", "", err }
	return id, deviceToken, nil
}

type Device struct {
	ID string `json:"id"`
	Name string `json:"name"`
	AppVersion string `json:"app_version"`
	Consented bool `json:"consented"`
	LastSeen time.Time `json:"last_seen"`
	Online bool `json:"online"`
}
func (s *Store) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id::text,name,app_version,consented,last_seen FROM devices ORDER BY last_seen DESC`)
	if err != nil { return nil, err }; defer rows.Close()
	out := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID,&d.Name,&d.AppVersion,&d.Consented,&d.LastSeen); err != nil { return nil, err }
		d.Online = time.Since(d.LastSeen) < 3*time.Minute
		out = append(out,d)
	}
	return out, rows.Err()
}
func (s *Store) Heartbeat(ctx context.Context, token, version string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE devices SET last_seen=now(),app_version=$2 WHERE device_token_hash=$1 AND consented=true`, TokenHash(token), version)
	if err != nil { return err }
	n, _ := res.RowsAffected()
	if n == 0 { return errors.New("unknown device token or consent withdrawn") }
	return nil
}
func (s *Store) RevokeDevice(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM devices WHERE id=$1`, id)
	return err
}
