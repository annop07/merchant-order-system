// Package outbox implements the read side of the transactional outbox: a
// worker that delivers pending events to a Publisher with retries, and admin
// queries for inspecting and re-queueing events.
//
// Delivery guarantees (see docs/decisions/ADR-009):
//   - At-least-once: an event is marked published only after the publisher
//     returned success, in the same transaction that claimed it. If the worker
//     dies in between, the claim is rolled back and the event is delivered again.
//     Consumers must de-duplicate on Event.ID.
//   - No double processing between concurrent workers: rows are claimed with
//     SELECT ... FOR UPDATE SKIP LOCKED.
//   - Per-aggregate order: an event is only claimed when every earlier event of
//     the same order has been published or dead-lettered.
//   - Nothing is silently dropped: after MaxAttempts failures an event is
//     dead-lettered (failed_at set) and stays visible until re-queued.
package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/your-username/merchant-order-system/internal/platform/database"
)

// Event is an outbox row as seen by a publisher.
type Event struct {
	ID            string
	SequenceNo    int64
	AggregateType string
	AggregateID   string
	Type          string
	Payload       json.RawMessage
	Attempts      int // failed attempts so far
	OccurredAt    time.Time
}

// Publisher delivers one event to a downstream system. It must be safe to call
// more than once for the same event (the worker guarantees at-least-once).
type Publisher interface {
	Publish(ctx context.Context, e Event) error
}

// Config tunes the worker. Zero values are replaced by defaults.
type Config struct {
	BatchSize      int           // events claimed per transaction
	PollInterval   time.Duration // sleep when there was nothing to do
	MaxAttempts    int           // dead-letter after this many failed deliveries
	BackoffBase    time.Duration // delay before the first retry
	BackoffMax     time.Duration // cap for the exponential backoff
	PublishTimeout time.Duration // per-event delivery timeout
}

func (c Config) withDefaults() Config {
	if c.BatchSize <= 0 {
		c.BatchSize = 50
	}
	if c.PollInterval <= 0 {
		c.PollInterval = 500 * time.Millisecond
	}
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = 8
	}
	if c.BackoffBase <= 0 {
		c.BackoffBase = time.Second
	}
	if c.BackoffMax <= 0 {
		c.BackoffMax = 5 * time.Minute
	}
	if c.PublishTimeout <= 0 {
		c.PublishTimeout = 5 * time.Second
	}
	return c
}

// Worker polls the outbox and delivers events.
type Worker struct {
	pool *pgxpool.Pool
	pub  Publisher
	cfg  Config
	log  *slog.Logger
	rnd  func() float64 // jitter source, replaceable in tests
}

// NewWorker creates a Worker.
func NewWorker(pool *pgxpool.Pool, pub Publisher, cfg Config, log *slog.Logger) *Worker {
	return &Worker{pool: pool, pub: pub, cfg: cfg.withDefaults(), log: log, rnd: rand.Float64}
}

// BatchResult counts what one ProcessBatch call did.
type BatchResult struct {
	Claimed      int
	Published    int
	Retried      int
	DeadLettered int
}

// Run processes batches until ctx is cancelled. When a batch was empty it
// waits PollInterval; otherwise it continues immediately so a backlog drains fast.
//
// Graceful shutdown: cancelling ctx lets the batch in hand finish (its context
// is detached from ctx) and then stops. A hard kill (SIGKILL, crash, power
// loss) is also safe: the uncommitted batch is rolled back and redelivered.
func (w *Worker) Run(ctx context.Context) error {
	w.log.Info("outbox worker started",
		"batch_size", w.cfg.BatchSize, "max_attempts", w.cfg.MaxAttempts,
		"backoff_base", w.cfg.BackoffBase.String(), "backoff_max", w.cfg.BackoffMax.String())
	for {
		if ctx.Err() != nil {
			w.log.Info("outbox worker stopped")
			return nil
		}
		res, err := w.ProcessBatch(context.WithoutCancel(ctx))
		if err != nil {
			w.log.Error("outbox batch failed; will retry", "err", err)
		} else if res.Claimed > 0 {
			w.log.Info("outbox batch", "claimed", res.Claimed, "published", res.Published,
				"retried", res.Retried, "dead_lettered", res.DeadLettered)
		}
		if err != nil || res.Claimed == 0 {
			select {
			case <-ctx.Done():
				w.log.Info("outbox worker stopped")
				return nil
			case <-time.After(w.cfg.PollInterval):
			}
		}
	}
}

