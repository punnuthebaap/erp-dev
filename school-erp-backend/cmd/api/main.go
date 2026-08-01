package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/internal/middleware"
	"github.com/school-erp/backend/internal/modules/academics"
	"github.com/school-erp/backend/internal/modules/attendance"
	"github.com/school-erp/backend/internal/modules/auth"
	"github.com/school-erp/backend/internal/modules/fees"
	"github.com/school-erp/backend/internal/modules/identity"
	"github.com/school-erp/backend/internal/modules/imports"
	"github.com/school-erp/backend/internal/modules/ledger"
	"github.com/school-erp/backend/internal/modules/notice"
	"github.com/school-erp/backend/internal/modules/payments"
	"github.com/school-erp/backend/internal/modules/rbac"
	"github.com/school-erp/backend/internal/modules/session"
	"github.com/school-erp/backend/internal/modules/staff"
	"github.com/school-erp/backend/internal/modules/student"
	"github.com/school-erp/backend/internal/modules/tenant"
	"github.com/school-erp/backend/internal/modules/timetable"
	"github.com/school-erp/backend/internal/platform/cache"
	"github.com/school-erp/backend/internal/platform/database"
	"github.com/school-erp/backend/internal/platform/worker"
	"github.com/school-erp/backend/internal/router"
	"github.com/school-erp/backend/internal/tasks"
	"github.com/school-erp/backend/pkg/jwtx"
	"github.com/school-erp/backend/pkg/logger"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.App.LogLevel, cfg.App.Name+"-api")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cluster, err := database.NewCluster(ctx, cfg.DB.URL, cfg.DB.MaxConns, cfg.DB.MinConns)
	if err != nil {
		log.Error("database connect failed", "error", err)
		os.Exit(1)
	}
	defer cluster.Close()

	redis, err := cache.New(ctx, cfg.Redis.URL)
	if err != nil {
		log.Error("redis connect failed", "error", err)
		os.Exit(1)
	}
	defer redis.Close()

	jwtMgr, err := jwtx.NewManager(cfg.JWT.PrivateKeyPath, cfg.JWT.PublicKeyPath, cfg.JWT.Issuer, cfg.JWT.AccessTTL)
	if err != nil {
		log.Error("jwt keys unreadable — run `make keys`", "error", err)
		os.Exit(1)
	}

	resolver := database.NewTenantResolver(cluster, cfg.DB.MaxConns, cfg.DB.MinConns, 5*time.Minute)
	rbacSvc := rbac.NewService(redis)
	auditor := middleware.NewAuditor(cluster.Primary(), log, 1024)
	defer auditor.Close()

	authRepo := auth.NewRepository(cluster.Primary())
	authSvc := auth.NewService(authRepo, jwtMgr, redis, resolver, rbacSvc, cfg)

	tenantSvc := tenant.NewService(
		tenant.NewControlRepository(cluster.Primary()),
		tenant.NewRepository(),
		resolver, log,
	)

	// R1 modules. Their repositories take the request-scoped pgx.Tx rather than a
	// pool, so they are stateless and need no dependencies of their own.
	sessionSvc := session.NewService(session.NewRepository())
	academicsSvc := academics.NewService(academics.NewRepository())

	redisOpt, err := goredis.ParseURL(cfg.Redis.URL)
	if err != nil {
		log.Error("bad REDIS_URL", "error", err)
		os.Exit(1)
	}
	jobs := worker.NewClient(redisOpt.Addr, redisOpt.Password, redisOpt.DB)
	defer jobs.Close()

	// R3. The api only ever writes the queue row — it never creates a login,
	// because control.users is not reachable from the request transaction. The
	// worker owns the other half.
	logins := identityQueue{Repository: identity.NewRepository(), jobs: jobs}

	staffSvc := staff.NewService(staff.NewRepository(), logins)
	studentSvc := student.NewService(student.NewRepository(), logins)
	importsSvc := imports.NewService(imports.NewRepository(), imports.NewRegistry(
		imports.ClassImporter{}, imports.StaffImporter{}, imports.StudentImporter{},
	))

	// R2.
	attendanceSvc := attendance.NewService(attendance.NewRepository())

	// R3. Every rupee the fees module moves goes through this one posting
	// service — invoicing, collection and cancellation all call ledger.Post, and
	// none of them writes ledger_entries. That is what keeps the passbook, the
	// dues register and Money Map three views of one table instead of three
	// tallies that disagree.
	ledgerSvc := ledger.NewService(ledger.NewRepository())

	feesSvc := fees.NewService(fees.NewRepository()).WithLedger(ledgerSvc)

	// R3 stage 5. Online payment does not settle money itself — a verified
	// webhook calls the same feesSvc.Collect the counter uses, so an online
	// receipt is numbered, allocated and posted exactly like a cash one.
	paymentsSvc := payments.NewService(payments.NewRepository(), feesSvc, cfg.App.PublicURL)

	// R4. The timetable is the foundation substitution, exams and the teacher app
	// all key off, which is why it is the first thing in R4.
	timetableSvc := timetable.NewService(timetable.NewRepository())

	noticeSvc := notice.NewService(notice.NewRepository(), noticeQueue{jobs})

	engine := router.New(router.Deps{
		Cfg: cfg,
		Log: log,
		Auth: &middleware.Auth{
			JWT: jwtMgr, Cache: redis, Tenants: resolver, RBAC: rbacSvc, Log: log,
		},
		Auditor:           auditor,
		AuthHandler:       auth.NewHandler(authSvc, redis),
		TenantHandler:     tenant.NewHandler(tenantSvc),
		SessionHandler:    session.NewHandler(sessionSvc),
		AcademicsHandler:  academics.NewHandler(academicsSvc),
		StaffHandler:      staff.NewHandler(staffSvc),
		StudentHandler:    student.NewHandler(studentSvc),
		ImportsHandler:    imports.NewHandler(importsSvc),
		AttendanceHandler: attendance.NewHandler(attendanceSvc),
		FeesHandler:       fees.NewHandler(feesSvc),
		NoticeHandler:     notice.NewHandler(noticeSvc),
		PaymentsHandler:   payments.NewHandler(paymentsSvc, resolver, log),
		TimetableHandler:  timetable.NewHandler(timetableSvc),
		Health: func() error {
			hctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			return cluster.Primary().Ping(hctx)
		},
	})

	srv := &http.Server{
		Addr:              ":" + cfg.App.Port,
		Handler:           engine,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Info("api listening", "port", cfg.App.Port, "env", cfg.App.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	log.Info("shutting down")

	shutCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		log.Error("graceful shutdown failed", "error", err)
	}
}

