package tests

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/your-username/merchant-order-system/internal/inventory"
	"github.com/your-username/merchant-order-system/internal/notify"
	"github.com/your-username/merchant-order-system/internal/orders"
	"github.com/your-username/merchant-order-system/internal/outbox"
)

// pubFunc adapts a function to outbox.Publisher.
type pubFunc func(ctx context.Context, e outbox.Event) error

func (f pubFunc) Publish(ctx context.Context, e outbox.Event) error { return f(ctx, e) }

// fastConfig keeps retries quick so tests don't wait on real backoff.
func fastConfig() outbox.Config {
	return outbox.Config{BatchSize: 20, MaxAttempts: 5, BackoffBase: time.Millisecond, BackoffMax: 5 * time.Millisecond}
}

// drain runs batches until nothing is pending (or the deadline passes).
func drain(t *testing.T, w *outbox.Worker) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := w.ProcessBatch(context.Background()); err != nil {
			t.Fatalf("process batch: %v", err)
		}
		if count(t, "SELECT count(*) FROM outbox_events WHERE published_at IS NULL AND failed_at IS NULL") == 0 {
			return
		}
		time.Sleep(2 * time.Millisecond) // let retry delays expire
	}
	t.Fatal("outbox did not drain in time")
}

// makeEvents creates n orders and moves each through `steps` transitions,
// producing n*(1+steps) outbox events.
func makeEvents(t *testing.T, n, steps int) {
	t.Helper()
	p := createProduct(t, n*2, 100)
	path := []orders.Action{orders.ActionAccept, orders.ActionStartPreparation, orders.ActionMarkReady, orders.ActionComplete}
	for i := range n {
		o := mustCreateOrder(t, fmt.Sprintf("evt-%d", i), inventory.Line{ProductID: p.ID, Quantity: 1})
		for _, a := range path[:steps] {
			transition(t, o.ID, a)
		}
	}
}

func outboxReset(t *testing.T) {
	t.Helper()
	resetDB(t)
	if _, err := pool.Exec(context.Background(), "TRUNCATE notification_logs"); err != nil {
		t.Fatal(err)
	}
}

func TestWorker_DeliversEveryEventExactlyOnce(t *testing.T) {
	outboxReset(t)
	makeEvents(t, 10, 2) // 30 events
	w := outbox.NewWorker(pool, notify.NewSink(pool), fastConfig(), quietLog)

	drain(t, w)

	if n := count(t, "SELECT count(*) FROM outbox_events WHERE published_at IS NOT NULL"); n != 30 {
		t.Errorf("published = %d, want 30", n)
	}
	if n := count(t, "SELECT count(*) FROM notification_logs"); n != 30 {
		t.Errorf("notifications = %d, want 30", n)
	}
	if n := count(t, "SELECT COALESCE(sum(duplicate_deliveries), 0) FROM notification_logs"); n != 0 {
		t.Errorf("duplicates = %d, want 0 without failures", n)
	}
}

func TestWorker_RetriesWithBackoffThenSucceeds(t *testing.T) {
	outboxReset(t)
	makeEvents(t, 3, 0) // 3 events

	sink := notify.NewSink(pool)
	var mu sync.Mutex
	failures := map[string]int{}
	flaky := pubFunc(func(ctx context.Context, e outbox.Event) error {
		mu.Lock()
		defer mu.Unlock()
		if failures[e.ID] < 2 { // fail the first two attempts of every event
			failures[e.ID]++
			return errors.New("downstream timeout")
		}
		return sink.Publish(ctx, e)
	})

	// With a long backoff, a failed event must NOT be picked up again right away.
	slow := outbox.NewWorker(pool, flaky, outbox.Config{BackoffBase: time.Hour, BackoffMax: time.Hour, MaxAttempts: 5}, quietLog)
	res, err := slow.ProcessBatch(context.Background())
	if err != nil || res.Retried != 3 {
		t.Fatalf("first batch: %+v %v", res, err)
	}
	if res, _ := slow.ProcessBatch(context.Background()); res.Claimed != 0 {
		t.Fatalf("event retried before its backoff expired: %+v", res)
	}
	if n := count(t, "SELECT count(*) FROM outbox_events WHERE next_attempt_at > now() + interval '20 minutes' AND last_error = 'downstream timeout'"); n != 3 {
		t.Fatalf("events with a future retry time and last_error = %d, want 3", n)
	}

	// Make them due again and let a fast worker finish the job.
	if _, err := pool.Exec(context.Background(), "UPDATE outbox_events SET next_attempt_at = now()"); err != nil {
		t.Fatal(err)
	}
	drain(t, outbox.NewWorker(pool, flaky, fastConfig(), quietLog))

	if n := count(t, "SELECT count(*) FROM outbox_events WHERE published_at IS NOT NULL AND attempts = 2 AND last_error IS NULL"); n != 3 {
		t.Errorf("published after 2 failed attempts = %d, want 3", n)
	}
}

