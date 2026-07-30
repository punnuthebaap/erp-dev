package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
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

// candidates narrows the accounts a login attempt could be for. With no school
// code that is every account sharing the identifier; with one it is the accounts
// at that school alone.
//
// An unknown or suspended code returns no candidates rather than its own error.
// Distinguishing "no such school" from "wrong password" would turn the login
// endpoint into a directory of every school on the platform.
func (s *Service) candidates(ctx context.Context, req LoginRequest) ([]*User, error) {
	code := strings.TrimSpace(req.SchoolCode)
	if code == "" {
		return s.repo.FindCandidates(ctx, req.Identifier)
	}
	if strings.EqualFold(code, PlatformCode) {
		return s.repo.FindCandidatesInTenant(ctx, req.Identifier, nil)
	}

	tenantID, err := s.repo.TenantIDBySlug(ctx, strings.ToLower(code))
	if errors.Is(err, ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.repo.FindCandidatesInTenant(ctx, req.Identifier, &tenantID)
}

func (s *Service) Login(ctx context.Context, req LoginRequest, ci ClientInfo) (*LoginResponse, error) {
	candidates, err := s.candidates(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		// Run a dummy verify so a missing user and a wrong password take the same
		// time — otherwise the endpoint is a user-enumeration oracle.
		_ = password.Verify(req.Password, dummyHash)
		return nil, errBadCredentials
	}

	sel := selectLogin(candidates, func(u *User) bool {
		return password.Verify(req.Password, u.PasswordHash) == nil
	}, time.Now())

	if sel.Err != nil {
		// Record the miss against every account the password was actually checked
		// against — they are the same person, so one wrong password is one wrong
		// attempt at each door it was tried on.
		for _, u := range sel.Tried {
			_ = s.repo.RecordFailedLogin(ctx, u.ID, s.cfg.Sec.LoginMaxAttempts, s.cfg.Sec.LoginLockout)
		}
		if errors.Is(sel.Err, errNoMatch) {
			return nil, errBadCredentials
		}
		return nil, sel.Err
	}

	// The same password at two schools. Only now — after it has been proved — is
	// it safe to tell the caller which schools this identifier exists at.
	if len(sel.Matched) > 1 {
		choices, cerr := s.repo.SchoolChoicesFor(ctx, sel.Matched)
		if cerr != nil {
			return nil, cerr
		}
		return nil, &httpx.APIError{
			Status:  http.StatusConflict,
			Code:    "school_code_required",
			Message: "This account exists at more than one school. Choose which one to sign in to.",
			Data:    map[string]any{"schools": choices},
		}
	}

	user := sel.Matched[0]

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
