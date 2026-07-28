package jwtx

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

var (
	ErrInvalidToken = errors.New("invalid or expired token")
)

// Claims is the access-token payload. Everything the middleware needs to resolve
// tenant + scope lives here so the hot path never touches the control DB.
type Claims struct {
	UserID   uuid.UUID  `json:"uid"`
	TenantID *uuid.UUID `json:"tid,omitempty"` // nil for platform super-admin
	BranchID *uuid.UUID `json:"bid,omitempty"` // nil = school-wide scope
	RoleID   *uuid.UUID `json:"rid,omitempty"`
	RoleKey  string     `json:"rk"`
	jwt.RegisteredClaims
}

type Manager struct {
	priv      *rsa.PrivateKey
	pub       *rsa.PublicKey
	issuer    string
	accessTTL time.Duration
}

func NewManager(privPath, pubPath, issuer string, accessTTL time.Duration) (*Manager, error) {
	privPEM, err := os.ReadFile(privPath)
	if err != nil {
		return nil, err
	}
	pubPEM, err := os.ReadFile(pubPath)
	if err != nil {
		return nil, err
	}
	priv, err := jwt.ParseRSAPrivateKeyFromPEM(privPEM)
	if err != nil {
		return nil, err
	}
	pub, err := jwt.ParseRSAPublicKeyFromPEM(pubPEM)
	if err != nil {
		return nil, err
	}
	return &Manager{priv: priv, pub: pub, issuer: issuer, accessTTL: accessTTL}, nil
}

func (m *Manager) Issue(c Claims) (string, string, time.Time, error) {
	now := time.Now()
	exp := now.Add(m.accessTTL)
	jti := uuid.NewString()

	c.RegisteredClaims = jwt.RegisteredClaims{
		ID:        jti,
		Issuer:    m.issuer,
		Subject:   c.UserID.String(),
		IssuedAt:  jwt.NewNumericDate(now),
		NotBefore: jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(exp),
	}

	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
	signed, err := tok.SignedString(m.priv)
	if err != nil {
		return "", "", time.Time{}, err
	}
	return signed, jti, exp, nil
}

func (m *Manager) Parse(token string) (*Claims, error) {
	c := &Claims{}
	_, err := jwt.ParseWithClaims(token, c, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodRSA); !ok {
			return nil, ErrInvalidToken
		}
		return m.pub, nil
	}, jwt.WithIssuer(m.issuer), jwt.WithValidMethods([]string{"RS256"}))
	if err != nil {
		return nil, ErrInvalidToken
	}
	return c, nil
}

func (m *Manager) AccessTTL() time.Duration { return m.accessTTL }

// NewRefreshToken returns the opaque token handed to the client and the SHA-256
// digest stored in the DB. The plaintext is never persisted, so a DB leak cannot
// be replayed as a session.
func NewRefreshToken() (plain string, digest string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	plain = base64.RawURLEncoding.EncodeToString(b)
	return plain, HashRefresh(plain), nil
}

func HashRefresh(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}
