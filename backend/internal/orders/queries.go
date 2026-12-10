package orders

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/your-username/merchant-order-system/internal/platform/apperr"
	"github.com/your-username/merchant-order-system/internal/platform/database"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
	orderColumns    = `id, order_number, status, customer_name, note, subtotal_satang,
	                   status_reason, created_at, updated_at, completed_at`
)

// List returns a page of the merchant's orders, newest first (or oldest first
// for the kitchen board, where the order that has waited longest matters most).
//
// It uses keyset (cursor) pagination on (created_at, id) rather than OFFSET:
// the cost of a page does not grow with how deep the client has scrolled, and
// new orders arriving between requests do not shift pages around.
func (s *Service) List(ctx context.Context, merchantID string, p ListParams) (Page, error) {
	if p.Limit == 0 {
		p.Limit = defaultPageSize
	}
	if p.Limit < 1 || p.Limit > maxPageSize {
		return Page{}, apperr.Validation{"limit": fmt.Sprintf("must be between 1 and %d", maxPageSize)}.Err()
	}
	if p.Status != "" && !p.Status.Valid() {
		return Page{}, apperr.Validation{"status": "unknown status"}.Err()
	}

	sql := "SELECT " + orderColumns + " FROM orders WHERE merchant_id = $1"
	args := []any{merchantID}
	if p.Status != "" {
		args = append(args, string(p.Status))
		sql += " AND status = $" + strconv.Itoa(len(args))
	}
	if p.Cursor != "" {
		c, err := decodeCursor(p.Cursor)
		if err != nil {
			return Page{}, err
		}
		args = append(args, c.CreatedAt, c.ID)
		op := "<"
		if p.Oldest {
			op = ">"
		}
		sql += fmt.Sprintf(" AND (created_at, id) %s ($%d, $%d)", op, len(args)-1, len(args))
	}
	args = append(args, p.Limit+1) // fetch one extra row to know whether another page exists
	// Both directions use the same (merchant_id, [status,] created_at DESC, id DESC)
	// index: Postgres scans it backwards for oldest-first.
	order := " ORDER BY created_at DESC, id DESC"
	if p.Oldest {
		order = " ORDER BY created_at ASC, id ASC"
	}
	sql += order + " LIMIT $" + strconv.Itoa(len(args))

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return Page{}, fmt.Errorf("list orders: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Order, error) { return scanOrder(r) })
	if err != nil {
		return Page{}, fmt.Errorf("scan orders: %w", err)
	}

	page := Page{Orders: list}
	if len(list) > p.Limit {
		page.Orders = list[:p.Limit]
		last := page.Orders[len(page.Orders)-1]
		page.NextCursor = encodeCursor(cursor{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	if err := attachItems(ctx, s.pool, page.Orders); err != nil {
		return Page{}, err
	}
	return page, nil
}

// Stats returns order counts per status and revenue from completed orders.
func (s *Service) Stats(ctx context.Context, merchantID string) (Stats, error) {
	st := Stats{CountByStatus: make(map[Status]int, len(AllStatuses))}
	for _, status := range AllStatuses {
		st.CountByStatus[status] = 0
	}
	rows, err := s.pool.Query(ctx, `
		SELECT status, count(*), COALESCE(sum(subtotal_satang), 0)
		  FROM orders
		 WHERE merchant_id = $1
		 GROUP BY status`, merchantID)
	if err != nil {
		return Stats{}, fmt.Errorf("order stats: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var count int
		var sum int64
		if err := rows.Scan(&status, &count, &sum); err != nil {
			return Stats{}, err
		}
		st.CountByStatus[Status(status)] = count
		if Status(status) == StatusCompleted {
			st.CompletedRevenueSatang = sum
		}
	}
	return st, rows.Err()
}

func getOrder(ctx context.Context, db database.DBTX, merchantID, orderID string) (Order, error) {
	o, err := scanOrder(db.QueryRow(ctx,
		"SELECT "+orderColumns+" FROM orders WHERE id = $1 AND merchant_id = $2", orderID, merchantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, errOrderNotFound
	}
	if err != nil {
		return Order{}, fmt.Errorf("get order: %w", err)
	}
	list := []Order{o}
	if err := attachItems(ctx, db, list); err != nil {
		return Order{}, err
	}
	return list[0], nil
}

// attachItems loads the items of all given orders with ONE query (avoiding the
// N+1 query problem) and groups them with a hash map keyed by order ID.
func attachItems(ctx context.Context, db database.DBTX, list []Order) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]string, len(list))
	index := make(map[string]int, len(list))
	for i, o := range list {
		ids[i] = o.ID
		index[o.ID] = i
		list[i].Items = []Item{}
	}

	rows, err := db.Query(ctx, `
		SELECT order_id, product_id, product_name_snapshot, unit_price_satang, quantity, line_total_satang
		  FROM order_items
		 WHERE order_id = ANY($1::uuid[])
		 ORDER BY order_id, id`, ids)
	if err != nil {
		return fmt.Errorf("load order items: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var orderID string
		var it Item
		if err := rows.Scan(&orderID, &it.ProductID, &it.ProductName, &it.UnitPriceSatang,
			&it.Quantity, &it.LineTotalSatang); err != nil {
			return err
		}
		i := index[orderID]
		list[i].Items = append(list[i].Items, it)
	}
	return rows.Err()
}

func scanOrder(row pgx.Row) (Order, error) {
	var o Order
	var status string
	err := row.Scan(&o.ID, &o.OrderNumber, &status, &o.CustomerName, &o.Note, &o.SubtotalSatang,
		&o.StatusReason, &o.CreatedAt, &o.UpdatedAt, &o.CompletedAt)
	o.Status = Status(status)
	o.AllowedActions = AllowedActions(o.Status)
	return o, err
}

type cursor struct {
	CreatedAt time.Time `json:"t"`
	ID        string    `json:"id"`
}

func encodeCursor(c cursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(s string) (cursor, error) {
	invalid := apperr.Validation{"cursor": "invalid cursor"}.Err()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, invalid
	}
	var c cursor
	if err := json.Unmarshal(b, &c); err != nil || c.CreatedAt.IsZero() {
		return cursor{}, invalid
	}
	if _, err := uuid.Parse(c.ID); err != nil {
		return cursor{}, invalid
	}
	return c, nil
}
