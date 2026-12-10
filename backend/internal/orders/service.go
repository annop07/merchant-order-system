// Package orders implements order creation, the order lifecycle and order history.
package orders

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/your-username/merchant-order-system/internal/events"
	"github.com/your-username/merchant-order-system/internal/inventory"
	"github.com/your-username/merchant-order-system/internal/platform/apperr"
	"github.com/your-username/merchant-order-system/internal/platform/database"
	"github.com/your-username/merchant-order-system/internal/platform/validate"
)

const (
	maxItemsPerOrder   = 50
	maxQuantityPerItem = 100
	aggregateOrder     = "order"
)

var (
	errOrderNotFound = apperr.New(apperr.KindNotFound, "ORDER_NOT_FOUND", "Order not found.")
	// errDuplicateKey is internal: it aborts the transaction so the caller can replay.
	errDuplicateKey = errors.New("idempotency key already used")
)

// Service implements order use cases.
type Service struct {
	pool *pgxpool.Pool
}

// NewService creates a Service.
func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// Create places an order and reserves its stock in one transaction.
//
// Idempotency: the order row is inserted FIRST with
// ON CONFLICT (merchant_id, idempotency_key) DO NOTHING. A concurrent request
// with the same key blocks on the unique index until the first transaction
// finishes, then sees the conflict and replays the stored order instead of
// reserving stock a second time. The returned bool is true for a replay.
//
// If the first attempt fails (e.g. out of stock) nothing is stored, so a
// retry with the same key is evaluated again from scratch.
func (s *Service) Create(ctx context.Context, in CreateInput) (Order, bool, error) {
	lines, err := validateCreate(&in)
	if err != nil {
		return Order{}, false, err
	}
	hash := requestHash(in, lines)

	var orderID string
	err = database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var orderNumber int64
		err := tx.QueryRow(ctx, `
			INSERT INTO orders (merchant_id, idempotency_key, request_hash, status, customer_name, note)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (merchant_id, idempotency_key) DO NOTHING
			RETURNING id, order_number`,
			in.MerchantID, in.IdempotencyKey, hash, StatusCreated, in.CustomerName, in.Note,
		).Scan(&orderID, &orderNumber)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return errDuplicateKey
		case database.IsForeignKeyViolation(err, ""):
			return apperr.New(apperr.KindNotFound, "MERCHANT_NOT_FOUND", "Merchant not found.")
		case err != nil:
			return fmt.Errorf("insert order: %w", err)
		}

		reserved, err := inventory.Reserve(ctx, tx, in.MerchantID, lines)
		if err != nil {
			return err // rollback undoes the order row and any partial reservation
		}

		subtotal, err := insertItems(ctx, tx, orderID, reserved)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			"UPDATE orders SET subtotal_satang = $2 WHERE id = $1", orderID, subtotal); err != nil {
			return fmt.Errorf("set subtotal: %w", err)
		}

		return events.Append(ctx, tx, events.Event{
			AggregateType: aggregateOrder,
			AggregateID:   orderID,
			Type:          events.OrderCreated,
			Payload: map[string]any{
				"order_id":        orderID,
				"order_number":    orderNumber,
				"merchant_id":     in.MerchantID,
				"status":          StatusCreated,
				"subtotal_satang": subtotal,
				"items":           reserved,
			},
		})
	})

	if errors.Is(err, errDuplicateKey) {
		return s.replay(ctx, in.MerchantID, in.IdempotencyKey, hash)
	}
	if err != nil {
		return Order{}, false, err
	}
	o, err := getOrder(ctx, s.pool, in.MerchantID, orderID)
	return o, false, err
}

