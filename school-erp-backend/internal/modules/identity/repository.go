package identity

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNoRows = errors.New("not found")

// Repository is the tenant-schema half: the queue itself and the three subject
// tables. Every method takes a pgx.Tx, never a pool, exactly like every other
// repository in the codebase.
type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

// Enqueue records that a subject should get a login. It runs inside the same
// transaction as the admission or staff creation that caused it, which is the
// whole point: the intent commits atomically with the record it is about, even
// though the login itself cannot.
//
// ON CONFLICT DO NOTHING makes a re-submitted admission or a re-run backfill
// harmless.
func (r *Repository) Enqueue(ctx context.Context, tx pgx.Tx, subjectType string, subjectID, branchID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO login_provisioning (subject_type, subject_id, branch_id)
		VALUES ($1, $2, $3)
		ON CONFLICT (subject_type, subject_id) DO NOTHING`,
		subjectType, subjectID, branchID)
	return err
}

// ClaimPending takes the next batch of queued rows.
//
// FOR UPDATE SKIP LOCKED for the same reason the notification dispatcher uses
// it: two workers claim disjoint batches instead of one waiting on the other's
// transaction. Attempts is incremented on claim rather than on failure, so a row
// that makes the worker crash runs out of attempts instead of poisoning the
// queue forever — the same ordering the R2 dispatcher settled on.
func (r *Repository) ClaimPending(ctx context.Context, tx pgx.Tx, limit, maxAttempts int) ([]Request, error) {
	rows, err := tx.Query(ctx, `
		UPDATE login_provisioning SET attempts = attempts + 1, updated_at = now()
		 WHERE id IN (
		       SELECT id FROM login_provisioning
		        WHERE status = 'pending' AND attempts < $2
		        ORDER BY created_at
		        LIMIT $1
		        FOR UPDATE SKIP LOCKED)
		RETURNING id, subject_type, subject_id, branch_id, status, attempts`,
		limit, maxAttempts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Request
	for rows.Next() {
		var q Request
		if err := rows.Scan(&q.ID, &q.SubjectType, &q.SubjectID, &q.BranchID, &q.Status, &q.Attempts); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// LoadSubject reads the person a request refers to.
func (r *Repository) LoadSubject(ctx context.Context, tx pgx.Tx, subjectType string, id uuid.UUID) (*Subject, error) {
	var (
		s     Subject
		query string
		role  string
	)

	switch subjectType {
	case SubjectStudent:
		role = "student"
		query = `SELECT id, trim(first_name || ' ' || coalesce(last_name, '')),
		                coalesce(email::text, ''), coalesce(phone, ''), branch_id
		           FROM students WHERE id = $1 AND status = 'active'`
	case SubjectGuardian:
		role = "parent"
		// The guardian's branch comes from their student; guardians have no
		// branch of their own.
		query = `SELECT g.id, g.name, coalesce(g.email::text, ''), coalesce(g.phone, ''), s.branch_id
		           FROM guardians g JOIN students s ON s.id = g.student_id
		          WHERE g.id = $1`
	case SubjectStaff:
		role = "teacher"
		query = `SELECT id, trim(first_name || ' ' || coalesce(last_name, '')),
		                coalesce(email::text, ''), coalesce(phone, ''), branch_id
		           FROM staff WHERE id = $1 AND status <> 'left'`
	default:
		return nil, fmt.Errorf("unknown subject type %q", subjectType)
	}

	err := tx.QueryRow(ctx, query, id).Scan(&s.ID, &s.FullName, &s.Email, &s.Phone, &s.BranchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	s.RoleKey = role
	return &s, nil
}

// CurrentUserID reports the login already linked to a subject, if any. A request
// whose subject is already linked is finished, not repeated — this is what makes
// the job idempotent under retry.
func (r *Repository) CurrentUserID(ctx context.Context, tx pgx.Tx, subjectType string, id uuid.UUID) (*uuid.UUID, error) {
	table, err := subjectTable(subjectType)
	if err != nil {
		return nil, err
	}
	var uid *uuid.UUID
	err = tx.QueryRow(ctx, fmt.Sprintf(`SELECT user_id FROM %s WHERE id = $1`, table), id).Scan(&uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoRows
	}
	return uid, err
}

// LinkUser points a subject row at its new login.
func (r *Repository) LinkUser(ctx context.Context, tx pgx.Tx, subjectType string, id, userID uuid.UUID) error {
	table, err := subjectTable(subjectType)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		fmt.Sprintf(`UPDATE %s SET user_id = $2, updated_at = now() WHERE id = $1`, table), id, userID)
	return err
}

// subjectTable maps a subject type to its table. The switch is exhaustive and
// the default errors rather than defaulting, because this value is interpolated
// into SQL — a silent fallthrough here would be an injection point.
func subjectTable(subjectType string) (string, error) {
	switch subjectType {
	case SubjectStudent:
		return "students", nil
	case SubjectGuardian:
		return "guardians", nil
	case SubjectStaff:
		return "staff", nil
	default:
		return "", fmt.Errorf("unknown subject type %q", subjectType)
	}
}

// RoleIDByKey resolves a seeded role in this school's schema.
func (r *Repository) RoleIDByKey(ctx context.Context, tx pgx.Tx, key string) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM roles WHERE key = $1`, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNoRows
	}
	return id, err
}

