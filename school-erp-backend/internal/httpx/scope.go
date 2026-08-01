package httpx

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// BranchFilter turns a permission's scope into a concrete query filter.
//
//	nil  → no branch restriction (school-wide: trust/management users)
//	&id  → restrict every query to this branch
//
// Repositories must apply the result. The RBAC middleware only answers "may this
// role touch this module at all"; how *much* it may see is decided here, and a
// repository that ignores it silently widens a branch user to the whole school.
//
// 'own' scope (students and parents seeing only their own records) narrows
// further than a branch and is applied per module, since "own" means a different
// join in each one.
// DenyOwnScope refuses a branch-wide report to a holder of 'own' scope.
//
// This closes a trap that BranchFilter sets for its own callers. For an 'own'
// actor BranchFilter returns their *branch*, not nothing — so a report that only
// applies BranchFilter reads as correctly scoped while actually showing a parent
// every family in the school. It is invisible in a demo with one family and
// obvious in production, which is the worst combination.
//
// Any listing that crosses students — a dues register, a day book, a roster —
// must call this. Per-student endpoints do not: they narrow with the module's own
// 'own' join, because "own" means a different join in each module.
func DenyOwnScope(a *Actor, code PermissionCode) error {
	if IsOwnScope(a, code) {
		return ErrForbidden
	}
	return nil
}

func BranchFilter(a *Actor, code PermissionCode) *uuid.UUID {
	if a == nil {
		return nil
	}
	// Platform admins never reach tenant-scoped routes, but be explicit.
	if a.IsPlatformAdmin() {
		return nil
	}

	scope, ok := a.Can(string(code))
	if !ok {
		// No permission at all — the middleware should already have rejected the
		// request. Returning the user's own branch is the safe reading either way.
		return a.BranchID
	}

	switch scope {
	case "school":
		return nil
	default: // "branch", "own", and anything unrecognised
		return a.BranchID
	}
}

// PermissionCode is a light alias so call sites read as
// BranchFilter(actor, "student.read") without stringly-typed noise elsewhere.
type PermissionCode = string

// IsOwnScope reports whether the actor is limited to their own records for this
// permission — the parent and student case.
func IsOwnScope(a *Actor, code PermissionCode) bool {
	if a == nil {
		return true
	}
	scope, ok := a.Can(code)
	return ok && scope == "own"
}

// ResolveWriteBranch decides which branch a write lands in.
//
// A branch-scoped user always writes to their own branch, and any branch_id they
// sent is ignored rather than trusted — otherwise an Admin could create a class
// in a sibling campus by editing one field in the request.
//
// A school-scoped user (super_admin) has no branch of their own, so they have to
// say which one they mean. Except when there is only one: demanding that a
// single-campus school name its only branch is friction with no safety value,
// and it made the school's *own super_admin* unable to create a class or publish
// a notice from the web app at all — the forms have no branch field because
// almost every school has one campus.
//
// This lives in httpx rather than in each module because four modules had grown
// their own copy of it, and a rule about who may write where should not be
// something four files agree on by coincidence.
func ResolveWriteBranch(ctx context.Context, tx pgx.Tx, a *Actor, requested *uuid.UUID, code PermissionCode) (uuid.UUID, error) {
	if scoped := BranchFilter(a, code); scoped != nil {
		return *scoped, nil
	}
	if requested != nil {
		return *requested, nil
	}

	var (
		id    *uuid.UUID
		count int
	)
	// Two scalar subqueries rather than an aggregate: Postgres has no min(uuid),
	// and the ordered form also lets the single-branch answer be the *primary*
	// branch rather than whichever row sorted first.
	if err := tx.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM branches WHERE is_active),
		       (SELECT id FROM branches WHERE is_active
		         ORDER BY is_primary DESC, created_at LIMIT 1)`,
	).Scan(&count, &id); err != nil {
		return uuid.Nil, err
	}

	switch {
	case count == 0 || id == nil:
		// Only reachable if every branch has been deactivated, which the school
		// has to have done on purpose.
		return uuid.Nil, Invalid("This school has no active branch to write to",
			map[string]string{"branch_id": "no_active_branch"})
	case count == 1:
		return *id, nil
	default:
		return uuid.Nil, Invalid("branch_id is required: this school has more than one branch",
			map[string]string{"branch_id": "required"})
	}
}
