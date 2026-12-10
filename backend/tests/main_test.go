// Package tests contains integration, concurrency and API tests that run
// against a real PostgreSQL started with Testcontainers (Docker required).
//
// Run with: go test ./tests/... -race -count=1
package tests

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/your-username/merchant-order-system/internal/auth"
	"github.com/your-username/merchant-order-system/internal/inventory"
	"github.com/your-username/merchant-order-system/internal/orders"
	"github.com/your-username/merchant-order-system/internal/platform/database"
	"github.com/your-username/merchant-order-system/internal/products"
	"github.com/your-username/merchant-order-system/migrations"
)

const (
	merchantID    = "00000000-0000-0000-0000-0000000000aa"
	merchantToken = "test-merchant-token"
)

var (
	pool       *pgxpool.Pool
	orderSvc   *orders.Service
	productSvc *products.Service
	quietLog   = slog.New(slog.NewTextHandler(io.Discard, nil))
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()

	ctr, err := postgres.Run(ctx, "postgres:17-alpine",
		postgres.WithDatabase("orders_test"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		log.Printf("start postgres container (is Docker running?): %v", err)
		return 1
	}
	defer func() { _ = testcontainers.TerminateContainer(ctr) }()

	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		log.Print(err)
		return 1
	}
	// Enough connections for the concurrency tests to really run in parallel
	// (Postgres' default max_connections is 100).
	pool, err = database.Connect(ctx, dsn+"&pool_max_conns=40")
	if err != nil {
		log.Print(err)
		return 1
	}
	defer pool.Close()

	if err := database.Migrate(ctx, pool, migrations.FS, quietLog); err != nil {
		log.Print(err)
		return 1
	}
	if err := auth.EnsureMerchant(ctx, pool, merchantID, "Test Kitchen", merchantToken); err != nil {
		log.Print(err)
		return 1
	}

	orderSvc = orders.NewService(pool)
	productSvc = products.NewService(pool)
	return m.Run()
}

// resetDB empties all business tables so each test starts from a known state.
func resetDB(t *testing.T) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `
		TRUNCATE outbox_events, order_items, orders, inventory_adjustments, products RESTART IDENTITY CASCADE`)
	if err != nil {
		t.Fatalf("reset db: %v", err)
	}
}

var skuCounter int

func createProduct(t *testing.T, stock int, priceSatang int64) products.Product {
	t.Helper()
	skuCounter++
	p, err := productSvc.Create(context.Background(), merchantID, products.CreateInput{
		SKU:          fmt.Sprintf("SKU-%d", skuCounter),
		Name:         fmt.Sprintf("Product %d", skuCounter),
		PriceSatang:  priceSatang,
		InitialStock: stock,
	})
	if err != nil {
		t.Fatalf("create product: %v", err)
	}
	return p
}

func orderInput(key string, lines ...inventory.Line) orders.CreateInput {
	in := orders.CreateInput{MerchantID: merchantID, CustomerName: "Test Customer", IdempotencyKey: key}
	for _, l := range lines {
		in.Items = append(in.Items, orders.ItemInput{ProductID: l.ProductID, Quantity: l.Quantity})
	}
	return in
}

func mustCreateOrder(t *testing.T, key string, lines ...inventory.Line) orders.Order {
	t.Helper()
	o, _, err := orderSvc.Create(context.Background(), orderInput(key, lines...))
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	return o
}

// stock returns (on_hand_qty, reserved_qty) straight from the database.
func stock(t *testing.T, productID string) (onHand, reserved int) {
	t.Helper()
	err := pool.QueryRow(context.Background(),
		"SELECT on_hand_qty, reserved_qty FROM products WHERE id = $1", productID,
	).Scan(&onHand, &reserved)
	if err != nil {
		t.Fatalf("read stock: %v", err)
	}
	return onHand, reserved
}

func count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", sql, err)
	}
	return n
}
