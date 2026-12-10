package tests

import (
	"context"
	"testing"

	"github.com/your-username/merchant-order-system/internal/inventory"
	"github.com/your-username/merchant-order-system/internal/orders"
	"github.com/your-username/merchant-order-system/internal/products"
)

func productsAdjustment(delta int) products.StockAdjustmentInput {
	return products.StockAdjustmentInput{Delta: delta, Reason: "test"}
}

func transition(t *testing.T, orderID string, a orders.Action) orders.Order {
	t.Helper()
	o, err := orderSvc.Transition(context.Background(), merchantID, orderID, a, "")
	if err != nil {
		t.Fatalf("%s: %v", a, err)
	}
	return o
}

func TestFullLifecycle_ConsumesStockAndEmitsEvents(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 10, 4500)
	o := mustCreateOrder(t, "happy", inventory.Line{ProductID: p.ID, Quantity: 2})

	if o.Status != orders.StatusCreated || o.SubtotalSatang != 9000 || len(o.Items) != 1 {
		t.Fatalf("created order = %+v", o)
	}
	if onHand, reserved := stock(t, p.ID); onHand != 10 || reserved != 2 {
		t.Fatalf("after create stock = %d/%d, want 10/2", onHand, reserved)
	}

	transition(t, o.ID, orders.ActionAccept)
	transition(t, o.ID, orders.ActionStartPreparation)
	if onHand, reserved := stock(t, p.ID); onHand != 8 || reserved != 0 {
		t.Fatalf("after start-preparation stock = %d/%d, want 8/0 (reservation consumed)", onHand, reserved)
	}
	transition(t, o.ID, orders.ActionMarkReady)
	final := transition(t, o.ID, orders.ActionComplete)

	if final.Status != orders.StatusCompleted || final.CompletedAt == nil || len(final.AllowedActions) != 0 {
		t.Errorf("final order = status %s completed_at %v actions %v", final.Status, final.CompletedAt, final.AllowedActions)
	}

	rows, err := pool.Query(context.Background(),
		"SELECT event_type FROM outbox_events WHERE aggregate_id = $1 ORDER BY sequence_no", o.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var e string
		_ = rows.Scan(&e)
		got = append(got, e)
	}
	want := []string{"order.created", "order.accepted", "order.preparation_started", "order.ready", "order.completed"}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("events = %v, want %v", got, want)
		}
	}
}

// Scenario 3 (roadmap 8.2): an invalid transition is rejected and changes nothing.
func TestInvalidTransition_LeavesOrderUnchanged(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 5, 100)
	o := mustCreateOrder(t, "invalid", inventory.Line{ProductID: p.ID, Quantity: 1})

	_, err := orderSvc.Transition(context.Background(), merchantID, o.ID, orders.ActionComplete, "")
	if errCode(err) != "INVALID_STATE_TRANSITION" {
		t.Fatalf("complete on CREATED: %v, want INVALID_STATE_TRANSITION", err)
	}
	after, err := orderSvc.Get(context.Background(), merchantID, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != orders.StatusCreated || !after.UpdatedAt.Equal(o.UpdatedAt) {
		t.Errorf("order changed: status %s", after.Status)
	}
	if n := count(t, "SELECT count(*) FROM outbox_events WHERE aggregate_id = $1", o.ID); n != 1 {
		t.Errorf("events = %d, want only order.created", n)
	}
}

// Scenario 4 (roadmap 8.2): cancelling releases stock; cancelling again does not release it twice.
func TestCancelAndReject_ReleaseReservation(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 10, 100)

	cancelled := mustCreateOrder(t, "c1", inventory.Line{ProductID: p.ID, Quantity: 3})
	rejected := mustCreateOrder(t, "r1", inventory.Line{ProductID: p.ID, Quantity: 4})
	if _, reserved := stock(t, p.ID); reserved != 7 {
		t.Fatalf("reserved = %d, want 7", reserved)
	}

	transition(t, cancelled.ID, orders.ActionAccept)
	o, err := orderSvc.Transition(context.Background(), merchantID, cancelled.ID, orders.ActionCancel, "out of gas")
	if err != nil || o.Status != orders.StatusCancelled || o.StatusReason != "out of gas" {
		t.Fatalf("cancel: %+v %v", o, err)
	}
	if _, err := orderSvc.Transition(context.Background(), merchantID, cancelled.ID, orders.ActionCancel, ""); errCode(err) != "INVALID_STATE_TRANSITION" {
		t.Fatalf("second cancel: %v", err)
	}
	transition(t, rejected.ID, orders.ActionReject)

	if onHand, reserved := stock(t, p.ID); onHand != 10 || reserved != 0 {
		t.Errorf("stock = %d/%d, want 10/0", onHand, reserved)
	}
}

