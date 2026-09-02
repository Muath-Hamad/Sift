package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// Password holds the admin password in a form that never keeps the
// plaintext in memory: either the bcrypt hash the admin supplied, or a
// SHA-256 of a plaintext password computed once at startup and compared
// in constant time. See docs/03-system-architecture.md §11.
type Password struct {
	bcryptHash []byte
	sha        [sha256.Size]byte
}

// NewPassword accepts either a plaintext password or "bcrypt:" followed by
// a bcrypt hash.
func NewPassword(configured string) (Password, error) {
	if h, ok := strings.CutPrefix(configured, "bcrypt:"); ok {
		if _, err := bcrypt.Cost([]byte(h)); err != nil {
			return Password{}, fmt.Errorf("SIFT_ADMIN_PASSWORD has a bcrypt: prefix but the hash is not valid: %v", err)
		}
		return Password{bcryptHash: []byte(h)}, nil
	}
	if configured == "" {
		return Password{}, fmt.Errorf("SIFT_ADMIN_PASSWORD is empty")
	}
	return Password{sha: sha256.Sum256([]byte(configured))}, nil
}

// Check reports whether candidate is the admin password.
func (p Password) Check(candidate string) bool {
	if p.bcryptHash != nil {
		return bcrypt.CompareHashAndPassword(p.bcryptHash, []byte(candidate)) == nil
	}
	c := sha256.Sum256([]byte(candidate))
	return subtle.ConstantTimeCompare(p.sha[:], c[:]) == 1
}

// IsBcrypt reports which form the configured password took; shown on the
// settings page, never the value itself.
func (p Password) IsBcrypt() bool { return p.bcryptHash != nil }
