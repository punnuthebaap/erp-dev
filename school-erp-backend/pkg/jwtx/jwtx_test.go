package jwtx

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
)

func newTestManager(t *testing.T, ttl time.Duration) *Manager {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	privPath := filepath.Join(dir, "priv.pem")
	pubPath := filepath.Join(dir, "pub.pem")

	writePEM(t, privPath, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key))
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	writePEM(t, pubPath, "PUBLIC KEY", pubDER)

	m, err := NewManager(privPath, pubPath, "test-issuer", ttl)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func writePEM(t *testing.T, path, blockType string, der []byte) {
	t.Helper()
	b := pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestIssueAndParse(t *testing.T) {
	m := newTestManager(t, 15*time.Minute)

	uid, tid, bid := uuid.New(), uuid.New(), uuid.New()
	token, jti, exp, err := m.Issue(Claims{
		UserID: uid, TenantID: &tid, BranchID: &bid, RoleKey: "accountant",
	})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if jti == "" || exp.Before(time.Now()) {
		t.Fatal("issue returned an empty jti or an already-expired token")
	}

	got, err := m.Parse(token)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got.UserID != uid || *got.TenantID != tid || *got.BranchID != bid || got.RoleKey != "accountant" {
		t.Fatalf("claims round-trip mismatch: %+v", got)
	}
	if got.ID != jti {
		t.Fatalf("jti mismatch: %s != %s", got.ID, jti)
	}
}

func TestParseRejectsExpired(t *testing.T) {
	m := newTestManager(t, -time.Minute) // already expired on issue

	token, _, _, err := m.Issue(Claims{UserID: uuid.New(), RoleKey: "teacher"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Parse(token); err != ErrInvalidToken {
		t.Fatalf("expired token should be rejected, got %v", err)
	}
}

func TestParseRejectsForeignSigner(t *testing.T) {
	issuer := newTestManager(t, time.Minute)
	other := newTestManager(t, time.Minute)

	token, _, _, err := issuer.Issue(Claims{UserID: uuid.New(), RoleKey: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Parse(token); err != ErrInvalidToken {
		t.Fatal("a token signed by a different key must not validate")
	}
}

func TestRefreshTokenIsHashedNotStored(t *testing.T) {
	plain, digest, err := NewRefreshToken()
	if err != nil {
		t.Fatal(err)
	}
	if plain == "" || digest == "" || plain == digest {
		t.Fatal("refresh token and its digest must differ and be non-empty")
	}
	if HashRefresh(plain) != digest {
		t.Fatal("HashRefresh is not deterministic")
	}

	other, _, _ := NewRefreshToken()
	if other == plain {
		t.Fatal("refresh tokens are not random")
	}
}
