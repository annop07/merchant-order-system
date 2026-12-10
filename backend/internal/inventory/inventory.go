// Package inventory owns every change to products.on_hand_qty and
// products.reserved_qty.
//
// Stock model:
//
//	available = on_hand_qty - reserved_qty
//
//	Reserve  (order created)           reserved += q      requires available >= q
//	Release  (order rejected/cancelled) reserved -= q
//	Consume  (preparation started)      on_hand -= q, reserved -= q
//	Adjust   (merchant restock/wastage) on_hand += delta   requires on_hand+delta >= reserved
//
// All functions take a database.DBTX so the caller decides the transaction
// boundary; order changes and their stock changes must commit together.
//
// Concurrency: every change is a single conditional UPDATE. Under READ
// COMMITTED, a concurrent UPDATE of the same row waits for the first one to
// commit and then re-checks its WHERE clause against the *new* row, so two
// buyers can never both take the last unit. Rows are always touched in
// ascending product ID order so that two multi-item orders cannot deadlock.
package inventory

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/your-username/merchant-order-system/internal/platform/apperr"
	"github.com/your-username/merchant-order-system/internal/platform/database"
)

// Line is a quantity of one product.
type Line struct {
	ProductID string `json:"product_id"`
	Quantity  int    `json:"quantity"`
}

// ReservedLine is a Line plus the product data captured at reservation time,
// used for the order item snapshot.
type ReservedLine struct {
	Line
	ProductName     string `json:"product_name"`
	UnitPriceSatang int64  `json:"unit_price_satang"`
}

// Normalize merges duplicate products and sorts lines by product ID.
// The sort order is what prevents deadlocks between concurrent orders.
func Normalize(lines []Line) []Line {
	merged := make(map[string]int, len(lines)) // O(1) expected lookup per line
	for _, l := range lines {
		merged[l.ProductID] += l.Quantity
	}
	out := make([]Line, 0, len(merged))
	for id, q := range merged {
		out = append(out, Line{ProductID: id, Quantity: q})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProductID < out[j].ProductID }) // O(n log n)
	return out
}

// Reserve reserves stock for every line or returns an error. On error the
// caller must roll back the transaction, which undoes any lines already reserved.
func Reserve(ctx context.Context, tx database.DBTX, merchantID string, lines []Line) ([]ReservedLine, error) {
	lines = Normalize(lines)
	out := make([]ReservedLine, 0, len(lines))

	for _, l := range lines {
		r := ReservedLine{Line: l}
		err := tx.QueryRow(ctx, `
			UPDATE products
			   SET reserved_qty = reserved_qty + $3, updated_at = now()
			 WHERE id = $1 AND merchant_id = $2 AND is_active
			   AND on_hand_qty - reserved_qty >= $3
			RETURNING name, price_satang`,
			l.ProductID, merchantID, l.Quantity,
		).Scan(&r.ProductName, &r.UnitPriceSatang)

		if errors.Is(err, pgx.ErrNoRows) {
			return nil, explainReserveFailure(ctx, tx, merchantID, l)
		}
		if err != nil {
			return nil, fmt.Errorf("reserve product %s: %w", l.ProductID, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// explainReserveFailure turns "0 rows updated" into a precise error for the client.
func explainReserveFailure(ctx context.Context, tx database.DBTX, merchantID string, l Line) error {
	var active bool
	var available int
	err := tx.QueryRow(ctx,
		"SELECT is_active, on_hand_qty - reserved_qty FROM products WHERE id = $1 AND merchant_id = $2",
		l.ProductID, merchantID,
	).Scan(&active, &available)

	switch {
	case errors.Is(err, pgx.ErrNoRows) || (err == nil && !active):
		return apperr.New(apperr.KindUnprocessable, "PRODUCT_UNAVAILABLE",
			"A product in this order does not exist or is not available.").
			WithDetails(map[string]string{"product_id": l.ProductID})
	case err != nil:
		return fmt.Errorf("check product %s: %w", l.ProductID, err)
	default:
		return apperr.New(apperr.KindConflict, "INSUFFICIENT_INVENTORY", "Not enough inventory available.").
			WithDetails(map[string]string{
				"product_id": l.ProductID,
				"requested":  strconv.Itoa(l.Quantity),
				"available":  strconv.Itoa(max(available, 0)),
			})
	}
}

// Release returns reserved stock (order rejected or cancelled before preparation).
func Release(ctx context.Context, tx database.DBTX, lines []Line) error {
	return applyEach(ctx, tx, lines, `
		UPDATE products
		   SET reserved_qty = reserved_qty - $2, updated_at = now()
		 WHERE id = $1 AND reserved_qty >= $2`)
}

// Consume turns a reservation into an actual stock deduction (preparation started).
func Consume(ctx context.Context, tx database.DBTX, lines []Line) error {
	return applyEach(ctx, tx, lines, `
		UPDATE products
		   SET on_hand_qty = on_hand_qty - $2, reserved_qty = reserved_qty - $2, updated_at = now()
		 WHERE id = $1 AND reserved_qty >= $2`)
}

func applyEach(ctx context.Context, tx database.DBTX, lines []Line, sql string) error {
	for _, l := range Normalize(lines) {
		tag, err := tx.Exec(ctx, sql, l.ProductID, l.Quantity)
		if err != nil {
			return fmt.Errorf("update product %s: %w", l.ProductID, err)
		}
		if tag.RowsAffected() != 1 {
			// Should be impossible: an open order always holds its reservation.
			// Failing loudly (and rolling back) beats silently corrupting stock.
			return fmt.Errorf("inventory invariant violated: product %s has less than %d reserved", l.ProductID, l.Quantity)
		}
	}
	return nil
}

// Adjust changes physical stock by delta (positive = restock, negative =
// wastage/correction) and records an audit row. Stock may not drop below what
// is already reserved for open orders.
func Adjust(ctx context.Context, tx database.DBTX, merchantID, productID string, delta int, reason string) error {
	var onHandAfter int
	err := tx.QueryRow(ctx, `
		UPDATE products
		   SET on_hand_qty = on_hand_qty + $3, updated_at = now()
		 WHERE id = $1 AND merchant_id = $2
		   AND on_hand_qty + $3 >= reserved_qty
		RETURNING on_hand_qty`,
		productID, merchantID, delta,
	).Scan(&onHandAfter)

	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		if err := tx.QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM products WHERE id = $1 AND merchant_id = $2)", productID, merchantID,
		).Scan(&exists); err != nil {
			return fmt.Errorf("check product %s: %w", productID, err)
		}
		if !exists {
			return apperr.New(apperr.KindNotFound, "PRODUCT_NOT_FOUND", "Product not found.")
		}
		return apperr.New(apperr.KindConflict, "STOCK_BELOW_RESERVED",
			"Stock cannot go below the quantity already reserved for open orders.")
	}
	if err != nil {
		return fmt.Errorf("adjust product %s: %w", productID, err)
	}
	return RecordAdjustment(ctx, tx, productID, delta, reason, onHandAfter)
}

// RecordAdjustment writes an inventory_adjustments audit row.
func RecordAdjustment(ctx context.Context, tx database.DBTX, productID string, delta int, reason string, onHandAfter int) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO inventory_adjustments (product_id, delta, reason, on_hand_after)
		VALUES ($1, $2, $3, $4)`, productID, delta, reason, onHandAfter)
	if err != nil {
		return fmt.Errorf("record adjustment: %w", err)
	}
	return nil
}
