package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/internal/modules/attendance"
	"github.com/school-erp/backend/internal/modules/identity"
	"github.com/school-erp/backend/internal/modules/notice"
	"github.com/school-erp/backend/internal/platform/database"
	"github.com/school-erp/backend/internal/platform/notify"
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
	noticeRepo := notice.NewRepository()
	dispatcher := notice.NewDispatcher(noticeRepo, buildProviders(cfg, log), 100)

	// The identity service is the one place that holds both halves at once: a
	// tenant repository taking the job's pinned Tx, and a control repository
	// holding the primary pool. It has to, because a login and the student it
	// belongs to are not in the same database.
	identitySvc := identity.NewService(
		identity.NewRepository(),
		identity.NewControlRepository(cluster.Primary()),
		noticeRepo,
		log,
	)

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

			queued := 0
			for _, ct := range contacts {
				sid := ct.StudentID
				body := fmt.Sprintf(
					"%s (%s) was marked absent today, %s. Please contact the school office if this is unexpected.",
					ct.StudentName, ct.ClassSection, p.Date)

				// dedupe_key is (student, date), not (notification, attempt). A
				// teacher correcting the register, a retried job and a cron that
				// fires twice all collapse to one message to one parent.
				ok, err := noticeRepo.EnqueueOne(ctx, tc.Tx, p.BranchID, &sid, ct.UserID, ct.Phone,
					"attendance.absent", "Absence alert", body,
					"absent:"+sid.String()+":"+p.Date,
					[]string{notify.ChannelWhatsApp, notify.ChannelSMS, notify.ChannelPush, notify.ChannelInApp})
				if err != nil {
					return err
				}
				if ok {
					queued++
				}
			}
			tc.Log.Info("absence alerts queued",
				"date", p.Date, "absent", len(contacts), "queued", queued,
				"already_sent", len(contacts)-queued)
			return nil
		}))

	// The outbox drain. Enqueued by the api after a publish commits, and by the
	// scheduler as a safety net for anything a crash left pending.
	mux.Handle(tasks.TypeNotifySend, rt.Tenant(tasks.TypeNotifySend,
		func(ctx context.Context, tc worker.Ctx, _ json.RawMessage) error {
			published, err := dispatcher.PublishDue(ctx, tc.Tx)
			if err != nil {
				return err
			}
			st, err := dispatcher.Run(ctx, tc.Tx)
			if err != nil {
				return err
			}
			if published > 0 || st.Claimed > 0 {
				tc.Log.Info("outbox drained", "scheduled_published", published,
					"claimed", st.Claimed, "sent", st.Sent, "skipped", st.Skipped, "retrying", st.Failed)
			}
			return nil
		}))

	// Login provisioning. Enqueued by the api after an admission or staff record
	// commits; see tenant/000009 for why this cannot happen in that transaction.
	mux.Handle(tasks.TypeIdentityProvision, rt.Tenant(tasks.TypeIdentityProvision,
		func(ctx context.Context, tc worker.Ctx, _ json.RawMessage) error {
			out, err := identitySvc.WithSchool(tc.Slug).Run(ctx, tc.Tx, tc.TenantID, 200)
			if err != nil {
				return err
			}
			if out.Claimed > 0 {
				tc.Log.Info("logins provisioned",
					"claimed", out.Claimed, "provisioned", out.Provisioned,
					"skipped", out.Skipped, "conflicts", out.Conflicts, "failed", out.Failed)
			}
			return nil
		}))

	// The safety net. An after-commit enqueue that never reached Redis would
	// otherwise lose a parent's login permanently and silently.
	mux.HandleFunc(tasks.TypeIdentityTick, func(ctx context.Context, _ *asynq.Task) error {
		return rt.FanOut(ctx, tasks.TypeIdentityTick,
			func(ctx context.Context, tc worker.Ctx, _ json.RawMessage) error {
				_, err := identitySvc.WithSchool(tc.Slug).Run(ctx, tc.Tx, tc.TenantID, 200)
				return err
			})
	})

	mux.HandleFunc(tasks.TypeNotifyTick, func(ctx context.Context, _ *asynq.Task) error {
		return rt.FanOut(ctx, tasks.TypeNotifyTick,
			func(ctx context.Context, tc worker.Ctx, _ json.RawMessage) error {
				if _, err := dispatcher.PublishDue(ctx, tc.Tx); err != nil {
					return err
				}
				_, err := dispatcher.Run(ctx, tc.Tx)
				return err
			})
	})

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
	// Every five minutes. Fine-grained enough that a scheduled notice lands close
	// to its time, coarse enough that an idle school costs one empty SELECT
	// against a partial index.
	if _, err := scheduler.Register("*/5 * * * *",
		asynq.NewTask(tasks.TypeNotifyTick, nil),
		asynq.Queue(worker.QueueLow)); err != nil {
		log.Error("cannot schedule the notification tick", "error", err)
		os.Exit(1)
	}
	// Every ten minutes. A login is not urgent the way a scheduled notice is —
	// the after-commit enqueue already handles the normal path in seconds, and
	// this only catches what that missed.
	if _, err := scheduler.Register("*/10 * * * *",
		asynq.NewTask(tasks.TypeIdentityTick, nil),
		asynq.Queue(worker.QueueLow)); err != nil {
		log.Error("cannot schedule the identity tick", "error", err)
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

// buildProviders decides which channels this deployment can actually use.
//
// in_app is always real — it is a row in a table we already own. The paid
// channels are registered either as a Log provider (Stage D demo: a school can
// watch the WhatsApp path work end to end without an account) or as Unconfigured
// (production without credentials: the channel declines explicitly and the
// message falls through to the next one).
//
// Registering an Unconfigured provider rather than leaving the channel out is
// deliberate. A missing provider is reported as "no provider" in last_error,
// which reads like a deployment bug; "channel not configured" reads like what it
// is — a plan the school has not bought.
func buildProviders(cfg *config.Config, log *slog.Logger) *notify.Registry {
	providers := []notify.Provider{notify.InApp{}}

	// Comma-separated, e.g. NOTIFY_LOG_CHANNELS=whatsapp,sms,push. Defaults to
	// every paid channel outside production and to none inside it: a real school
	// must never have its fee reminders "delivered" to a log line.
	//
	// To disable them all in development, set it to a value that names no real
	// channel — NOTIFY_LOG_CHANNELS=none. An *empty* value will not do it:
	// envOr treats empty as unset and falls back to the default, which is how
	// you end up testing the fallback chain against a worker that still has
	// every channel enabled.
	logged := strings.Split(envOr("NOTIFY_LOG_CHANNELS", defaultLoggedChannels(cfg)), ",")
	loggedSet := map[string]bool{}
	for _, ch := range logged {
		if ch = strings.TrimSpace(ch); ch != "" {
			loggedSet[ch] = true
		}
	}

	for _, ch := range []string{
		notify.ChannelWhatsApp, notify.ChannelSMS, notify.ChannelPush, notify.ChannelEmail,
	} {
		if loggedSet[ch] {
			providers = append(providers, notify.NewLog(ch, log))
			continue
		}
		providers = append(providers, notify.NewUnconfigured(ch))
	}

	log.Info("notification channels ready",
		"real", "in_app", "logged", strings.Join(logged, ","))
	return notify.NewRegistry(log, providers...)
}

func defaultLoggedChannels(cfg *config.Config) string {
	if cfg.App.IsProd() {
		return ""
	}
	return "whatsapp,sms,push,email"
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
