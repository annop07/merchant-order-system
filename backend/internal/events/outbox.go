// Package events implements the write side of the transactional outbox.
//
// Business code calls Append with the *same transaction* that changes the
// business data. Either both the change and its event are committed, or
// neither is, so an event can never be lost between "DB updated" and
// "message published". A background worker (week 4) reads pending rows and
// delivers them at-least-once; consumers must therefore be idempotent and can
// de-duplicate on the event ID.
package events

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/your-username/merchant-order-system/internal/platform/database"
)

// Event types emitted by the order module.
const (
	OrderCreated            = "order.created"
	OrderAccepted           = "order.accepted"
	OrderRejected           = "order.rejected"
	OrderPreparationStarted = "order.preparation_started"
	OrderReady              = "order.ready"
	OrderCompleted          = "order.completed"
	OrderCancelled          = "order.cancelled"
)

// Event is a fact that happened to an aggregate (e.g. an order).
type Event struct {
	AggregateType string
	AggregateID   string
	Type          string
	Payload       any
}

// Append writes e to the outbox using tx. tx must be the transaction that
// performs the corresponding business change.
func Append(ctx context.Context, tx database.DBTX, e Event) error {
	payload, err := json.Marshal(e.Payload)
	if err != nil {
		return fmt.Errorf("marshal %s payload: %w", e.Type, err)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO outbox_events (aggregate_type, aggregate_id, event_type, payload)
		VALUES ($1, $2, $3, $4)`,
		e.AggregateType, e.AggregateID, e.Type, payload)
	if err != nil {
		return fmt.Errorf("append %s event: %w", e.Type, err)
	}
	return nil
}
