package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/internal/platform/database"
	"github.com/school-erp/backend/internal/platform/worker"
	"github.com/school-erp/backend/internal/tasks"
	"github.com/school-erp/backend/pkg/logger"
)

// enqueue pushes a background job by hand.
//
//	enqueue -type maintenance:partitions.ensure
//	enqueue -type attendance:absence.alerts -school dps-ranchi -payload '{"branch_id":"...","date":"2026-07-29"}'
//
// It exists because the alternative — waiting for a cron, or wiring a debug HTTP
// route — is how debug routes end up in production. Ops also needs it: partition
// maintenance failing on the 25th must be runnable on the 26th without a deploy.
func main() {
	var (
		taskType = flag.String("type", "", "task type constant, e.g. maintenance:partitions.ensure")
		school   = flag.String("school", "", "tenant slug (required for tenant-scoped tasks)")
		payload  = flag.String("payload", "", "raw JSON payload for the task")
		queue    = flag.String("queue", worker.QueueDefault, "critical | default | low")
	)
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.App.LogLevel, cfg.App.Name+"-enqueue")

	if *taskType == "" {
		fmt.Fprintln(os.Stderr, "-type is required. Known types:")
		for _, t := range []string{
			tasks.TypePartitionsEnsure, tasks.TypeAbsenceAlerts,
			tasks.TypeNoticePublish, tasks.TypeNotifySend,
			tasks.TypeIdentityProvision, tasks.TypeIdentityTick,
		} {
			fmt.Fprintln(os.Stderr, "  "+t)
		}
		os.Exit(2)
	}

	ctx := context.Background()
	opt, err := redis.ParseURL(cfg.Redis.URL)
	if err != nil {
		log.Error("bad REDIS_URL", "error", err)
		os.Exit(1)
	}

	// Fan-out tasks carry no tenant, so they are enqueued as a plain asynq task
	// rather than through worker.Client's envelope.
	if *school == "" {
		client := asynq.NewClient(asynq.RedisClientOpt{Addr: opt.Addr, Password: opt.Password, DB: opt.DB})
		defer client.Close()
		info, err := client.EnqueueContext(ctx, asynq.NewTask(*taskType, nil), asynq.Queue(*queue))
		if err != nil {
			log.Error("enqueue failed", "error", err)
			os.Exit(1)
		}
		fmt.Printf("enqueued %s (id %s, queue %s)\n", *taskType, info.ID, info.Queue)
		return
	}

	cluster, err := database.NewCluster(ctx, cfg.DB.URL, 2, 1)
	if err != nil {
		log.Error("database connect failed", "error", err)
		os.Exit(1)
	}
	defer cluster.Close()

	var tenantID [16]byte
	if err := cluster.Primary().QueryRow(ctx,
		`SELECT id FROM control.tenants WHERE slug = $1`, *school).Scan(&tenantID); err != nil {
		log.Error("no such school", "slug", *school, "error", err)
		os.Exit(1)
	}

	var body any
	if *payload != "" {
		if err := json.Unmarshal([]byte(*payload), &body); err != nil {
			log.Error("payload is not valid JSON", "error", err)
			os.Exit(1)
		}
	}

	client := worker.NewClient(opt.Addr, opt.Password, opt.DB)
	defer client.Close()

	id, err := client.Enqueue(ctx, tenantID, *taskType, body, asynq.Queue(*queue))
	if err != nil {
		log.Error("enqueue failed", "error", err)
		os.Exit(1)
	}
	fmt.Printf("enqueued %s for %s (id %s, queue %s)\n", *taskType, *school, id, *queue)
}
