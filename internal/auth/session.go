package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/Muath-Hamad/sift/internal/store"
)

// CookieName is the session cookie.
const CookieName = "sift_session"

// Sessions creates, checks, and deletes sessions in the sessions table.
// The cookie carries 32 random bytes, base64url; the table stores only
// the SHA-256 of that value, so a leaked database does not yield usable
// cookies.
type Sessions struct {
	db     *store.DB
	TTL    time.Duration
	Secure bool

	// Now is overridable so expiry can be tested without sleeping.
	Now func() time.Time
}

// NewSessions wires a Sessions to the database.
func NewSessions(db *store.DB, ttl time.Duration, secure bool) *Sessions {
	return &Sessions{db: db, TTL: ttl, Secure: secure, Now: time.Now}
}

// Create inserts a new session and returns the cookie value and its expiry.
func (s *Sessions) Create(ctx context.Context) (token string, expires time.Time, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	now := s.Now()
	expires = now.Add(s.TTL)
	_, err = s.db.Writer().ExecContext(ctx,
		`INSERT INTO sessions (token_hash, created_at, expires_at) VALUES (?, ?, ?)`,
		hashToken(token), now.UnixMilli(), expires.UnixMilli())
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// Valid reports whether token names an unexpired session.
func (s *Sessions) Valid(ctx context.Context, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	var n int
	err := s.db.Reader().QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sessions WHERE token_hash = ? AND expires_at > ?`,
		hashToken(token), s.Now().UnixMilli()).Scan(&n)
	return n == 1, err
}

// Delete removes the session for token; a missing session is not an error.
func (s *Sessions) Delete(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	_, err := s.db.Writer().ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

// PurgeExpired deletes every expired session and returns how many.
func (s *Sessions) PurgeExpired(ctx context.Context) (int64, error) {
	res, err := s.db.Writer().ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, s.Now().UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Cookie builds the session cookie per §11: HttpOnly, SameSite=Lax,
// Secure only when configured (LAN over HTTP is the expected deployment).
func (s *Sessions) Cookie(token string, expires time.Time) *http.Cookie {
	return &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true,
		Secure:   s.Secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// ClearedCookie is the cookie that removes the session cookie.
func (s *Sessions) ClearedCookie() *http.Cookie {
	return &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.Secure,
		SameSite: http.SameSiteLaxMode,
	}
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// TokenFromRequest returns the session cookie value, or "".
func TokenFromRequest(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}
