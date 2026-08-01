package httpx

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

// These tests exist because of a real leak, and they are written to keep it
// closed rather than to exercise the functions for their own sake.
//
// The dues register in R3 stage 4 applied BranchFilter and nothing else. That
// reads as correctly scoped — and for a parent it returns their *branch*, so the
// register happily listed every other family's outstanding fees and guardian
// phone numbers. It was invisible in a demo with one family.

func actor(branch *uuid.UUID, perms map[string]string) *Actor {
	return &Actor{
		UserID:      uuid.New(),
		TenantID:    ptr(uuid.New()),
		BranchID:    branch,
		Permissions: perms,
	}
}

func ptr[T any](v T) *T { return &v }

// The trap, stated as a test: BranchFilter does NOT reduce an 'own' actor to
// nothing. Anyone reading this should see why a second check is required.
func TestBranchFilterDoesNotConfineOwnScope(t *testing.T) {
	branch := uuid.New()
	parent := actor(&branch, map[string]string{"fee.read": "own"})

	got := BranchFilter(parent, "fee.read")

	if got == nil {
		t.Fatal("BranchFilter returned nil for an 'own' actor — if this ever changes, " +
			"DenyOwnScope is still required, but this test's premise is stale")
	}
	if *got != branch {
		t.Fatalf("BranchFilter = %v, want the actor's branch %v", *got, branch)
	}
	// So a query filtered only by this returns the whole branch to a parent.
}

func TestDenyOwnScopeRefusesParentsAndStudents(t *testing.T) {
	branch := uuid.New()

	for _, role := range []string{"parent", "student"} {
		a := actor(&branch, map[string]string{"fee.read": "own"})
		if err := DenyOwnScope(a, "fee.read"); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: DenyOwnScope = %v, want ErrForbidden", role, err)
		}
	}
}

func TestDenyOwnScopeAllowsStaff(t *testing.T) {
	branch := uuid.New()

	cases := []struct {
		name  string
		actor *Actor
	}{
		{"branch-scoped clerk", actor(&branch, map[string]string{"fee.read": "branch"})},
		{"school-wide admin", actor(nil, map[string]string{"fee.read": "school"})},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := DenyOwnScope(c.actor, "fee.read"); err != nil {
				t.Errorf("staff must keep their reports: %v", err)
			}
		})
	}
}

// A permission the actor does not hold at all is the middleware's job, not this
// helper's. It must not accidentally *grant* anything by answering nil.
func TestDenyOwnScopeIgnoresUnheldPermissions(t *testing.T) {
	branch := uuid.New()
	a := actor(&branch, map[string]string{"attendance.read": "own"})

	if err := DenyOwnScope(a, "fee.read"); err != nil {
		t.Errorf("DenyOwnScope = %v; RequirePermission rejects this case before the service runs", err)
	}
}

// A nil actor fails closed, inheriting IsOwnScope's existing choice to treat
// "no actor" as maximally restricted. Nothing should reach a service without one
// — MustActor rejects first — so the only way here is a wiring mistake, and a
// wiring mistake should refuse rather than hand over a branch-wide register.
func TestDenyOwnScopeNilActorFailsClosed(t *testing.T) {
	if err := DenyOwnScope(nil, "fee.read"); !errors.Is(err, ErrForbidden) {
		t.Errorf("DenyOwnScope(nil) = %v, want ErrForbidden", err)
	}
}

func TestBranchFilterSchoolScopeIsUnrestricted(t *testing.T) {
	branch := uuid.New()
	admin := actor(&branch, map[string]string{"fee.read": "school"})

	if got := BranchFilter(admin, "fee.read"); got != nil {
		t.Errorf("BranchFilter = %v, want nil for school scope", got)
	}
}

// An actor holding no permission at all falls back to their own branch rather
// than to the whole school — the safe reading if middleware were ever bypassed.
func TestBranchFilterUnknownPermissionFallsBackToBranch(t *testing.T) {
	branch := uuid.New()
	a := actor(&branch, map[string]string{})

	got := BranchFilter(a, "fee.read")
	if got == nil || *got != branch {
		t.Errorf("BranchFilter = %v, want the actor's own branch", got)
	}
}
