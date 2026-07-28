package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"github.com/school-erp/backend/internal/config"
	"github.com/school-erp/backend/pkg/logger"
)

// worker runs the same image as the api with a different entrypoint. R0 ships the
// skeleton and the queue topology only — the first real handlers arrive with the
// Notification Service in R2.
//
// Queue weights matter: a bulk 5,000-parent circular must never delay a payment
// webhook retry or an OTP.
func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.App.LogLevel, cfg.App.Name+"-worker")

	opt, err := redis.ParseURL(cfg.Redis.URL)
	if err != nil {
		log.Error("bad REDIS_URL", "error", err)
		os.Exit(1)
	}

	srv := asynq.NewServer(
		asynq.RedisClientOpt{Addr: opt.Addr, Password: opt.Password, DB: opt.DB},
		asynq.Config{
			Concurrency: 10,
			Queues: map[string]int{
				"critical": 6, // OTP, payment webhooks, gateway reconciliation
				"default":  3, // notifications, report generation
				"low":      1, // bulk imports, nightly digests, gov-portal sync
			},
			Logger: asynqLogger{log},
		},
	)

	mux := asynq.NewServeMux()
	// R2+: mux.Handle(tasks.TypeNotificationSend, notification.NewHandler(...))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Info("worker started", "queues", "critical,default,low")
		if err := srv.Run(mux); err != nil {
			log.Error("worker failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	log.Info("worker shutting down")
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
