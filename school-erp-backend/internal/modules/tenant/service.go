package tenant

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/school-erp/backend/internal/httpx"
	"github.com/school-erp/backend/internal/platform/database"
	"github.com/school-erp/backend/pkg/password"
)

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,48}[a-z0-9]$`)

type Service struct {
	control  *ControlRepository
	repo     *Repository
	resolver *database.TenantResolver
	log      *slog.Logger
}

func NewService(c *ControlRepository, r *Repository, res *database.TenantResolver, log *slog.Logger) *Service {
	return &Service{control: c, repo: r, resolver: res, log: log}
}

// Provision creates a school end to end. It is not a single database transaction
// because CREATE SCHEMA plus N migrations cannot be rolled back cleanly alongside
// the control-row insert; instead we compensate explicitly on failure. The tenant
// row stays in 'provisioning' until every step succeeds, so a half-built school
// can never be logged into.
func (s *Service) Provision(ctx context.Context, req ProvisionRequest) (*ProvisionResponse, error) {
	slug := strings.ToLower(strings.TrimSpace(req.Slug))
	if !slugRe.MatchString(slug) {
		return nil, httpx.Invalid("Slug must be lowercase letters, digits and hyphens",
			map[string]string{"slug": "invalid_format"})
	}
	schemaName := "school_" + strings.ReplaceAll(slug, "-", "_")

	school, err := s.control.CreateSchool(ctx, req.Name, slug, schemaName, req.ContactEmail, req.ContactPhone)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, httpx.NewError(http.StatusConflict, "slug_taken", "A school with this slug already exists")
		}
		return nil, err
	}

	rollback := func(reason string, cause error) {
		s.log.Error("provisioning failed, rolling back", "slug", slug, "step", reason, "error", cause)
		if err := s.control.DeleteSchool(ctx, school.ID); err != nil {
			s.log.Error("rollback failed — orphan tenant row", "tenant_id", school.ID, "error", err)
		}
	}

	migrations, err := database.LoadMigrations("tenant")
	if err != nil {
		rollback("load_migrations", err)
		return nil, err
	}

	pool := s.resolver.Cluster().Primary()
	applied, err := database.ApplyToSchema(ctx, pool, schemaName, migrations)
	if err != nil {
		rollback("apply_migrations", err)
		return nil, fmt.Errorf("provision %s: %w", slug, err)
	}

	// Primary branch + first admin, inside one tenant transaction.
	tx, err := database.BeginTenantTx(ctx, pool, schemaName, uuid.Nil.String(), "school")
	if err != nil {
		rollback("begin_tx", err)
		return nil, err
	}
	branch, err := s.repo.CreateBranch(ctx, tx, CreateBranchRequest{
		Name: req.BranchName, Code: req.BranchCode,
	}, true)
	if err != nil {
		_ = tx.Rollback(ctx)
		rollback("create_branch", err)
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		rollback("commit_branch", err)
		return nil, err
	}

	roleID, err := RoleIDByKey(ctx, pool, schemaName, "super_admin")
	if err != nil {
		rollback("resolve_role", err)
		return nil, err
	}

	hash, err := password.Hash(req.AdminPassword)
	if err != nil {
		rollback("hash_password", err)
		return nil, err
	}
	adminID, err := s.control.CreateUser(ctx, school.ID, branch.ID, roleID, "super_admin",
		req.AdminName, req.AdminEmail, req.AdminPhone, hash)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			rollback("create_admin", err)
			return nil, httpx.NewError(http.StatusConflict, "email_taken",
				"That admin email or phone is already registered")
		}
		rollback("create_admin", err)
		return nil, err
	}

	if err := s.control.MarkActive(ctx, school.ID); err != nil {
		return nil, err
	}
	s.resolver.Invalidate(school.ID)
	school.Status = "active"

	s.log.Info("school provisioned", "slug", slug, "schema", schemaName, "migrations", applied)
	return &ProvisionResponse{School: *school, Branch: *branch, AdminID: adminID.String(), Applied: applied}, nil
}

func (s *Service) ListSchools(ctx context.Context) ([]School, error) {
	return s.control.ListSchools(ctx)
}

func (s *Service) ListBranches(c *gin.Context) ([]Branch, error) {
	return s.repo.ListBranches(c.Request.Context(), httpx.Tx(c))
}

func (s *Service) CreateBranch(c *gin.Context, req CreateBranchRequest) (*Branch, error) {
	b, err := s.repo.CreateBranch(c.Request.Context(), httpx.Tx(c), req, false)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			return nil, httpx.NewError(http.StatusConflict, "code_taken", "A branch with this code already exists")
		}
		return nil, err
	}
	return b, nil
}

func (s *Service) ListRoles(c *gin.Context) ([]Role, error) {
	return s.repo.ListRoles(c.Request.Context(), httpx.Tx(c))
}