// identityQueue is the api's half of login provisioning: the embedded repository
// writes the queue row inside the request transaction, and the job client asks
// the worker to drain it once that transaction commits. The two halves are
// separate because the login itself lives in control.users, which the request
// transaction cannot reach — see tenant/000009.
type identityQueue struct {
	*identity.Repository
	jobs *worker.Client
}

func (q identityQueue) ProvisionLogins(ctx context.Context, tenantID uuid.UUID) error {
	// Unique for a minute: admitting a class of forty students one after another
	// needs one drain, not forty racing over the same rows.
	_, err := q.jobs.Enqueue(ctx, tenantID, tasks.TypeIdentityProvision, nil,
		asynq.Queue(worker.QueueDefault), asynq.Unique(time.Minute))
	return err
}

// noticeQueue adapts the generic job client to the narrow interface the notice
// module declares. The module never imports asynq or the worker package, so its
// dependency arrow points inward and it stays testable with a stub.
type noticeQueue struct{ jobs *worker.Client }

func (q noticeQueue) DispatchNotifications(ctx context.Context, tenantID uuid.UUID) error {
	// Unique for a minute: a school publishing three notices in quick succession
	// needs one dispatcher run, not three racing over the same outbox rows.
	_, err := q.jobs.Enqueue(ctx, tenantID, tasks.TypeNotifySend, nil,
		asynq.Queue(worker.QueueDefault), asynq.Unique(time.Minute))
	return err
}
