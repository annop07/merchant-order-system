// Command worker delivers transactional-outbox events to the (mock)
// notification service, with retries, backoff and dead-lettering.
//
// Several instances can run at once: events are claimed with
// FOR UPDATE SKIP LOCKED, so no event is processed by two workers at a time.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/your-username/merchant-order-system/internal/notify"
	"github.com/your-username/merchant-order-system/internal/outbox"
	"github.com/your-username/merchant-order-system/internal/platform/config"
	"github.com/your-username/merchant-order-system/internal/platform/database"
	"github.com/your-username/merchant-order-system/migrations"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("component", "outbox-worker")
	slog.SetDefault(log)

	if err := run(log); err != nil {
		log.Error("worker stopped with error", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.LoadWorker()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	// The worker may start before the API; migrations are advisory-locked, so
	// running them from both processes is safe.
	if err := database.Migrate(ctx, pool, migrations.FS, log); err != nil {
		return err
	}

	sink := notify.NewSink(pool, notify.WithFailureRate(cfg.SinkFailureRate), notify.WithDelay(cfg.SinkDelay))
	if cfg.SinkFailureRate > 0 || cfg.SinkDelay > 0 {
		log.Warn("failure injection enabled on the notification sink",
			"failure_rate", cfg.SinkFailureRate, "delay", cfg.SinkDelay.String())
	}

	w := outbox.NewWorker(pool, sink, outbox.Config{
		BatchSize:      cfg.BatchSize,
		PollInterval:   cfg.PollInterval,
		MaxAttempts:    cfg.MaxAttempts,
		BackoffBase:    cfg.BackoffBase,
		BackoffMax:     cfg.BackoffMax,
		PublishTimeout: cfg.PublishTimeout,
	}, log)
	return w.Run(ctx)
}