// claimSQL picks due events, oldest first, skipping rows another worker holds.
// The NOT EXISTS keeps per-order ordering: while an earlier event of the same
// order is still pending (or locked by another worker, and so not yet
// published), later events of that order are not eligible.
const claimSQL = `
	SELECT e.id, e.sequence_no, e.aggregate_type, e.aggregate_id, e.event_type,
	       e.payload, e.attempts, e.occurred_at
	  FROM outbox_events e
	 WHERE e.published_at IS NULL
	   AND e.failed_at IS NULL
	   AND e.next_attempt_at <= now()
	   AND NOT EXISTS (
	         SELECT 1 FROM outbox_events p
	          WHERE p.aggregate_id = e.aggregate_id
	            AND p.sequence_no < e.sequence_no
	            AND p.published_at IS NULL
	            AND p.failed_at IS NULL)
	 ORDER BY e.sequence_no
	 LIMIT $1
	 FOR UPDATE OF e SKIP LOCKED`

// ProcessBatch claims up to BatchSize due events in one transaction, tries to
// deliver each, records the outcome and commits. The row locks are held while
// delivering, which is what makes a crash safe: an uncommitted claim simply
// disappears and the events become due again.
func (w *Worker) ProcessBatch(ctx context.Context) (BatchResult, error) {
	var res BatchResult
	err := database.WithTx(ctx, w.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, claimSQL, w.cfg.BatchSize)
		if err != nil {
			return fmt.Errorf("claim events: %w", err)
		}
		batch, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) {
			var e Event
			err := r.Scan(&e.ID, &e.SequenceNo, &e.AggregateType, &e.AggregateID, &e.Type,
				&e.Payload, &e.Attempts, &e.OccurredAt)
			return e, err
		})
		if err != nil {
			return fmt.Errorf("scan events: %w", err)
		}
		res.Claimed = len(batch)

		for _, e := range batch {
			if err := w.deliver(ctx, tx, e, &res); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return BatchResult{}, err
	}
	return res, nil
}

// deliver publishes one event and records the outcome inside tx.
func (w *Worker) deliver(ctx context.Context, tx pgx.Tx, e Event, res *BatchResult) error {
	pubCtx, cancel := context.WithTimeout(ctx, w.cfg.PublishTimeout)
	pubErr := w.pub.Publish(pubCtx, e)
	cancel()

	// If the worker itself is shutting down, do not record a failure the event
	// did not really have: abort the transaction and let the event be retried.
	if ctx.Err() != nil {
		return ctx.Err()
	}

	if pubErr == nil {
		_, err := tx.Exec(ctx, `
			UPDATE outbox_events
			   SET published_at = clock_timestamp(), last_attempt_at = clock_timestamp(), last_error = NULL
			 WHERE id = $1`, e.ID)
		if err != nil {
			return fmt.Errorf("mark %s published: %w", e.ID, err)
		}
		res.Published++
		return nil
	}

	attempts := e.Attempts + 1
	msg := truncate(pubErr.Error(), 1000)
	if attempts >= w.cfg.MaxAttempts || errors.Is(pubErr, ErrPermanent) {
		_, err := tx.Exec(ctx, `
			UPDATE outbox_events
			   SET attempts = $2, last_error = $3, last_attempt_at = clock_timestamp(), failed_at = clock_timestamp()
			 WHERE id = $1`, e.ID, attempts, msg)
		if err != nil {
			return fmt.Errorf("dead-letter %s: %w", e.ID, err)
		}
		res.DeadLettered++
		w.log.Warn("outbox event dead-lettered", "event_id", e.ID, "type", e.Type, "attempts", attempts, "err", msg)
		return nil
	}

	delay := Backoff(attempts, w.cfg.BackoffBase, w.cfg.BackoffMax, w.rnd())
	_, err := tx.Exec(ctx, `
		UPDATE outbox_events
		   SET attempts = $2, last_error = $3, last_attempt_at = clock_timestamp(),
		       next_attempt_at = clock_timestamp() + $4 * interval '1 microsecond'
		 WHERE id = $1`, e.ID, attempts, msg, delay.Microseconds())
	if err != nil {
		return fmt.Errorf("schedule retry %s: %w", e.ID, err)
	}
	res.Retried++
	w.log.Info("outbox delivery failed; retry scheduled",
		"event_id", e.ID, "type", e.Type, "attempt", attempts, "retry_in", delay.String(), "err", msg)
	return nil
}

// Backoff returns the wait before retry number `attempt` (1 = first retry):
// base * 2^(attempt-1), capped at max, with "equal jitter" (half fixed, half
// random). Jitter stops many events that failed together from all retrying at
// the same instant and hammering a recovering downstream system.
// rnd must be in [0, 1).
func Backoff(attempt int, base, max time.Duration, rnd float64) time.Duration {
	d := base
	for i := 1; i < attempt && d < max; i++ {
		d *= 2
	}
	if d > max {
		d = max
	}
	half := d / 2
	return half + time.Duration(rnd*float64(d-half))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ErrPermanent can wrap a publisher error to say retrying is pointless
// (e.g. a malformed payload). Such events are dead-lettered immediately.
var ErrPermanent = errors.New("permanent delivery failure")
