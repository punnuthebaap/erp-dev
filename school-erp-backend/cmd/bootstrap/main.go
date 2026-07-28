package main

import (
	"context"
	"flag"
	"os"
	"time"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/internal/platform/database"
	"github.com/school-erp/backend/pkg/logger"
	"github.com/school-erp/backend/pkg/password"
)

// bootstrap creates the first platform super-admin — the account that provisions
// schools. It has no tenant_id, which is what distinguishes us from a school's
// own super_admin. Run once per environment.
//
//	go run ./cmd/bootstrap -email you@example.com -password '...' -name 'Platform Admin'
func main() {
	email := flag.String("email", "", "platform admin email")
	pass := flag.String("password", "", "platform admin password (min 12 chars)")
	name := flag.String("name", "Platform Admin", "display name")
	flag.Parse()

	if *email == "" || len(*pass) < 12 {
		println("usage: bootstrap -email <email> -password <min 12 chars> [-name <name>]")
		os.Exit(2)
	}

	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.App.LogLevel, "bootstrap")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cluster, err := database.NewCluster(ctx, cfg.DB.URL, 2, 1)
	if err != nil {
		log.Error("database connect failed", "error", err)
		os.Exit(1)
	}
	defer cluster.Close()

	hash, err := password.Hash(*pass)
	if err != nil {
		log.Error("hash failed", "error", err)
		os.Exit(1)
	}

	var id string
	err = cluster.Primary().QueryRow(ctx, `
		INSERT INTO control.users (tenant_id, role_key, full_name, email, password_hash, status)
		VALUES (NULL, 'platform_admin', $1, $2::citext, $3, 'active')
		ON CONFLICT (email) WHERE email IS NOT NULL AND status <> 'deleted'
		DO UPDATE SET password_hash = EXCLUDED.password_hash, updated_at = now()
		RETURNING id`, *name, *email, hash).Scan(&id)
	if err != nil {
		log.Error("create platform admin failed", "error", err)
		os.Exit(1)
	}

	log.Info("platform admin ready", "id", id, "email", *email)
}
