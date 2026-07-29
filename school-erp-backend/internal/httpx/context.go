package httpx

import (
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	CtxRequestID = "request_id"
	CtxActor     = "actor"
	CtxTenant    = "tenant"
	CtxTx        = "tx"
	// CtxAfterCommit holds a func() the tenant middleware runs once the request
	// transaction has committed. Enqueuing a background job is the motivating
	// case: a job that starts before the commit can read rows that are about to
	// be rolled back, or none at all.
	CtxAfterCommit = "after_commit"
)

// Actor is the authenticated caller, assembled once by the auth middleware and
// read everywhere else. Handlers never re-parse the JWT.
type Actor struct {
	UserID   uuid.UUID
	TenantID *uuid.UUID
	BranchID *uuid.UUID
	RoleID   *uuid.UUID
	RoleKey  string
	JTI      string

	// Permissions maps permission code -> scope ('own' | 'branch' | 'school').
	Permissions map[string]string
}

func (a *Actor) IsPlatformAdmin() bool { return a.TenantID == nil }

// Can reports whether the actor holds a permission and returns its scope.
func (a *Actor) Can(code string) (string, bool) {
	if a == nil {
		return "", false
	}
	s, ok := a.Permissions[code]
	return s, ok
}

// TenantCtx carries the resolved school for this request.
type TenantCtx struct {
	ID     uuid.UUID
	Slug   string
	Schema string
	Name   string
}

func RequestID(c *gin.Context) string {
	if v, ok := c.Get(CtxRequestID); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func GetActor(c *gin.Context) *Actor {
	if v, ok := c.Get(CtxActor); ok {
		if a, ok := v.(*Actor); ok {
			return a
		}
	}
	return nil
}

func MustActor(c *gin.Context) *Actor {
	a := GetActor(c)
	if a == nil {
		panic("actor missing — route is not behind RequireAuth")
	}
	return a
}

func GetTenant(c *gin.Context) *TenantCtx {
	if v, ok := c.Get(CtxTenant); ok {
		if t, ok := v.(*TenantCtx); ok {
			return t
		}
	}
	return nil
}

// Tx returns the request-scoped transaction, already pinned to the tenant schema.
// Every repository takes this rather than a pool, which is what guarantees a
// request can never touch two schemas.
func Tx(c *gin.Context) pgx.Tx {
	if v, ok := c.Get(CtxTx); ok {
		if tx, ok := v.(pgx.Tx); ok {
			return tx
		}
	}
	panic("tx missing — route is not behind TenantTx middleware")
}
