package rbac

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/school-erp/backend/internal/platform/cache"
)

const permTTL = 10 * time.Minute

// Service resolves a role's permission set. It is queried on every authenticated
// request, so it is cached in Redis and invalidated explicitly whenever a role is
// edited — never by TTL alone, because a revoked permission must take effect now.
type Service struct {
	cache *cache.Client
}

func NewService(c *cache.Client) *Service { return &Service{cache: c} }

// PermissionsFor returns permission code -> scope for a role inside a school.
// It runs outside the request transaction because it must execute before the
// transaction is opened, so it takes the pool and qualifies the schema directly.
func (s *Service) PermissionsFor(ctx context.Context, pool *pgxpool.Pool, schema string, tenantID, roleID uuid.UUID) (map[string]string, error) {
	key := cache.PermKey(tenantID.String(), roleID.String())

	var cached map[string]string
	if ok, err := s.cache.GetJSON(ctx, key, &cached); err == nil && ok {
		return cached, nil
	}

	q := fmt.Sprintf(
		`SELECT permission_code, scope FROM %s.role_permissions WHERE role_id = $1`,
		pgx.Identifier{schema}.Sanitize(),
	)
	rows, err := pool.Query(ctx, q, roleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	perms := make(map[string]string)
	for rows.Next() {
		var code, scope string
		if err := rows.Scan(&code, &scope); err != nil {
			return nil, err
		}
		perms[code] = scope
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	_ = s.cache.SetJSON(ctx, key, perms, permTTL)
	return perms, nil
}

// Invalidate must be called by every write path that touches roles or
// role_permissions. Forgetting this is the classic RBAC bug: the UI says the
// permission is gone, the API keeps honouring it for ten minutes.
func (s *Service) Invalidate(ctx context.Context, tenantID, roleID uuid.UUID) error {
	return s.cache.Del(ctx, cache.PermKey(tenantID.String(), roleID.String()))
}
