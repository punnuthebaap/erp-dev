package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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

	fmt.Printf("\n  %d demo logins ready. Development only — never seed a real school.\n\n", len(demoUsers))
}
