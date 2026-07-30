package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/internal/platform/database"
	"github.com/school-erp/backend/pkg/logger"
	"github.com/school-erp/backend/pkg/password"
)

// seed creates one demo login per role in an existing school, so every role in
// the product can actually be signed into during development.
//
//	go run ./cmd/seed -school dps-ranchi
//
// Refuses to run when APP_ENV=production: it writes known passwords.
//
// R1 replaces this for students and parents — those accounts will be provisioned
// by the admission flow, not by a seeder.

type demoUser struct {
	roleKey string
	name    string
	email   string
}

var demoUsers = []demoUser{
	{"admin", "Anita Verma", "admin@%s.local"},
	{"teacher", "Rahul Mehta", "teacher@%s.local"},
	{"accountant", "Sunil Gupta", "accountant@%s.local"},
	{"receptionist", "Priya Nair", "reception@%s.local"},
	{"librarian", "Imran Khan", "librarian@%s.local"},
	{"student", "Aarav Sharma", "student@%s.local"},
	{"parent", "Meera Sharma", "parent@%s.local"},
}

const demoPassword = "Demo@Pass2026"

func main() {
	slug := flag.String("school", "", "school slug to seed (required)")
	pass := flag.String("password", demoPassword, "password for every demo user")
	flag.Parse()

	if *slug == "" {
		fmt.Fprintln(os.Stderr, "usage: seed -school <slug>")
		os.Exit(2)
	}

	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	if cfg.App.IsProd() {
		fmt.Fprintln(os.Stderr, "seed refuses to run with APP_ENV=production")
		os.Exit(1)
	}
	log := logger.New(cfg.App.LogLevel, "seed")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cluster, err := database.NewCluster(ctx, cfg.DB.URL, 4, 1)
	if err != nil {
		log.Error("database connect failed", "error", err)
		os.Exit(1)
	}
	defer cluster.Close()
	pool := cluster.Primary()

	var tenantID uuid.UUID
	var schema string
	err = pool.QueryRow(ctx,
		`SELECT id, schema_name FROM control.tenants WHERE slug = $1 AND status = 'active'`, *slug,
	).Scan(&tenantID, &schema)
	if errors.Is(err, pgx.ErrNoRows) {
		log.Error("school not found — provision it first via POST /api/v1/schools", "slug", *slug)
		os.Exit(1)
	}
	if err != nil {
		log.Error("lookup school", "error", err)
		os.Exit(1)
	}

	var branchID uuid.UUID
	if err := pool.QueryRow(ctx, fmt.Sprintf(
		`SELECT id FROM %s.branches ORDER BY is_primary DESC, created_at LIMIT 1`,
		pgx.Identifier{schema}.Sanitize(),
	)).Scan(&branchID); err != nil {
		log.Error("no branch in school", "schema", schema, "error", err)
		os.Exit(1)
	}

	hash, err := password.Hash(*pass)
	if err != nil {
		log.Error("hash password", "error", err)
		os.Exit(1)
	}

	fmt.Printf("\nSeeding demo logins for %q (schema %s)\n\n", *slug, schema)
	fmt.Printf("  %-14s %-34s %s\n", "ROLE", "EMAIL", "PASSWORD")
	fmt.Printf("  %-14s %-34s %s\n", "----", "-----", "--------")

	for _, u := range demoUsers {
		email := fmt.Sprintf(u.email, *slug)

		var roleID uuid.UUID
		if err := pool.QueryRow(ctx, fmt.Sprintf(
			`SELECT id FROM %s.roles WHERE key = $1`, pgx.Identifier{schema}.Sanitize(),
		), u.roleKey).Scan(&roleID); err != nil {
			log.Error("role missing", "role", u.roleKey, "error", err)
			continue
		}

		// Upsert so re-running the seeder resets passwords rather than failing.
		_, err := pool.Exec(ctx, `
			INSERT INTO control.users
				(tenant_id, branch_id, role_id, role_key, full_name, email, password_hash, status)
			VALUES ($1, $2, $3, $4, $5, $6::citext, $7, 'active')
			ON CONFLICT (email) WHERE email IS NOT NULL AND status <> 'deleted'
			DO UPDATE SET password_hash = EXCLUDED.password_hash,
			              role_id       = EXCLUDED.role_id,
			              role_key      = EXCLUDED.role_key,
			              branch_id     = EXCLUDED.branch_id,
			              updated_at    = now()`,
			tenantID, branchID, roleID, u.roleKey, u.name, email, hash)
		if err != nil {
			log.Error("create demo user", "role", u.roleKey, "error", err)
			continue
		}
		fmt.Printf("  %-14s %-34s %s\n", u.roleKey, email, *pass)
	}

	linkTeacher(ctx, pool, log, schema)
	linkFamily(ctx, pool, log, schema)

	fmt.Printf("\n  %d demo logins ready. Development only — never seed a real school.\n\n", len(demoUsers))
}