func TestWorker_DeadLettersAndKeepsPerOrderOrdering(t *testing.T) {
	outboxReset(t)
	p := createProduct(t, 10, 100)
	o := mustCreateOrder(t, "poison", inventory.Line{ProductID: p.ID, Quantity: 1})
	transition(t, o.ID, orders.ActionAccept) // events: order.created, order.accepted

	sink := notify.NewSink(pool)
	var broken atomic.Bool
	broken.Store(true)
	pub := pubFunc(func(ctx context.Context, e outbox.Event) error {
		if broken.Load() && e.Type == "order.created" {
			return errors.New("template rendering failed")
		}
		return sink.Publish(ctx, e)
	})
	w := outbox.NewWorker(pool, pub, outbox.Config{MaxAttempts: 3, BackoffBase: time.Millisecond, BackoffMax: time.Millisecond}, quietLog)

	// While order.created is still being retried, order.accepted must wait.
	if _, err := w.ProcessBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, "SELECT count(*) FROM notification_logs"); n != 0 {
		t.Fatalf("a later event was delivered before an earlier one of the same order (%d notifications)", n)
	}

	drain(t, w)
	var state string
	var attempts int
	if err := pool.QueryRow(context.Background(), `
		SELECT CASE WHEN failed_at IS NOT NULL THEN 'dead' ELSE 'alive' END, attempts
		  FROM outbox_events WHERE event_type = 'order.created'`).Scan(&state, &attempts); err != nil {
		t.Fatal(err)
	}
	if state != "dead" || attempts != 3 {
		t.Fatalf("order.created = %s after %d attempts, want dead after 3", state, attempts)
	}
	// Policy: a dead letter no longer blocks the rest of the order's events.
	if n := count(t, "SELECT count(*) FROM notification_logs WHERE event_type = 'order.accepted'"); n != 1 {
		t.Fatalf("order.accepted delivered %d times, want 1 after the dead letter", n)
	}

	// Operator fixes the bug and re-queues the dead letter.
	broken.Store(false)
	var id string
	_ = pool.QueryRow(context.Background(), "SELECT id FROM outbox_events WHERE event_type = 'order.created'").Scan(&id)
	if err := outbox.NewAdmin(pool).Requeue(context.Background(), merchantID, id); err != nil {
		t.Fatalf("requeue: %v", err)
	}
	if err := outbox.NewAdmin(pool).Requeue(context.Background(), merchantID, id); errCode(err) != "EVENT_NOT_DEAD_LETTERED" {
		t.Fatalf("second requeue: %v", err)
	}
	drain(t, w)
	if n := count(t, "SELECT count(*) FROM outbox_events WHERE published_at IS NOT NULL"); n != 2 {
		t.Errorf("published = %d, want 2 after requeue", n)
	}
	// The re-queued order.created arrived after order.accepted: the consumer must
	// record it but not show the customer stale news.
	if n := count(t, "SELECT count(*) FROM notification_logs WHERE event_type = 'order.created' AND superseded"); n != 1 {
		t.Errorf("stale re-queued event not marked superseded")
	}
	if n := count(t, "SELECT count(*) FROM notification_logs WHERE event_type = 'order.accepted' AND NOT superseded"); n != 1 {
		t.Errorf("the newer event should stay the customer's latest notification")
	}
}

func TestWorker_PermanentErrorIsDeadLetteredImmediately(t *testing.T) {
	outboxReset(t)
	makeEvents(t, 1, 0)
	pub := pubFunc(func(context.Context, outbox.Event) error {
		return fmt.Errorf("bad payload: %w", outbox.ErrPermanent)
	})
	res, err := outbox.NewWorker(pool, pub, fastConfig(), quietLog).ProcessBatch(context.Background())
	if err != nil || res.DeadLettered != 1 {
		t.Fatalf("result %+v err %v, want 1 dead-lettered on first attempt", res, err)
	}
}

// The classic at-least-once case: the consumer got the event, then the worker
// died before recording that. The event must be delivered again, and the
// consumer must not act twice.
func TestWorker_CrashAfterDeliveryBeforeCommit_RedeliversWithoutDuplicateEffect(t *testing.T) {
	outboxReset(t)
	makeEvents(t, 1, 0)
	sink := notify.NewSink(pool)

	ctx, crash := context.WithCancel(context.Background())
	crashing := pubFunc(func(_ context.Context, e outbox.Event) error {
		err := sink.Publish(context.Background(), e) // consumer receives and stores it...
		crash()                                      // ...then the worker process "dies"
		return err
	})
	if _, err := outbox.NewWorker(pool, crashing, fastConfig(), quietLog).ProcessBatch(ctx); err == nil {
		t.Fatal("expected the batch to abort")
	}
	if n := count(t, "SELECT count(*) FROM outbox_events WHERE published_at IS NULL"); n != 1 {
		t.Fatalf("event should still be pending after the crash")
	}

	drain(t, outbox.NewWorker(pool, sink, fastConfig(), quietLog)) // a fresh worker takes over

	var rows, dups int
	_ = pool.QueryRow(context.Background(), "SELECT count(*), sum(duplicate_deliveries) FROM notification_logs").Scan(&rows, &dups)
	if rows != 1 || dups != 1 {
		t.Fatalf("notifications = %d with %d duplicate deliveries, want 1 notification and 1 absorbed duplicate", rows, dups)
	}
}

