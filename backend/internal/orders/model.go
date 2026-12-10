package orders

import "time"

// Order is the API representation of an order.
type Order struct {
	ID             string     `json:"id"`
	OrderNumber    int64      `json:"order_number"`
	Status         Status     `json:"status"`
	CustomerName   string     `json:"customer_name"`
	Note           string     `json:"note"`
	SubtotalSatang int64      `json:"subtotal_satang"`
	StatusReason   string     `json:"status_reason,omitempty"`
	Items          []Item     `json:"items"`
	AllowedActions []Action   `json:"allowed_actions"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
}

// Item is one line of an order, with the product name and price as they were
// when the order was placed.
type Item struct {
	ProductID       string `json:"product_id"`
	ProductName     string `json:"product_name"`
	UnitPriceSatang int64  `json:"unit_price_satang"`
	Quantity        int    `json:"quantity"`
	LineTotalSatang int64  `json:"line_total_satang"`
}

// CreateInput is the body of POST /orders (plus the Idempotency-Key header).
type CreateInput struct {
	MerchantID     string      `json:"merchant_id"`
	CustomerName   string      `json:"customer_name"`
	Note           string      `json:"note"`
	Items          []ItemInput `json:"items"`
	IdempotencyKey string      `json:"-"`
}

// ItemInput is one requested line.
type ItemInput struct {
	ProductID string `json:"product_id"`
	Quantity  int    `json:"quantity"`
}

// TransitionInput is the optional body of action endpoints.
type TransitionInput struct {
	Reason string `json:"reason"`
}

// ListParams filters and paginates order history.
type ListParams struct {
	Status Status // empty = all
	Oldest bool   // oldest first (the kitchen board); default newest first (history)
	Limit  int
	Cursor string // opaque, from a previous page's NextCursor
}

// Page is one page of orders.
type Page struct {
	Orders     []Order `json:"data"`
	NextCursor string  `json:"next_cursor,omitempty"`
}

// Stats is a basic operational summary for the dashboard.
type Stats struct {
	CountByStatus          map[Status]int `json:"count_by_status"`
	CompletedRevenueSatang int64          `json:"completed_revenue_satang"`
}