// linkTeacher points the demo teacher login at a staff record.
//
// Without this the teacher demo account is unusable for anything scoped to
// "sections I teach": attendance grants teachers 'own' scope, which resolves
// through staff.user_id, and a login with no staff row fails closed with
// no_staff_record. Correct behaviour, useless demo.
//
// Provisioning a login alongside a staff record is a real product gap, not just
// a seeding one — it is on the R3 list. This makes the demo honest in the
// meantime.
//
// The login is also moved to the staff record's branch. Demo users are all
// created in the primary campus, and a teacher whose staff record is at another
// campus is refused by the branch filter long before the 'own' check runs —
// which looks identical to a broken permission and is not what anyone is trying
// to demonstrate.
func linkTeacher(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, schema string) {
	q := pgx.Identifier{schema}.Sanitize()

	// Prefer the record already linked to a teacher login, falling back to any
	// unlinked one.
	//
	// The early-return-if-already-linked version of this was not idempotent: the
	// upsert above resets every demo login's branch_id to the primary campus, so
	// a second run put the teacher back in the wrong branch and then skipped the
	// re-alignment because staff.user_id was already set. The symptom was a
	// teacher who could read their own sections yesterday and got 404 today.
	var staffID, branchID uuid.UUID
	err := pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT s.id, s.branch_id
		  FROM %s.staff s
		  LEFT JOIN control.users u ON u.id = s.user_id AND u.role_key = 'teacher'
		 WHERE s.status <> 'left'
		 ORDER BY (u.id IS NOT NULL) DESC, s.employee_code
		 LIMIT 1`, q)).Scan(&staffID, &branchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return // no staff imported yet
	}
	if err != nil {
		log.Error("find a staff record to link", "error", err)
		return
	}

	var userID uuid.UUID
	if err := pool.QueryRow(ctx, `
		UPDATE control.users SET branch_id = $2, updated_at = now()
		 WHERE role_key = 'teacher'
		   AND tenant_id = (SELECT id FROM control.tenants WHERE schema_name = $1)
		RETURNING id`, schema, branchID).Scan(&userID); err != nil {
		log.Error("point the teacher login at the staff branch", "error", err)
		return
	}

	if _, err := pool.Exec(ctx, fmt.Sprintf(
		`UPDATE %s.staff SET user_id = $1, updated_at = now() WHERE id = $2`, q), userID, staffID); err != nil {
		log.Error("link demo teacher to staff record", "error", err)
		return
	}
	// Give them a section to actually teach.
	//
	// Linking the login is only half of it: 'own' scope resolves through the
	// timetable, so a teacher who is class teacher of nothing and assigned no
	// subject can open no register at all. That is correct behaviour and a
	// useless demo — the screen looks broken rather than empty.
	tag, err := pool.Exec(ctx, fmt.Sprintf(`
		UPDATE %s.sections SET class_teacher_id = $1
		 WHERE id = (SELECT id FROM %s.sections WHERE class_teacher_id IS NULL
		              ORDER BY created_at LIMIT 1)`, q, q), staffID)
	if err != nil {
		log.Error("assign the demo teacher to a section", "error", err)
	}

	fmt.Printf("  teacher login linked to a staff record and moved to its branch,\n"+
		"  so attendance 'own' scope resolves to the sections they actually teach.\n"+
		"  sections assigned as class teacher: %d\n\n", tag.RowsAffected())
}

// linkFamily points the demo student and parent logins at a real student and one
// of their guardians.
//
// Same gap as linkTeacher, different blast radius: without it the parent login
// has no children, so the in-app inbox is empty, the attendance 'own' scope
// resolves to nothing, and every parent-facing screen looks broken rather than
// unprovisioned. Absence alerts still reach the guardian's phone — those key on
// guardians.phone, not on a login — which is exactly the confusing half-working
// state worth removing from the demo.
func linkFamily(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, schema string) {
	q := pgx.Identifier{schema}.Sanitize()

	// A student with a guardian and a current enrolment: anything less and the
	// parent app has nothing to show.
	var studentID, branchID uuid.UUID
	err := pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT s.id, s.branch_id
		  FROM %s.students s
		  JOIN %s.guardians g ON g.student_id = s.id
		  JOIN %s.student_enrollments en ON en.student_id = s.id
		  JOIN %s.academic_sessions ses ON ses.id = en.session_id AND ses.is_active
		 WHERE s.status = 'active'
		 ORDER BY s.admission_no
		 LIMIT 1`, q, q, q, q)).Scan(&studentID, &branchID)
	if errors.Is(err, pgx.ErrNoRows) {
		fmt.Printf("  no enrolled student with a guardian yet — student and parent logins stay unlinked.\n\n")
		return
	}
	if err != nil {
		log.Error("find a student to link", "error", err)
		return
	}

	for _, l := range []struct{ role, table, column string }{
		{"student", "students", "id"},
		{"parent", "guardians", "student_id"},
	} {
		var userID uuid.UUID
		if err := pool.QueryRow(ctx, `
			UPDATE control.users SET branch_id = $2, updated_at = now()
			 WHERE role_key = $3
			   AND tenant_id = (SELECT id FROM control.tenants WHERE schema_name = $1)
			RETURNING id`, schema, branchID, l.role).Scan(&userID); err != nil {
			log.Error("point the demo login at the student's branch", "role", l.role, "error", err)
			continue
		}

		// Clear this login's existing links first.
		//
		// Without this, seeding twice accumulates: the student login ended up
		// attached to two unrelated students, and 'own' scope — which resolves
		// through students.user_id — returned both. That is a demo annoyance here
		// and a privacy breach in production, so the link is treated as
		// one-to-one and re-established rather than added to.
		if _, err := pool.Exec(ctx, fmt.Sprintf(
			`UPDATE %s.%s SET user_id = NULL WHERE user_id = $1`, q, l.table), userID); err != nil {
			log.Error("clear previous demo link", "role", l.role, "error", err)
			continue
		}

		// For the parent this attaches only the primary guardian: a login mapped
		// to both parents would return the same child twice.
		where := "id = $2"
		if l.role == "parent" {
			where = "student_id = $2 AND is_primary"
		}
		if _, err := pool.Exec(ctx, fmt.Sprintf(
			`UPDATE %s.%s SET user_id = $1 WHERE %s`, q, l.table, where), userID, studentID); err != nil {
			log.Error("link demo login", "role", l.role, "error", err)
		}
	}
	fmt.Printf("  student and parent logins linked to an enrolled student, so 'own' scope\n" +
		"  and the in-app inbox resolve.\n\n")
}
