package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/internal/modules/identity"
	"github.com/school-erp/backend/internal/platform/database"
	"github.com/school-erp/backend/pkg/logger"
)

// backfill queues a login for every person who predates R3 stage 1b.
//
//	backfill -logins -school dps-ranchi        # one school
//	backfill -logins -all                      # every school
//	backfill -logins -all -dry-run             # count only, write nothing
//
// It exists because the queue is only written by admission and staff creation
// from now on, and every school already has students, guardians and staff on
// file with no login at all. Without this they would stay that way forever.
//
// It only *queues*. The worker's identity tick does the actual provisioning
// within ten minutes, which keeps one code path for "create a login" instead of
// a second one that drifts. It is safe to run repeatedly: the queue's unique
// constraint on (subject_type, subject_id) collapses re-runs onto the same rows.
//
// ⚠️ Provisioning sends a welcome message with a one-time password. Backfilling
// a 3,000-student school therefore texts several thousand parents at once. Run
// it when the school expects it, not casually.
func main() {
	var (
		doLogins = flag.Bool("logins", false, "queue login provisioning for existing people")
		school   = flag.String("school", "", "tenant slug; omit and pass -all for every school")
		all      = flag.Bool("all", false, "every active school")
		dryRun   = flag.Bool("dry-run", false, "report what would be queued, write nothing")
	)
	flag.Parse()

	if !*doLogins {
		fmt.Fprintln(os.Stderr, "nothing to do: pass -logins")
		flag.Usage()
		os.Exit(2)
	}
	if (*school == "") == (!*all) {
		fmt.Fprintln(os.Stderr, "pass exactly one of -school <slug> or -all")
		os.Exit(2)
	}

	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.App.LogLevel, cfg.App.Name+"-backfill")
	ctx := context.Background()

	cluster, err := database.NewCluster(ctx, cfg.DB.URL, 4, 1)
	if err != nil {
		log.Error("database connect failed", "error", err)
		os.Exit(1)
	}
	defer cluster.Close()

	targets, err := schools(ctx, cluster, *school, *all)
	if err != nil {
		log.Error("cannot list schools", "error", err)
		os.Exit(1)
	}
	if len(targets) == 0 {
		log.Error("no matching active school", "slug", *school)
		os.Exit(1)
	}

	repo := identity.NewRepository()
	var total int64

	for _, t := range targets {
		pool, err := cluster.PoolFor(ctx, t.DSN, 4, 1)
		if err != nil {
			log.Error("cannot reach school", "slug", t.Slug, "error", err)
			os.Exit(1)
		}

		tx, err := pool.Begin(ctx)
		if err != nil {
			log.Error("cannot open transaction", "slug", t.Slug, "error", err)
			os.Exit(1)
		}

		// Same pinning the HTTP middleware and the worker use. A backfill that
		// wrote into the wrong schema would be the worst possible bug here.
		if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL search_path TO %s, public", t.SchemaName)); err != nil {
			_ = tx.Rollback(ctx)
			log.Error("cannot pin schema", "slug", t.Slug, "error", err)
			os.Exit(1)
		}

		n, err := repo.BackfillQueue(ctx, tx)
		if err != nil {
			_ = tx.Rollback(ctx)
			log.Error("backfill failed", "slug", t.Slug, "error", err)
			os.Exit(1)
		}

		if *dryRun {
			// The INSERT ran and reported its count; rolling back discards it.
			// This is the only way to get a true count, since the number of rows
			// the unique constraint would swallow is not knowable in advance.
			_ = tx.Rollback(ctx)
		} else if err := tx.Commit(ctx); err != nil {
			log.Error("commit failed", "slug", t.Slug, "error", err)
			os.Exit(1)
		}

		total += n
		log.Info("queued", "school", t.Slug, "logins", n, "dry_run", *dryRun)
	}

	if *dryRun {
		log.Info("dry run complete, nothing written", "would_queue", total, "schools", len(targets))
		return
	}
	log.Info("backfill queued", "logins", total, "schools", len(targets))
	fmt.Printf("\n%d login(s) queued across %d school(s).\n", total, len(targets))
	fmt.Println("The worker's identity tick provisions them within ten minutes.")
	fmt.Println("To run it now:  enqueue -type identity:tick")
}

type target struct {
	Slug       string
	SchemaName string
	DSN        string
}

func schools(ctx context.Context, c *database.Cluster, slug string, all bool) ([]target, error) {
	q := `SELECT slug, schema_name, coalesce(dsn, '') FROM control.tenants WHERE status = 'active'`
	args := []any{}
	if !all {
		q += ` AND slug = $1`
		args = append(args, slug)
	}
	q += ` ORDER BY created_at`

	rows, err := c.Primary().Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.Slug, &t.SchemaName, &t.DSN); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
