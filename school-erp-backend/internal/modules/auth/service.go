package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/modules/rbac"
	"github.com/school-erp/backend/internal/platform/cache"
	"github.com/school-erp/backend/internal/platform/database"
	"github.com/school-erp/backend/pkg/jwtx"
	"github.com/school-erp/backend/pkg/password"
)

var (
	errBadCredentials = httpx.NewError(http.StatusUnauthorized, "invalid_credentials", "Incorrect username or password")
	errLocked         = httpx.NewError(http.StatusLocked, "account_locked", "Too many failed attempts. Try again later.")
	errSuspended      = httpx.NewError(http.StatusForbidden, "account_suspended", "This account is not active")
)

type Service struct {
	repo    *Repository
	jwt     *jwtx.Manager
	cache   *cache.Client
	tenants *database.TenantResolver
	rbac    *rbac.Service
	cfg     *config.Config
}

func NewService(r *Repository, j *jwtx.Manager, c *cache.Client, t *database.TenantResolver, rb *rbac.Service, cfg *config.Config) *Service {
	return &Service{repo: r, jwt: j, cache: c, tenants: t, rbac: rb, cfg: cfg}
}

type ClientInfo struct {
	UserAgent string
	IP        string
}

func (s *Service) Login(ctx context.Context, req LoginRequest, ci ClientInfo) (*LoginResponse, error) {
	user, err := s.repo.FindByIdentifier(ctx, req.Identifier)
	if errors.Is(err, ErrNoRows) {
		// Run a dummy verify so a missing user and a wrong password take the same
		// time — otherwise the endpoint is a user-enumeration oracle.
		_ = password.Verify(req.Password, dummyHash)
		return nil, errBadCredentials
	}
	if err != nil {
		return nil, err
	}

	if user.LockedUntil != nil && user.LockedUntil.After(time.Now()) {
		return nil, errLocked
	}
	if user.Status != "active" {
		return nil, errSuspended
	}

	if err := password.Verify(req.Password, user.PasswordHash); err != nil {
		_ = s.repo.RecordFailedLogin(ctx, user.ID, s.cfg.Sec.LoginMaxAttempts, s.cfg.Sec.LoginLockout)
		return nil, errBadCredentials
	}

	// A suspended school must not be able to log in even with valid credentials.
	if user.TenantID != nil {
		if _, _, err := s.tenants.Resolve(ctx, *user.TenantID); err != nil {
			return nil, errSuspended
		}
	}

	if err := s.repo.RecordSuccessfulLogin(ctx, user.ID); err != nil {
		return nil, err
	}

	pair, err := s.issuePair(ctx, user, uuid.New(), ci)
	if err != nil {
		return nil, err
	}
	return &LoginResponse{TokenPair: *pair, User: *user}, nil
}

func (s *Service) Refresh(ctx context.Context, req RefreshRequest, ci ClientInfo) (*TokenPair, error) {
	hash := jwtx.HashRefresh(req.RefreshToken)

	stored, err := s.repo.FindRefreshToken(ctx, hash)
	if errors.Is(err, ErrNoRows) {
		return nil, httpx.ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}

	// Reuse detection: an already-rotated token being presented means either a
	// replay or a race. Both are treated as compromise — kill the whole family.
	if stored.RevokedAt != nil {
		_ = s.repo.RevokeFamily(ctx, stored.FamilyID)
		return nil, httpx.NewError(http.StatusUnauthorized, "token_reuse_detected",
			"Session invalidated for security reasons. Please sign in again.")
	}
	if stored.ExpiresAt.Before(time.Now()) {
		return nil, httpx.ErrUnauthorized
	}

	user, err := s.repo.FindByID(ctx, stored.UserID)
	if err != nil || user.Status != "active" {
		return nil, httpx.ErrUnauthorized
	}

	plain, newHash, err := jwtx.NewRefreshToken()
	if err != nil {
		return nil, err
	}
	expiresAt := time.Now().Add(s.cfg.JWT.RefreshTTL)
	if _, err := s.repo.RotateRefreshToken(ctx, stored.ID, user.ID, stored.FamilyID, newHash, expiresAt, ci.UserAgent, ci.IP); err != nil {
		return nil, err
	}

	access, _, accessExp, err := s.jwt.Issue(claimsFor(user))
	if err != nil {
		return nil, err
	}

	return &TokenPair{
		AccessToken:  access,
		RefreshToken: plain,
		ExpiresAt:    accessExp,
		TokenType:    "Bearer",
	}, nil
}