func (r *Repository) MarkProvisioned(ctx context.Context, tx pgx.Tx, id, userID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		UPDATE login_provisioning
		   SET status = 'provisioned', user_id = $2, reason = NULL, last_error = NULL, updated_at = now()
		 WHERE id = $1`, id, userID)
	return err
}

// MarkTerminal records an outcome that will not be retried — 'skipped' when the
// person has no contactable identifier, 'conflict' when the identifier already
// belongs to somebody else at this school. Both need a human edit, so retrying
// them would just burn attempts and hide the real list.
func (r *Repository) MarkTerminal(ctx context.Context, tx pgx.Tx, id uuid.UUID, status, reason string) error {
	_, err := tx.Exec(ctx, `
		UPDATE login_provisioning SET status = $2, reason = $3, updated_at = now()
		 WHERE id = $1`, id, status, reason)
	return err
}

// RecordError leaves the row pending so it is retried, but remembers why.
func (r *Repository) RecordError(ctx context.Context, tx pgx.Tx, id uuid.UUID, msg string) error {
	_, err := tx.Exec(ctx, `
		UPDATE login_provisioning SET last_error = $2, updated_at = now()
		 WHERE id = $1`, id, msg)
	return err
}

// BackfillQueue enqueues every existing person who has no login yet. It is the
// one-off for schools whose students were admitted before this stage shipped,
// and it is safe to run repeatedly.
func (r *Repository) BackfillQueue(ctx context.Context, tx pgx.Tx) (int64, error) {
	tag, err := tx.Exec(ctx, `
		INSERT INTO login_provisioning (subject_type, subject_id, branch_id)
		SELECT 'student', s.id, s.branch_id FROM students s
		 WHERE s.user_id IS NULL AND s.status = 'active'
		UNION ALL
		SELECT 'guardian', g.id, s.branch_id FROM guardians g
		  JOIN students s ON s.id = g.student_id
		 WHERE g.user_id IS NULL AND s.status = 'active'
		   -- Only the primary guardian. Provisioning a login for every father,
		   -- mother and guardian on file triples the account count to serve one
		   -- family, and the second parent can be added deliberately.
		   AND g.is_primary
		UNION ALL
		SELECT 'staff', st.id, st.branch_id FROM staff st
		 WHERE st.user_id IS NULL AND st.status <> 'left'
		ON CONFLICT (subject_type, subject_id) DO NOTHING`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ─── control-schema half ─────────────────────────────────────────────────────

// ControlRepository writes control.users. It holds a pool rather than a Tx
// because it is, by construction, a different database from the tenant
// transaction — that is the constraint this whole module is built around.
type ControlRepository struct{ pool *pgxpool.Pool }

func NewControlRepository(p *pgxpool.Pool) *ControlRepository {
	return &ControlRepository{pool: p}
}

// FindUserByIdentifier looks for an existing login at this school. Used to tell
// "already provisioned" apart from "somebody else has this phone number".
func (r *ControlRepository) FindUserByIdentifier(ctx context.Context, tenantID uuid.UUID, identifier string) (uuid.UUID, string, error) {
	var (
		id   uuid.UUID
		role string
	)
	err := r.pool.QueryRow(ctx, `
		SELECT id, role_key FROM control.users
		 WHERE tenant_id = $1 AND status <> 'deleted'
		   AND (email = $2::citext OR phone = $2)
		 LIMIT 1`, tenantID, identifier).Scan(&id, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", ErrNoRows
	}
	return id, role, err
}

// CreateUser inserts the login.
//
// status 'invited' and must_change_password are both deliberate: the account is
// real enough to sign in with, and useless for anything else until the person
// picks their own password.
func (r *ControlRepository) CreateUser(ctx context.Context, tenantID, branchID, roleID uuid.UUID,
	roleKey, fullName, email, phone, passwordHash string) (uuid.UUID, error) {

	var id uuid.UUID
	err := r.pool.QueryRow(ctx, `
		INSERT INTO control.users
		    (tenant_id, branch_id, role_id, role_key, full_name, email, phone,
		     password_hash, status, must_change_password)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6,'')::citext, NULLIF($7,''), $8, 'invited', true)
		RETURNING id`,
		tenantID, branchID, roleID, roleKey, fullName, email, phone, passwordHash,
	).Scan(&id)
	return id, err
}

// DeleteUser removes a login. Used only to undo a control.users insert whose
// tenant-side link then failed — without it, a failure between the two writes
// would leave an account nobody can see or reach.
func (r *ControlRepository) DeleteUser(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM control.users WHERE id = $1`, id)
	return err
}
