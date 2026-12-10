package auth

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

func init() { BcryptCost = bcrypt.MinCost }

func TestAccessTokenRoundTrip(t *testing.T) {
	m := NewManager("secret", time.Minute, time.Hour)
	tok, exp, err := m.IssueAccess(42, "staff")
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(exp) <= 0 {
		t.Fatal("expiry should be in the future")
	}
	id, err := m.ParseAccess(tok)
	if err != nil || id != 42 {
		t.Fatalf("ParseAccess = %d, %v", id, err)
	}
	if m.RefreshTTL() != time.Hour {
		t.Fatal("refresh ttl")
	}
}

func TestAccessTokenRejects(t *testing.T) {
	m := NewManager("secret", time.Minute, time.Hour)
	tok, _, _ := m.IssueAccess(1, "customer")

	other := NewManager("other-secret", time.Minute, time.Hour)
	if _, err := other.ParseAccess(tok); err != ErrInvalidToken {
		t.Errorf("wrong secret: got %v", err)
	}

	expired := NewManager("secret", time.Minute, time.Hour)
	expired.now = func() time.Time { return time.Now().Add(-time.Hour) }
	old, _, _ := expired.IssueAccess(1, "customer")
	if _, err := m.ParseAccess(old); err != ErrInvalidToken {
		t.Errorf("expired: got %v", err)
	}

	if _, err := m.ParseAccess("not-a-jwt"); err != ErrInvalidToken {
		t.Errorf("garbage: got %v", err)
	}

	// "none" algorithm must be refused.
	none := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{"sub": "1", "iss": issuer, "exp": time.Now().Add(time.Hour).Unix()})
	s, _ := none.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if _, err := m.ParseAccess(s); err != ErrInvalidToken {
		t.Errorf("alg none: got %v", err)
	}

	// Non-numeric subject.
	bad := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": "abc", "iss": issuer, "exp": time.Now().Add(time.Hour).Unix()})
	s, _ = bad.SignedString([]byte("secret"))
	if _, err := m.ParseAccess(s); err != ErrInvalidToken {
		t.Errorf("bad subject: got %v", err)
	}
}

func TestRefreshToken(t *testing.T) {
	raw, hash, err := NewRefreshToken()
	if err != nil {
		t.Fatal(err)
	}
	if raw == "" || hash != HashRefreshToken(raw) || raw == hash {
		t.Fatal("hash mismatch")
	}
	raw2, _, _ := NewRefreshToken()
	if raw == raw2 {
		t.Fatal("tokens should be random")
	}
}

func TestPassword(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "correct horse") || CheckPassword(h, "wrong") {
		t.Fatal("password check failed")
	}
}
