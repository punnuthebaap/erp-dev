package main

import (
	"context"
	"flag"
	"os"
	"time"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/internal/platform/database"
	"github.com/school-erp/backend/pkg/logger"
)

// migrate runs as a one-off task before every deploy.
//
//	-target=control   control schema only
//	-target=tenants   fan out tenant migrations across every school schema
//	-target=all       control, then tenants
//
// Tenant migrations are idempotent per schema and guarded by an advisory lock, so
// running this concurrently from two deploy jobs is safe.
func main() {
	target := flag.String("target", "all", "control | tenants | all")
	only := flag.String("schema", "", "apply to a single tenant schema (debugging)")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.App.LogLevel, "migrate")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	cluster, err := database.NewCluster(ctx, cfg.DB.URL, 4, 1)
	if err != nil {
		log.Error("database connect failed", "error", err)
		os.Exit(1)
	}
	defer cluster.Close()

	if *target == "control" || *target == "all" {
		migrations, err := database.LoadMigrations("control")
		if err != nil {
			log.Error("load control migrations", "error", err)
			os.Exit(1)
		}
		n, err := database.ApplyToSchema(ctx, cluster.Primary(), "control", migrations)
		if err != nil {
			log.Error("control migration failed", "error", err)
			os.Exit(1)
		}
		log.Info("control schema migrated", "applied", n)
	}

	if *target == "tenants" || *target == "all" {
		migrations, err := database.LoadMigrations("tenant")
		if err != nil {
			log.Error("load tenant migrations", "error", err)
			os.Exit(1)
		}

		resolver := database.NewTenantResolver(cluster, 4, 1, time.Minute)
		tenants, err := resolver.All(ctx)
		if err != nil {
			log.Error("list tenants", "error", err)
			os.Exit(1)
		}

		failed := 0
		for _, t := range tenants {
			if *only != "" && t.SchemaName != *only {
				continue
			}
			pool, err := cluster.PoolFor(ctx, t.DSN, 4, 1)
			if err != nil {
				log.Error("pool for tenant", "schema", t.SchemaName, "error", err)
				failed++
				continue
			}
			n, err := database.ApplyToSchema(ctx, pool, t.SchemaName, migrations)
			if err != nil {
				// One bad school must not block the rest; report and exit non-zero
				// at the end so the deploy still fails loudly.
				log.Error("tenant migration failed", "schema", t.SchemaName, "error", err)
				failed++
				continue
			}
			if n > 0 {
				log.Info("tenant migrated", "schema", t.SchemaName, "applied", n)
			}
		}

		log.Info("tenant migrations complete", "tenants", len(tenants), "failed", failed)
		if failed > 0 {
			os.Exit(1)
		}
	}
}
