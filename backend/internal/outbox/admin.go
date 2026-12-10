package outbox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/your-username/merchant-order-system/internal/auth"
	"github.com/your-username/merchant-order-system/internal/platform/apperr"
	"github.com/your-username/merchant-order-system/internal/platform/httpx"
	"github.com/your-username/merchant-order-system/internal/platform/validate"
)

// Every outbox event so far belongs to an order, so merchant scoping is a join
// on orders. A merchant can only see and re-queue events of its own orders.
const merchantEvents = `outbox_events e JOIN orders o ON o.id = e.aggregate_id AND o.merchant_id = $1`

// Stats summarizes the outbox pipeline for one merchant.
type Stats struct {
	Pending             int      `json:"pending"`
	Retrying            int      `json:"retrying"` // pending with at least one failed attempt
	Published           int      `json:"published"`
	DeadLettered        int      `json:"dead_lettered"`
	OldestPendingAgeSec *float64 `json:"oldest_pending_age_seconds,omitempty"`
	// Delivery lag (occurred -> published) over the last 200 published events.
	LagP50Ms *float64 `json:"lag_p50_ms,omitempty"`
	LagP95Ms *float64 `json:"lag_p95_ms,omitempty"`
	// Times the consumer received an event it had already processed.
	DuplicatesAbsorbed int `json:"duplicates_absorbed"`
}

// AdminEvent is an outbox row for the dashboard.
type AdminEvent struct {
	ID            string          `json:"id"`
	SequenceNo    int64           `json:"sequence_no"`
	AggregateID   string          `json:"aggregate_id"`
	OrderNumber   int64           `json:"order_number"`
	Type          string          `json:"event_type"`
	State         string          `json:"state"` // pending | retrying | published | dead_lettered
	Attempts      int             `json:"attempts"`
	LastError     *string         `json:"last_error,omitempty"`
	OccurredAt    time.Time       `json:"occurred_at"`
	NextAttemptAt time.Time       `json:"next_attempt_at"`
	PublishedAt   *time.Time      `json:"published_at,omitempty"`
	FailedAt      *time.Time      `json:"failed_at,omitempty"`
	Payload       json.RawMessage `json:"payload"`
}

// Admin serves outbox inspection endpoints.
type Admin struct {
	pool *pgxpool.Pool
}

// NewAdmin creates an Admin.
func NewAdmin(pool *pgxpool.Pool) *Admin { return &Admin{pool: pool} }

// Routes mounts the admin routes (merchant-authenticated) on r.
func (a *Admin) Routes(r chi.Router) {
	r.Get("/stats", a.handleStats)
	r.Get("/events", a.handleList)
	r.Post("/events/{id}/retry", a.handleRetry)
}

