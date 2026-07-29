package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/internal/modules/attendance"
	"github.com/school-erp/backend/internal/platform/database"
	"github.com/school-erp/backend/internal/platform/worker"
	"github.com/school-erp/backend/internal/tasks"
	"github.com/school-erp/backend/pkg/logger"
)

// worker runs the same image as the api with a different entrypoint.
//
// R2 makes it tenant-aware: it now opens the database, holds a TenantResolver,
// and every handler receives a transaction already pinned to one school's
// schema. Before this it had Redis and nothing else, which is why the R1 import
// engine had to run synchronously on the request path.
//
// Queue weights matter: a bulk 5,000-parent circular must never delay a payment
// webhook retry or an OTP.
func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.App.LogLevel, cfg.App.Name+"-worker")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	opt, err := redis.ParseURL(cfg.Redis.URL)
	if err != nil {
		log.Error("bad REDIS_URL", "error", err)
		os.Exit(1)
	}
	redisOpt := asynq.RedisClientOpt{Addr: opt.Addr, Password: opt.Password, DB: opt.DB}

	// Fewer connections than the api: the worker runs at most Concurrency jobs at
	// once, and every one of them holds exactly one connection.
	cluster, err := database.NewCluster(ctx, cfg.DB.URL, 8, 2)
	if err != nil {
		log.Error("database connect failed", "error", err)
		os.Exit(1)
	}
	defer cluster.Close()

	rt := &worker.Runtime{
		Tenants: database.NewTenantResolver(cluster, 8, 2, 5*time.Minute),
		Log:     log,
		Timeout: 2 * time.Minute,
	}

	srv := asynq.NewServer(redisOpt, asynq.Config{
		Concurrency: 10,
		Queues: map[string]int{
			worker.QueueCritical: 6, // OTP, payment webhooks, gateway reconciliation
			worker.QueueDefault:  3, // notifications, report generation
			worker.QueueLow:      1, // bulk imports, nightly digests, gov-portal sync
		},
		Logger: asynqLogger{log},
	})

	attendanceRepo := attendance.NewRepository()

	mux := asynq.NewServeMux()

	// Partition maintenance. This is the job whose absence forced control
	// migration 000003: audit_log was partitioned but nothing ever created next
	// month's partition, so rows piled into the DEFAULT partition and every later
	// ATTACH failed. student_attendance is far larger and would fail far harder.
	//
	// Fanned out over every tenant, so it is not enqueued per school.
	mux.HandleFunc(tasks.TypePartitionsEnsure, func(ctx context.Context, _ *asynq.Task) error {
		return rt.FanOut(ctx, tasks.TypePartitionsEnsure,
			func(ctx context.Context, tc worker.Ctx, _ json.RawMessage) error {
				// Four months ahead. A monthly schedule that misses three runs in a
				// row still has somewhere to put today's attendance.
				return attendanceRepo.EnsurePartitions(ctx, tc.Tx, 4)
			})
	})

	// Absence alerts: the contact list is resolved here, delivery lands with the
	// notification service. Registering it now proves the tenant plumbing end to
	// end against real data.
	mux.Handle(tasks.TypeAbsenceAlerts, rt.Tenant(tasks.TypeAbsenceAlerts,
		func(ctx context.Context, tc worker.Ctx, data json.RawMessage) error {
			var p tasks.AbsenceAlertsPayload
			if err := tc.Bind(data, &p); err != nil {
				return fmt.Errorf("%v: %w", err, asynq.SkipRetry)
			}
			contacts, err := attendanceRepo.AbsentGuardians(ctx, tc.Tx, p.BranchID, p.Date)
			if err != nil {
				return err
			}
			tc.Log.Info("absence alerts resolved", "date", p.Date, "recipients", len(contacts))
			return nil
		}))

	// The scheduler enqueues on a cron. Running it inside the worker is fine at
	// one replica; at more than one, exactly one process must own it or every
	// replica enqueues the same job. Asynq's PeriodicTaskManager with a shared
	// Redis lock is the fix, and it lands when the worker is first scaled out.
	scheduler := asynq.NewScheduler(redisOpt, &asynq.SchedulerOpts{
		Logger:   asynqLogger{log},
		Location: time.UTC,
	})
	// 03:00 UTC on the 25th: late enough that next month's partition is genuinely
	// needed, early enough that a failure still has six days to be noticed.
	if _, err := scheduler.Register("0 3 25 * *",
		asynq.NewTask(tasks.TypePartitionsEnsure, nil),
		asynq.Queue(worker.QueueLow)); err != nil {
		log.Error("cannot schedule partition maintenance", "error", err)
		os.Exit(1)
	}

	go func() {
		log.Info("worker started", "queues", "critical,default,low")
		if err := srv.Run(mux); err != nil {
			log.Error("worker failed", "error", err)
			stop()
		}
	}()
	go func() {
		if err := scheduler.Run(); err != nil {
			log.Error("scheduler failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	log.Info("worker shutting down")
	scheduler.Shutdown()
	srv.Shutdown()
}

// asynq wants its own logger interface; bridge it to slog so worker output lands
// in the same structured stream as the api.
type asynqLogger struct{ l *slog.Logger }

func (a asynqLogger) Debug(args ...any) { a.l.Debug(fmt.Sprint(args...)) }
func (a asynqLogger) Info(args ...any)  { a.l.Info(fmt.Sprint(args...)) }
func (a asynqLogger) Warn(args ...any)  { a.l.Warn(fmt.Sprint(args...)) }
func (a asynqLogger) Error(args ...any) { a.l.Error(fmt.Sprint(args...)) }
func (a asynqLogger) Fatal(args ...any) { a.l.Error(fmt.Sprint(args...)); os.Exit(1) }
