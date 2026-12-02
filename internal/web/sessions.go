package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/kentajansltd/hoskiacp/internal/store"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	sessionAbsolute = 12 * time.Hour
	sessionIdle     = 1 * time.Hour
	freeAttempts    = 5
	maxLockout      = 15 * time.Minute
)

// Session is one logged-in browser.
type Session struct {
	TokenHash string
	Username  string
	Role      string
	CSRF      string
	IP        string
	CreatedAt time.Time
	LastSeen  time.Time
}

// Sessions is hoskia-web's own small database.
type Sessions struct {
	db  *sql.DB
	now func() time.Time
}

func OpenSessions(path string) (*Sessions, error) {
	db, err := store.OpenSQLite(path, migrations, "migrations")
	if err != nil {
		return nil, err
	}
	return &Sessions{db: db, now: time.Now}, nil
}

func (s *Sessions) Close() error { return s.db.Close() }

func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// Create stores a new session and returns the raw token for the cookie.
// Only the token's hash is stored.
func (s *Sessions) Create(ctx context.Context, username, role, ip string) (token string, sess *Session, err error) {
	token = randomToken()
	now := s.now()
	sess = &Session{TokenHash: hashToken(token), Username: username, Role: role, CSRF: randomToken(), IP: ip, CreatedAt: now, LastSeen: now}
	_, err = s.db.ExecContext(ctx, `INSERT INTO sessions (token_hash, username, role, csrf, ip, created_at, last_seen) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sess.TokenHash, username, role, sess.CSRF, ip, now.Unix(), now.Unix())
	return token, sess, err
}

// Get looks up a session by raw token, enforcing absolute and idle expiry,
// and refreshes last_seen.
func (s *Sessions) Get(ctx context.Context, token string) (*Session, error) {
	if token == "" {
		return nil, nil
	}
	h := hashToken(token)
	var sess Session
	var created, seen int64
	err := s.db.QueryRowContext(ctx, `SELECT token_hash, username, role, csrf, ip, created_at, last_seen FROM sessions WHERE token_hash = ?`, h).
		Scan(&sess.TokenHash, &sess.Username, &sess.Role, &sess.CSRF, &sess.IP, &created, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sess.CreatedAt, sess.LastSeen = time.Unix(created, 0), time.Unix(seen, 0)
	now := s.now()
	if now.Sub(sess.CreatedAt) > sessionAbsolute || now.Sub(sess.LastSeen) > sessionIdle {
		s.Delete(ctx, h)
		return nil, nil
	}
	if now.Sub(sess.LastSeen) > 30*time.Second {
		s.db.ExecContext(ctx, `UPDATE sessions SET last_seen = ? WHERE token_hash = ?`, now.Unix(), h)
		sess.LastSeen = now
	}
	return &sess, nil
}

func (s *Sessions) Delete(ctx context.Context, tokenHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteForUser ends every session of a user except keepHash.
func (s *Sessions) DeleteForUser(ctx context.Context, username, keepHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE username = ? AND token_hash <> ?`, username, keepHash)
	return err
}

// Purge removes expired sessions and stale throttle rows.
func (s *Sessions) Purge(ctx context.Context) error {
	now := s.now()
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE created_at < ? OR last_seen < ?`,
		now.Add(-sessionAbsolute).Unix(), now.Add(-sessionIdle).Unix())
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM login_attempts WHERE updated_at < ? AND locked_until < ?`,
		now.Add(-24*time.Hour).Unix(), now.Unix())
	return err
}

// ---- login throttling ----

// LockedFor returns how long the given keys (ip:..., user:...) are still
// locked out; zero means a login attempt may proceed.
func (s *Sessions) LockedFor(ctx context.Context, keys ...string) (time.Duration, error) {
	now := s.now().Unix()
	var worst int64
	for _, k := range keys {
		var until int64
		err := s.db.QueryRowContext(ctx, `SELECT locked_until FROM login_attempts WHERE key = ?`, k).Scan(&until)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if until-now > worst {
			worst = until - now
		}
	}
	return time.Duration(worst) * time.Second, nil
}

// Fail records a failed attempt. After freeAttempts failures the lockout
// doubles with every further failure, up to maxLockout.
func (s *Sessions) Fail(ctx context.Context, keys ...string) error {
	now := s.now()
	for _, k := range keys {
		var failures int
		err := s.db.QueryRowContext(ctx, `SELECT failures FROM login_attempts WHERE key = ?`, k).Scan(&failures)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		failures++
		var until int64
		if failures >= freeAttempts {
			d := time.Second << min(failures-freeAttempts, 20)
			if d > maxLockout {
				d = maxLockout
			}
			until = now.Add(d).Unix()
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO login_attempts (key, failures, locked_until, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET failures = excluded.failures, locked_until = excluded.locked_until, updated_at = excluded.updated_at`,
			k, failures, until, now.Unix()); err != nil {
			return err
		}
	}
	return nil
}

// Succeed clears the counters for keys.
func (s *Sessions) Succeed(ctx context.Context, keys ...string) error {
	for _, k := range keys {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM login_attempts WHERE key = ?`, k); err != nil {
			return err
		}
	}
	return nil
}
