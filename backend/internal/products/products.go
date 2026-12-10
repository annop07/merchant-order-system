// Package products manages the merchant's catalogue. Stock quantities are
// changed only through the inventory package.
package products

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/your-username/merchant-order-system/internal/inventory"
	"github.com/your-username/merchant-order-system/internal/platform/apperr"
	"github.com/your-username/merchant-order-system/internal/platform/database"
	"github.com/your-username/merchant-order-system/internal/platform/validate"
)

// Product is the API representation of a product.
type Product struct {
	ID           string    `json:"id"`
	SKU          string    `json:"sku"`
	Name         string    `json:"name"`
	PriceSatang  int64     `json:"price_satang"`
	OnHandQty    int       `json:"on_hand_qty"`
	ReservedQty  int       `json:"reserved_qty"`
	AvailableQty int       `json:"available_qty"`
	IsActive     bool      `json:"is_active"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// CreateInput is the body of POST /products.
type CreateInput struct {
	SKU          string `json:"sku"`
	Name         string `json:"name"`
	PriceSatang  int64  `json:"price_satang"`
	InitialStock int    `json:"initial_stock"`
}

// UpdateInput is the body of PATCH /products/{id}. Nil fields are left unchanged.
// SKU is immutable; stock is changed through stock adjustments.
type UpdateInput struct {
	Name        *string `json:"name"`
	PriceSatang *int64  `json:"price_satang"`
	IsActive    *bool   `json:"is_active"`
}

// StockAdjustmentInput is the body of POST /products/{id}/stock-adjustments.
type StockAdjustmentInput struct {
	Delta  int    `json:"delta"`
	Reason string `json:"reason"`
}

const (
	maxPriceSatang = 100_000_000 // 1,000,000 THB
	maxStockChange = 100_000
)

// Service implements product use cases.
type Service struct {
	pool *pgxpool.Pool
}

// NewService creates a Service.
func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// Create adds a product and records its initial stock as an adjustment.
func (s *Service) Create(ctx context.Context, merchantID string, in CreateInput) (Product, error) {
	in.SKU, in.Name = strings.TrimSpace(in.SKU), strings.TrimSpace(in.Name)
	v := apperr.Validation{}
	if !validate.TextBetween(in.SKU, 1, 64) {
		v.Add("sku", "must be 1-64 characters of valid text")
	}
	validateName(v, in.Name)
	validatePrice(v, in.PriceSatang)
	if in.InitialStock < 0 || in.InitialStock > maxStockChange {
		v.Add("initial_stock", fmt.Sprintf("must be between 0 and %d", maxStockChange))
	}
	if err := v.Err(); err != nil {
		return Product{}, err
	}

	var p Product
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		p, err = scanProduct(tx.QueryRow(ctx, `
			INSERT INTO products (merchant_id, sku, name, price_satang, on_hand_qty)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING `+productColumns,
			merchantID, in.SKU, in.Name, in.PriceSatang, in.InitialStock))
		if err != nil {
			return err
		}
		if in.InitialStock > 0 {
			return inventory.RecordAdjustment(ctx, tx, p.ID, in.InitialStock, "initial stock", in.InitialStock)
		}
		return nil
	})
	if database.IsUniqueViolation(err, "products_merchant_sku_key") {
		return Product{}, apperr.New(apperr.KindConflict, "SKU_ALREADY_EXISTS", "A product with this SKU already exists.")
	}
	return p, err
}

// Get returns one product of the merchant.
func (s *Service) Get(ctx context.Context, merchantID, id string) (Product, error) {
	id, err := canonicalID(id)
	if err != nil {
		return Product{}, err
	}
	return getProduct(ctx, s.pool, merchantID, id)
}

// List returns all products of the merchant, ordered by name.
// The catalogue of a single restaurant is small, so it is not paginated yet.
func (s *Service) List(ctx context.Context, merchantID string) ([]Product, error) {
	rows, err := s.pool.Query(ctx,
		"SELECT "+productColumns+" FROM products WHERE merchant_id = $1 ORDER BY name, id", merchantID)
	if err != nil {
		return nil, fmt.Errorf("list products: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Product, error) { return scanProduct(r) })
}

// Update changes name, price or active flag.
func (s *Service) Update(ctx context.Context, merchantID, id string, in UpdateInput) (Product, error) {
	id, err := canonicalID(id)
	if err != nil {
		return Product{}, err
	}
	v := apperr.Validation{}
	if in.Name != nil {
		trimmed := strings.TrimSpace(*in.Name)
		in.Name = &trimmed
		validateName(v, trimmed)
	}
	if in.PriceSatang != nil {
		validatePrice(v, *in.PriceSatang)
	}
	if in.Name == nil && in.PriceSatang == nil && in.IsActive == nil {
		v.Add("body", "at least one of name, price_satang, is_active is required")
	}
	if err := v.Err(); err != nil {
		return Product{}, err
	}

	p, err := scanProduct(s.pool.QueryRow(ctx, `
		UPDATE products
		   SET name         = COALESCE($3, name),
		       price_satang = COALESCE($4, price_satang),
		       is_active    = COALESCE($5, is_active),
		       updated_at   = now()
		 WHERE id = $1 AND merchant_id = $2
		RETURNING `+productColumns,
		id, merchantID, in.Name, in.PriceSatang, in.IsActive))
	if errors.Is(err, pgx.ErrNoRows) {
		return Product{}, errProductNotFound
	}
	return p, err
}

// AdjustStock changes on-hand stock and returns the updated product.
func (s *Service) AdjustStock(ctx context.Context, merchantID, id string, in StockAdjustmentInput) (Product, error) {
	id, err := canonicalID(id)
	if err != nil {
		return Product{}, err
	}
	in.Reason = strings.TrimSpace(in.Reason)
	v := apperr.Validation{}
	if in.Delta == 0 || in.Delta > maxStockChange || in.Delta < -maxStockChange {
		v.Add("delta", fmt.Sprintf("must be non-zero and between -%d and %d", maxStockChange, maxStockChange))
	}
	if !validate.TextBetween(in.Reason, 1, 200) {
		v.Add("reason", "must be 1-200 characters of valid text")
	}
	if err := v.Err(); err != nil {
		return Product{}, err
	}

	var p Product
	err = database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := inventory.Adjust(ctx, tx, merchantID, id, in.Delta, in.Reason); err != nil {
			return err
		}
		var err error
		p, err = getProduct(ctx, tx, merchantID, id)
		return err
	})
	return p, err
}

var errProductNotFound = apperr.New(apperr.KindNotFound, "PRODUCT_NOT_FOUND", "Product not found.")

const productColumns = "id, sku, name, price_satang, on_hand_qty, reserved_qty, is_active, created_at, updated_at"

func getProduct(ctx context.Context, db database.DBTX, merchantID, id string) (Product, error) {
	p, err := scanProduct(db.QueryRow(ctx,
		"SELECT "+productColumns+" FROM products WHERE id = $1 AND merchant_id = $2", id, merchantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Product{}, errProductNotFound
	}
	return p, err
}

func scanProduct(row pgx.Row) (Product, error) {
	var p Product
	err := row.Scan(&p.ID, &p.SKU, &p.Name, &p.PriceSatang, &p.OnHandQty, &p.ReservedQty,
		&p.IsActive, &p.CreatedAt, &p.UpdatedAt)
	p.AvailableQty = p.OnHandQty - p.ReservedQty
	return p, err
}

func canonicalID(id string) (string, error) {
	c, ok := validate.UUID(id)
	if !ok {
		return "", errProductNotFound // a malformed ID cannot match any product
	}
	return c, nil
}

func validateName(v apperr.Validation, name string) {
	if !validate.TextBetween(name, 1, 200) {
		v.Add("name", "must be 1-200 characters of valid text")
	}
}

func validatePrice(v apperr.Validation, price int64) {
	if price < 0 || price > maxPriceSatang {
		v.Add("price_satang", fmt.Sprintf("must be between 0 and %d", maxPriceSatang))
	}
}
