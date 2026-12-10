// Package notify is a mock "customer notification service": the downstream
// system the outbox worker delivers order events to.
//
// It behaves like a real consumer of an at-least-once stream: it records which
// event IDs it has already handled and turns repeats into no-ops, so a
// redelivered event never sends the customer a second message, and it does not
// send an event that is older than one it already sent for the same order.
//
// For failure testing it can be told to fail a fraction of deliveries and to
// be slow, simulating an unreliable network dependency.
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/your-username/merchant-order-system/internal/outbox"
)

// ErrSimulatedOutage is returned for injected failures.
var ErrSimulatedOutage = errors.New("notification service unavailable (simulated)")

// Sink stores one notification per event in notification_logs.
type Sink struct {
	pool        *pgxpool.Pool
	failureRate float64       // 0..1 share of deliveries that fail on purpose
	delay       time.Duration // artificial latency per delivery
	rnd         func() float64
}

// Option configures a Sink.
type Option func(*Sink)

// WithFailureRate makes a share (0..1) of deliveries fail with ErrSimulatedOutage.
func WithFailureRate(r float64) Option { return func(s *Sink) { s.failureRate = r } }

// WithDelay adds latency to every delivery.
func WithDelay(d time.Duration) Option { return func(s *Sink) { s.delay = d } }

// NewSink creates a Sink.
func NewSink(pool *pgxpool.Pool, opts ...Option) *Sink {
	s := &Sink{pool: pool, rnd: rand.Float64}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Publish implements outbox.Publisher.
func (s *Sink) Publish(ctx context.Context, e outbox.Event) error {
	if s.delay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.delay):
		}
	}
	if s.failureRate > 0 && s.rnd() < s.failureRate {
		return ErrSimulatedOutage
	}

	// The INSERT is the side effect ("send the message"). The primary key on
	// event_id is the idempotency check: a repeat only increments a counter.
	//
	// Staleness check: the worker keeps each order's events in order, except
	// when a dead-lettered event is re-queued after later events were already
	// delivered. Telling a customer "we received your order" after "your order
	// was cancelled" would be wrong, so an event older than one already
	// delivered for the same order is recorded as superseded and not sent.
	_, err := s.pool.Exec(ctx, `
		INSERT INTO notification_logs (event_id, event_sequence_no, aggregate_id, event_type, message, superseded)
		VALUES ($1, $2, $3, $4, $5,
		        EXISTS (SELECT 1 FROM notification_logs
		                 WHERE aggregate_id = $3 AND event_sequence_no > $2 AND NOT superseded))
		ON CONFLICT (event_id) DO UPDATE
		   SET duplicate_deliveries = notification_logs.duplicate_deliveries + 1`,
		e.ID, e.SequenceNo, e.AggregateID, e.Type, message(e))
	if err != nil {
		return fmt.Errorf("store notification: %w", err)
	}
	return nil
}

// message renders the text a customer would receive.
func message(e outbox.Event) string {
	var p struct {
		OrderNumber int64  `json:"order_number"`
		Reason      string `json:"reason"`
	}
	_ = json.Unmarshal(e.Payload, &p)

	text := map[string]string{
		"order.created":             "We received your order.",
		"order.accepted":            "The restaurant accepted your order.",
		"order.rejected":            "Sorry, the restaurant could not take your order.",
		"order.preparation_started": "Your food is being prepared.",
		"order.ready":               "Your order is ready for pickup.",
		"order.completed":           "Your order was handed over. Enjoy!",
		"order.cancelled":           "Your order was cancelled.",
	}[e.Type]
	if text == "" {
		text = "Order update: " + e.Type
	}
	if p.Reason != "" {
		text += " Reason: " + p.Reason
	}
	return text
}