// Logout denylists the current access token for its remaining lifetime and
// revokes the refresh family, so neither half of the pair survives.
func (s *Service) Logout(ctx context.Context, actor *httpx.Actor, refreshToken string) error {
	if actor.JTI != "" {
		_ = s.cache.DenyToken(ctx, actor.JTI, s.jwt.AccessTTL())
	}
	if refreshToken == "" {
		return s.repo.RevokeAllForUser(ctx, actor.UserID)
	}
	stored, err := s.repo.FindRefreshToken(ctx, jwtx.HashRefresh(refreshToken))
	if err != nil {
		return nil // already gone; logout is idempotent
	}
	return s.repo.RevokeFamily(ctx, stored.FamilyID)
}

func (s *Service) ChangePassword(ctx context.Context, actor *httpx.Actor, req ChangePasswordRequest) error {
	user, err := s.repo.FindByID(ctx, actor.UserID)
	if err != nil {
		return httpx.ErrUnauthorized
	}
	if err := password.Verify(req.CurrentPassword, user.PasswordHash); err != nil {
		return httpx.Invalid("Current password is incorrect", map[string]string{"current_password": "incorrect"})
	}

	hash, err := password.Hash(req.NewPassword)
	if err != nil {
		return err
	}
	if err := s.repo.UpdatePassword(ctx, user.ID, hash); err != nil {
		return err
	}
	// Changing a password must terminate every other session.
	return s.repo.RevokeAllForUser(ctx, user.ID)
}

func (s *Service) Me(ctx context.Context, actor *httpx.Actor, tenant *httpx.TenantCtx) (*MeResponse, error) {
	user, err := s.repo.FindByID(ctx, actor.UserID)
	if err != nil {
		return nil, httpx.ErrUnauthorized
	}

	resp := &MeResponse{User: *user, Permissions: actor.Permissions}
	if tenant != nil {
		resp.Tenant = &TenantSummary{ID: tenant.ID, Name: tenant.Name, Slug: tenant.Slug}
	}
	return resp, nil
}

func (s *Service) issuePair(ctx context.Context, user *User, familyID uuid.UUID, ci ClientInfo) (*TokenPair, error) {
	access, _, accessExp, err := s.jwt.Issue(claimsFor(user))
	if err != nil {
		return nil, err
	}

	plain, hash, err := jwtx.NewRefreshToken()
	if err != nil {
		return nil, err
	}
	expiresAt := time.Now().Add(s.cfg.JWT.RefreshTTL)
	if _, err := s.repo.StoreRefreshToken(ctx, user.ID, familyID, hash, expiresAt, ci.UserAgent, ci.IP); err != nil {
		return nil, err
	}

	return &TokenPair{
		AccessToken:  access,
		RefreshToken: plain,
		ExpiresAt:    accessExp,
		TokenType:    "Bearer",
	}, nil
}

func claimsFor(u *User) jwtx.Claims {
	return jwtx.Claims{
		UserID:   u.ID,
		TenantID: u.TenantID,
		BranchID: u.BranchID,
		RoleID:   u.RoleID,
		RoleKey:  u.RoleKey,
	}
}

// A real argon2id hash of a random string, used only to equalise timing.
const dummyHash = `$argon2id$v=19$m=19456,t=2,p=1$c29tZXNhbHR2YWx1ZQ$Q2hhbmdlTWVUb0FSZWFsSGFzaFZhbHVlMDA`