func TestCannotCancelOncePreparing(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 10, 100)
	o := mustCreateOrder(t, "prep", inventory.Line{ProductID: p.ID, Quantity: 1})
	transition(t, o.ID, orders.ActionAccept)
	transition(t, o.ID, orders.ActionStartPreparation)

	if _, err := orderSvc.Transition(context.Background(), merchantID, o.ID, orders.ActionCancel, ""); errCode(err) != "INVALID_STATE_TRANSITION" {
		t.Fatalf("cancel while preparing: %v", err)
	}
	if onHand, reserved := stock(t, p.ID); onHand != 9 || reserved != 0 {
		t.Errorf("stock = %d/%d, want 9/0", onHand, reserved)
	}
}

// Atomicity: if any line fails, nothing from the order is kept.
func TestCreateOrder_PartialFailureRollsBackEverything(t *testing.T) {
	resetDB(t)
	inStock := createProduct(t, 10, 100)
	soldOut := createProduct(t, 0, 100)

	_, _, err := orderSvc.Create(context.Background(), orderInput("partial",
		inventory.Line{ProductID: inStock.ID, Quantity: 2},
		inventory.Line{ProductID: soldOut.ID, Quantity: 1}))
	if errCode(err) != "INSUFFICIENT_INVENTORY" {
		t.Fatalf("err = %v, want INSUFFICIENT_INVENTORY", err)
	}
	if _, reserved := stock(t, inStock.ID); reserved != 0 {
		t.Errorf("in-stock product reserved = %d, want 0 (rolled back)", reserved)
	}
	for _, table := range []string{"orders", "order_items", "outbox_events"} {
		if n := count(t, "SELECT count(*) FROM "+table); n != 0 {
			t.Errorf("%s rows = %d, want 0", table, n)
		}
	}
}

func TestIdempotency_SameKeyDifferentPayloadIsRejected(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 10, 100)
	mustCreateOrder(t, "k", inventory.Line{ProductID: p.ID, Quantity: 1})

	_, _, err := orderSvc.Create(context.Background(), orderInput("k", inventory.Line{ProductID: p.ID, Quantity: 5}))
	if errCode(err) != "IDEMPOTENCY_KEY_REUSED" {
		t.Fatalf("err = %v, want IDEMPOTENCY_KEY_REUSED", err)
	}
	if _, reserved := stock(t, p.ID); reserved != 1 {
		t.Errorf("reserved = %d, want 1", reserved)
	}
}

// A failed attempt stores nothing, so retrying the same key later can succeed.
func TestIdempotency_FailedAttemptCanBeRetried(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 0, 100)
	in := orderInput("retry-me", inventory.Line{ProductID: p.ID, Quantity: 1})

	if _, _, err := orderSvc.Create(context.Background(), in); errCode(err) != "INSUFFICIENT_INVENTORY" {
		t.Fatalf("first attempt: %v", err)
	}
	if _, err := productSvc.AdjustStock(context.Background(), merchantID, p.ID, productsAdjustment(5)); err != nil {
		t.Fatal(err)
	}
	o, replayed, err := orderSvc.Create(context.Background(), in)
	if err != nil || replayed || o.Status != orders.StatusCreated {
		t.Fatalf("retry: order %+v replayed %v err %v", o, replayed, err)
	}
}

func TestOrderItemsKeepPriceSnapshot(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 10, 100)
	o := mustCreateOrder(t, "snap", inventory.Line{ProductID: p.ID, Quantity: 1})

	newName, newPrice := "Renamed", int64(999)
	if _, err := productSvc.Update(context.Background(), merchantID, p.ID,
		products.UpdateInput{Name: &newName, PriceSatang: &newPrice}); err != nil {
		t.Fatal(err)
	}
	after, err := orderSvc.Get(context.Background(), merchantID, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	if it := after.Items[0]; it.ProductName != p.Name || it.UnitPriceSatang != 100 || after.SubtotalSatang != 100 {
		t.Errorf("snapshot changed: %+v subtotal %d", it, after.SubtotalSatang)
	}
}

func TestInactiveProductCannotBeOrdered(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 10, 100)
	inactive := false
	if _, err := productSvc.Update(context.Background(), merchantID, p.ID, products.UpdateInput{IsActive: &inactive}); err != nil {
		t.Fatal(err)
	}
	_, _, err := orderSvc.Create(context.Background(), orderInput("inactive", inventory.Line{ProductID: p.ID, Quantity: 1}))
	if errCode(err) != "PRODUCT_UNAVAILABLE" {
		t.Fatalf("err = %v, want PRODUCT_UNAVAILABLE", err)
	}
}

func TestStockAdjustment_CannotGoBelowReserved(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 5, 100)
	mustCreateOrder(t, "hold", inventory.Line{ProductID: p.ID, Quantity: 4})

	if _, err := productSvc.AdjustStock(context.Background(), merchantID, p.ID, productsAdjustment(-2)); errCode(err) != "STOCK_BELOW_RESERVED" {
		t.Fatalf("err = %v, want STOCK_BELOW_RESERVED", err)
	}
	got, err := productSvc.AdjustStock(context.Background(), merchantID, p.ID, productsAdjustment(-1))
	if err != nil || got.OnHandQty != 4 || got.AvailableQty != 0 {
		t.Fatalf("adjust -1: %+v %v", got, err)
	}
}