// replay returns the order created by an earlier request with the same key,
// provided the payload is the same. It returns the order's *current* state.
func (s *Service) replay(ctx context.Context, merchantID, key string, hash []byte) (Order, bool, error) {
	var id string
	var storedHash []byte
	err := s.pool.QueryRow(ctx,
		"SELECT id, request_hash FROM orders WHERE merchant_id = $1 AND idempotency_key = $2",
		merchantID, key,
	).Scan(&id, &storedHash)
	if err != nil {
		return Order{}, false, fmt.Errorf("load order for idempotency key: %w", err)
	}
	if !bytes.Equal(storedHash, hash) {
		return Order{}, false, apperr.New(apperr.KindUnprocessable, "IDEMPOTENCY_KEY_REUSED",
			"This Idempotency-Key was already used with a different request body.")
	}
	o, err := getOrder(ctx, s.pool, merchantID, id)
	return o, true, err
}

// insertItems stores all lines in one round trip and returns the subtotal.
func insertItems(ctx context.Context, tx pgx.Tx, orderID string, lines []inventory.ReservedLine) (int64, error) {
	var subtotal int64
	ids := make([]string, len(lines))
	names := make([]string, len(lines))
	prices := make([]int64, len(lines))
	qtys := make([]int32, len(lines))
	for i, l := range lines {
		ids[i], names[i], prices[i], qtys[i] = l.ProductID, l.ProductName, l.UnitPriceSatang, int32(l.Quantity)
		subtotal += l.UnitPriceSatang * int64(l.Quantity)
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO order_items
		       (order_id, product_id, product_name_snapshot, unit_price_satang, quantity, line_total_satang)
		SELECT $1, p, n, u, q, u * q
		  FROM unnest($2::uuid[], $3::text[], $4::bigint[], $5::int[]) AS t(p, n, u, q)`,
		orderID, ids, names, prices, qtys)
	if err != nil {
		return 0, fmt.Errorf("insert order items: %w", err)
	}
	return subtotal, nil
}

// Transition applies a lifecycle action (accept, cancel, ...) to an order.
//
// The order row is locked with SELECT ... FOR UPDATE, so two concurrent
// actions on the same order are serialized: the second one sees the new
// status and is validated against it. That is what makes "cancel twice"
// release stock exactly once.
func (s *Service) Transition(ctx context.Context, merchantID, orderID string, action Action, reason string) (Order, error) {
	orderID, ok := validate.UUID(orderID)
	if !ok {
		return Order{}, errOrderNotFound
	}
	reason = strings.TrimSpace(reason)
	if !validate.TextBetween(reason, 0, 500) {
		return Order{}, apperr.Validation{"reason": "must be at most 500 characters of valid text"}.Err()
	}
	if action != ActionReject && action != ActionCancel {
		reason = "" // only rejections and cancellations carry a reason
	}

	var order Order
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var current string
		err := tx.QueryRow(ctx,
			"SELECT status FROM orders WHERE id = $1 AND merchant_id = $2 FOR UPDATE",
			orderID, merchantID,
		).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return errOrderNotFound
		}
		if err != nil {
			return fmt.Errorf("lock order: %w", err)
		}

		t, err := Next(Status(current), action)
		if err != nil {
			return err
		}

		if t.Inventory != InventoryNone {
			lines, err := loadLines(ctx, tx, orderID)
			if err != nil {
				return err
			}
			switch t.Inventory {
			case InventoryRelease:
				err = inventory.Release(ctx, tx, lines)
			case InventoryConsume:
				err = inventory.Consume(ctx, tx, lines)
			}
			if err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `
			UPDATE orders
			   SET status        = $2,
			       status_reason = CASE WHEN $3 <> '' THEN $3 ELSE status_reason END,
			       completed_at  = CASE WHEN $2 = 'COMPLETED' THEN now() ELSE completed_at END,
			       updated_at    = now()
			 WHERE id = $1`,
			orderID, string(t.To), reason); err != nil {
			return fmt.Errorf("update order status: %w", err)
		}

		if err := events.Append(ctx, tx, events.Event{
			AggregateType: aggregateOrder,
			AggregateID:   orderID,
			Type:          t.EventType,
			Payload: map[string]any{
				"order_id":    orderID,
				"merchant_id": merchantID,
				"from_status": t.From,
				"to_status":   t.To,
				"reason":      reason,
			},
		}); err != nil {
			return err
		}

		order, err = getOrder(ctx, tx, merchantID, orderID)
		return err
	})
	return order, err
}

// Get returns one order of the merchant.
func (s *Service) Get(ctx context.Context, merchantID, orderID string) (Order, error) {
	orderID, ok := validate.UUID(orderID)
	if !ok {
		return Order{}, errOrderNotFound
	}
	return getOrder(ctx, s.pool, merchantID, orderID)
}

func loadLines(ctx context.Context, db database.DBTX, orderID string) ([]inventory.Line, error) {
	rows, err := db.Query(ctx,
		"SELECT product_id, quantity FROM order_items WHERE order_id = $1", orderID)
	if err != nil {
		return nil, fmt.Errorf("load order lines: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (inventory.Line, error) {
		var l inventory.Line
		err := r.Scan(&l.ProductID, &l.Quantity)
		return l, err
	})
}

func validateCreate(in *CreateInput) ([]inventory.Line, error) {
	in.IdempotencyKey = strings.TrimSpace(in.IdempotencyKey)
	if in.IdempotencyKey == "" {
		return nil, apperr.New(apperr.KindInvalid, "IDEMPOTENCY_KEY_REQUIRED",
			"The Idempotency-Key header is required when creating an order.")
	}
	in.CustomerName = strings.TrimSpace(in.CustomerName)
	in.Note = strings.TrimSpace(in.Note)

	v := apperr.Validation{}
	if len(in.IdempotencyKey) > 255 || !validate.Text(in.IdempotencyKey) {
		v.Add("Idempotency-Key", "must be at most 255 bytes of valid text")
	}
	// Canonical form from here on: every later step (merging, lock order, hash, SQL) sees one spelling.
	if id, ok := validate.UUID(in.MerchantID); ok {
		in.MerchantID = id
	} else {
		v.Add("merchant_id", "must be a UUID")
	}
	if !validate.TextBetween(in.CustomerName, 1, 100) {
		v.Add("customer_name", "must be 1-100 characters of valid text")
	}
	if !validate.TextBetween(in.Note, 0, 500) {
		v.Add("note", "must be at most 500 characters of valid text")
	}
	if n := len(in.Items); n < 1 || n > maxItemsPerOrder {
		v.Add("items", fmt.Sprintf("must contain 1-%d items", maxItemsPerOrder))
	}

	lines := make([]inventory.Line, 0, len(in.Items))
	for i, it := range in.Items {
		productID, ok := validate.UUID(it.ProductID)
		if !ok {
			v.Add(fmt.Sprintf("items[%d].product_id", i), "must be a UUID")
		}
		if it.Quantity < 1 || it.Quantity > maxQuantityPerItem {
			v.Add(fmt.Sprintf("items[%d].quantity", i), fmt.Sprintf("must be between 1 and %d", maxQuantityPerItem))
		}
		// Canonical IDs: "{ABC…}", "abc…" and "ABC…" must merge into one line and lock in one order.
		lines = append(lines, inventory.Line{ProductID: productID, Quantity: it.Quantity})
	}
	if err := v.Err(); err != nil {
		return nil, err
	}

	lines = inventory.Normalize(lines)
	for _, l := range lines {
		if l.Quantity > maxQuantityPerItem {
			return nil, apperr.Validation{"items": "total quantity per product exceeds the limit"}.Err()
		}
	}
	return lines, nil
}

// requestHash fingerprints the semantic content of a create request.
// Lines are already merged and sorted, so item order does not change the hash.
func requestHash(in CreateInput, lines []inventory.Line) []byte {
	canonical, _ := json.Marshal(struct {
		MerchantID   string           `json:"merchant_id"`
		CustomerName string           `json:"customer_name"`
		Note         string           `json:"note"`
		Lines        []inventory.Line `json:"lines"`
	}{in.MerchantID, in.CustomerName, in.Note, lines}) // MerchantID is canonical after validateCreate
	sum := sha256.Sum256(canonical)
	return sum[:]
}
