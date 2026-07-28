package httpx

import "github.com/google/uuid"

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