// Roadmap scenario 5: kill the worker in the middle of a backlog, start a new
// one, and check that every committed event is eventually delivered.
func TestWorker_HardStopMidBacklog_NoEventLost(t *testing.T) {
	outboxReset(t)
	makeEvents(t, 60, 1) // 120 events
	sink := notify.NewSink(pool, notify.WithDelay(time.Millisecond))
	cfg := fastConfig()
	cfg.BatchSize = 10

	ctx, kill := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		w := outbox.NewWorker(pool, sink, cfg, quietLog)
		for ctx.Err() == nil {
			_, _ = w.ProcessBatch(ctx) // a hard kill aborts the batch in flight
		}
	}()
	for count(t, "SELECT count(*) FROM outbox_events WHERE published_at IS NOT NULL") < 30 {
		time.Sleep(5 * time.Millisecond)
	}
	kill()
	<-stopped
	before := count(t, "SELECT count(*) FROM outbox_events WHERE published_at IS NOT NULL")
	if before >= 120 {
		t.Fatal("worker finished before it could be killed; make the backlog bigger")
	}

	drain(t, outbox.NewWorker(pool, sink, cfg, quietLog))

	if n := count(t, "SELECT count(*) FROM outbox_events WHERE published_at IS NOT NULL"); n != 120 {
		t.Errorf("published = %d, want all 120", n)
	}
	if n := count(t, "SELECT count(*) FROM notification_logs"); n != 120 {
		t.Errorf("distinct notifications = %d, want 120 (one per event)", n)
	}
	t.Logf("killed after %d/120 published; duplicates absorbed by consumer: %d",
		before, count(t, "SELECT COALESCE(sum(duplicate_deliveries),0) FROM notification_logs"))
}

// Several workers at once: SKIP LOCKED means no event is delivered twice, and
// the per-order rule means each order's events arrive in the order they happened.
func TestWorker_ConcurrentWorkers_NoDoubleDeliveryAndOrderPreserved(t *testing.T) {
	outboxReset(t)
	makeEvents(t, 40, 4) // 200 events, 5 per order
	sink := notify.NewSink(pool, notify.WithDelay(200*time.Microsecond))
	cfg := fastConfig()
	cfg.BatchSize = 7

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := outbox.NewWorker(pool, sink, cfg, quietLog)
			idle := 0
			for idle < 20 {
				res, err := w.ProcessBatch(context.Background())
				if err != nil {
					t.Errorf("worker: %v", err)
					return
				}
				if res.Claimed == 0 {
					idle++
					time.Sleep(2 * time.Millisecond)
				} else {
					idle = 0
				}
			}
		}()
	}
	wg.Wait()

	if n := count(t, "SELECT count(*) FROM notification_logs"); n != 200 {
		t.Fatalf("notifications = %d, want 200", n)
	}
	if n := count(t, "SELECT COALESCE(sum(duplicate_deliveries),0) FROM notification_logs"); n != 0 {
		t.Errorf("duplicate deliveries = %d, want 0: two workers processed the same event", n)
	}
	// For every order, arrival order at the consumer must follow event order.
	outOfOrder := count(t, `
		SELECT count(*) FROM (
		  SELECT event_sequence_no,
		         lag(event_sequence_no) OVER (PARTITION BY aggregate_id ORDER BY arrival_no) AS prev
		    FROM notification_logs) x
		 WHERE prev > event_sequence_no`)
	if outOfOrder != 0 {
		t.Errorf("%d events arrived before an earlier event of the same order", outOfOrder)
	}
}

func TestAPI_OutboxAdmin(t *testing.T) {
	outboxReset(t)
	makeEvents(t, 2, 1) // 4 events
	api := newAPI(t)

	r := api.do("GET", "/api/v1/outbox/stats", nil, authHeader)
	if r.Status != 200 || dataOf(r)["pending"].(float64) != 4 {
		t.Fatalf("stats before: %d %v", r.Status, r.Body)
	}
	drain(t, outbox.NewWorker(pool, notify.NewSink(pool), fastConfig(), quietLog))

	r = api.do("GET", "/api/v1/outbox/stats", nil, authHeader)
	d := dataOf(r)
	if d["pending"].(float64) != 0 || d["published"].(float64) != 4 || d["lag_p95_ms"] == nil {
		t.Fatalf("stats after: %v", r.Body)
	}
	r = api.do("GET", "/api/v1/outbox/events?state=published&limit=10", nil, authHeader)
	if list, _ := r.Body["data"].([]any); r.Status != 200 || len(list) != 4 {
		t.Fatalf("list: %d %v", r.Status, r.Body)
	}
	if r := api.do("GET", "/api/v1/outbox/events?state=bogus", nil, authHeader); r.Status != 400 {
		t.Fatalf("bad state: %d", r.Status)
	}
	if r := api.do("POST", "/api/v1/outbox/events/00000000-0000-0000-0000-000000000000/retry", nil, authHeader); r.Status != 404 {
		t.Fatalf("retry unknown: %d", r.Status)
	}
}