// Stats computes pipeline counters for a merchant.
func (a *Admin) Stats(ctx context.Context, merchantID string) (Stats, error) {
	var s Stats
	err := a.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE e.published_at IS NULL AND e.failed_at IS NULL),
		       count(*) FILTER (WHERE e.published_at IS NULL AND e.failed_at IS NULL AND e.attempts > 0),
		       count(*) FILTER (WHERE e.published_at IS NOT NULL),
		       count(*) FILTER (WHERE e.failed_at IS NOT NULL),
		       extract(epoch FROM now() - min(e.occurred_at) FILTER (WHERE e.published_at IS NULL AND e.failed_at IS NULL))
		  FROM `+merchantEvents, merchantID,
	).Scan(&s.Pending, &s.Retrying, &s.Published, &s.DeadLettered, &s.OldestPendingAgeSec)
	if err != nil {
		return Stats{}, fmt.Errorf("outbox stats: %w", err)
	}

	err = a.pool.QueryRow(ctx, `
		SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY lag_ms),
		       percentile_cont(0.95) WITHIN GROUP (ORDER BY lag_ms)
		  FROM (SELECT extract(epoch FROM e.published_at - e.occurred_at) * 1000 AS lag_ms
		          FROM `+merchantEvents+`
		         WHERE e.published_at IS NOT NULL
		         ORDER BY e.published_at DESC
		         LIMIT 200) recent`, merchantID,
	).Scan(&s.LagP50Ms, &s.LagP95Ms)
	if err != nil {
		return Stats{}, fmt.Errorf("outbox lag: %w", err)
	}

	err = a.pool.QueryRow(ctx, `
		SELECT COALESCE(sum(n.duplicate_deliveries), 0)
		  FROM notification_logs n JOIN orders o ON o.id = n.aggregate_id AND o.merchant_id = $1`, merchantID,
	).Scan(&s.DuplicatesAbsorbed)
	if err != nil {
		return Stats{}, fmt.Errorf("duplicate count: %w", err)
	}
	return s, nil
}

var validStates = map[string]string{
	"pending":       "e.published_at IS NULL AND e.failed_at IS NULL",
	"retrying":      "e.published_at IS NULL AND e.failed_at IS NULL AND e.attempts > 0",
	"published":     "e.published_at IS NOT NULL",
	"dead_lettered": "e.failed_at IS NOT NULL",
}

// List returns the newest events, optionally filtered by state.
func (a *Admin) List(ctx context.Context, merchantID, state string, limit int) ([]AdminEvent, error) {
	where := "TRUE"
	if state != "" {
		cond, ok := validStates[state]
		if !ok {
			return nil, apperr.Validation{"state": "must be pending, retrying, published or dead_lettered"}.Err()
		}
		where = cond
	}
	rows, err := a.pool.Query(ctx, `
		SELECT e.id, e.sequence_no, e.aggregate_id, o.order_number, e.event_type, e.attempts, e.last_error,
		       e.occurred_at, e.next_attempt_at, e.published_at, e.failed_at, e.payload
		  FROM `+merchantEvents+`
		 WHERE `+where+`
		 ORDER BY e.occurred_at DESC, e.sequence_no DESC
		 LIMIT $2`, merchantID, limit)
	if err != nil {
		return nil, fmt.Errorf("list outbox events: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AdminEvent, error) {
		var e AdminEvent
		err := r.Scan(&e.ID, &e.SequenceNo, &e.AggregateID, &e.OrderNumber, &e.Type, &e.Attempts, &e.LastError,
			&e.OccurredAt, &e.NextAttemptAt, &e.PublishedAt, &e.FailedAt, &e.Payload)
		switch {
		case e.FailedAt != nil:
			e.State = "dead_lettered"
		case e.PublishedAt != nil:
			e.State = "published"
		case e.Attempts > 0:
			e.State = "retrying"
		default:
			e.State = "pending"
		}
		return e, err
	})
}

// Requeue gives a dead-lettered event a fresh set of attempts, e.g. after the
// downstream outage was fixed. Only dead-lettered events can be re-queued.
func (a *Admin) Requeue(ctx context.Context, merchantID, eventID string) error {
	eventID, ok := validate.UUID(eventID)
	if !ok {
		return apperr.New(apperr.KindNotFound, "EVENT_NOT_FOUND", "Event not found.")
	}
	tag, err := a.pool.Exec(ctx, `
		UPDATE outbox_events e
		   SET failed_at = NULL, attempts = 0, next_attempt_at = now(), last_error = NULL
		  FROM orders o
		 WHERE e.id = $2 AND o.id = e.aggregate_id AND o.merchant_id = $1
		   AND e.failed_at IS NOT NULL`, merchantID, eventID)
	if err != nil {
		return fmt.Errorf("requeue event: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	var exists bool
	if err := a.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+merchantEvents+` WHERE e.id = $2)`,
		merchantID, eventID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return apperr.New(apperr.KindNotFound, "EVENT_NOT_FOUND", "Event not found.")
	}
	return apperr.New(apperr.KindConflict, "EVENT_NOT_DEAD_LETTERED", "Only dead-lettered events can be re-queued.")
}

func (a *Admin) handleStats(w http.ResponseWriter, r *http.Request) {
	s, err := a.Stats(r.Context(), auth.MerchantID(r.Context()))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteData(w, http.StatusOK, s)
}

func (a *Admin) handleList(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			httpx.WriteError(w, r, apperr.Validation{"limit": "must be between 1 and 200"}.Err())
			return
		}
		limit = n
	}
	list, err := a.List(r.Context(), auth.MerchantID(r.Context()), r.URL.Query().Get("state"), limit)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteData(w, http.StatusOK, list)
}

func (a *Admin) handleRetry(w http.ResponseWriter, r *http.Request) {
	if err := a.Requeue(r.Context(), auth.MerchantID(r.Context()), chi.URLParam(r, "id")); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
