package tests

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/your-username/merchant-order-system/internal/inventory"
	"github.com/your-username/merchant-order-system/internal/orders"
	"github.com/your-username/merchant-order-system/internal/platform/apperr"
)

// runConcurrently starts n goroutines that all begin at the same moment
// (released by closing a channel) to maximise contention.
func runConcurrently(n int, fn func(i int)) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn(i)
		}()
	}
	close(start)
	wg.Wait()
}

func errCode(err error) string {
	if e, ok := apperr.As(err); ok {
		return e.Code
	}
	if err != nil {
		return "UNEXPECTED: " + err.Error()
	}
	return "OK"
}

// Scenario 1 (roadmap 8.2): 100 concurrent orders for a product with 20 units.
func TestConcurrentOrders_NeverOversell(t *testing.T) {
	resetDB(t)
	const stockQty, buyers = 20, 100
	p := createProduct(t, stockQty, 5000)

	var mu sync.Mutex
	results := map[string]int{}
	runConcurrently(buyers, func(i int) {
		_, _, err := orderSvc.Create(context.Background(),
			orderInput(fmt.Sprintf("buyer-%d", i), inventory.Line{ProductID: p.ID, Quantity: 1}))
		mu.Lock()
		results[errCode(err)]++
		mu.Unlock()
	})

	if results["OK"] != stockQty || results["INSUFFICIENT_INVENTORY"] != buyers-stockQty || len(results) != 2 {
		t.Fatalf("results = %v, want %d OK and %d INSUFFICIENT_INVENTORY", results, stockQty, buyers-stockQty)
	}
	onHand, reserved := stock(t, p.ID)
	if onHand != stockQty || reserved != stockQty {
		t.Errorf("stock = on_hand %d reserved %d, want %d/%d", onHand, reserved, stockQty, stockQty)
	}
	if n := count(t, "SELECT count(*) FROM orders"); n != stockQty {
		t.Errorf("orders = %d, want %d", n, stockQty)
	}
	if n := count(t, "SELECT count(*) FROM outbox_events WHERE event_type = 'order.created'"); n != stockQty {
		t.Errorf("order.created events = %d, want %d (one per committed order)", n, stockQty)
	}
}

// Scenario 2 (roadmap 8.2): the same request sent 10 times at once with one Idempotency-Key.
func TestIdempotency_ConcurrentDuplicatesCreateOneOrder(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 10, 5000)
	in := orderInput("same-key", inventory.Line{ProductID: p.ID, Quantity: 2})

	var mu sync.Mutex
	ids := map[string]int{}
	fresh, replays := 0, 0
	runConcurrently(10, func(int) {
		o, replayed, err := orderSvc.Create(context.Background(), in)
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			t.Errorf("create: %v", err)
			return
		}
		ids[o.ID]++
		if replayed {
			replays++
		} else {
			fresh++
		}
	})

	if len(ids) != 1 || fresh != 1 || replays != 9 {
		t.Fatalf("got %d distinct orders, %d fresh, %d replays; want 1, 1, 9", len(ids), fresh, replays)
	}
	if _, reserved := stock(t, p.ID); reserved != 2 {
		t.Errorf("reserved = %d, want 2 (reserved exactly once)", reserved)
	}
	if n := count(t, "SELECT count(*) FROM outbox_events"); n != 1 {
		t.Errorf("outbox events = %d, want 1", n)
	}
}

// Scenario 5-adjacent: concurrent cancellations must release stock exactly once.
func TestCancel_ConcurrentCancelsReleaseStockOnce(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 10, 5000)
	o := mustCreateOrder(t, "to-cancel", inventory.Line{ProductID: p.ID, Quantity: 3})

	var mu sync.Mutex
	results := map[string]int{}
	runConcurrently(10, func(int) {
		_, err := orderSvc.Transition(context.Background(), merchantID, o.ID, orders.ActionCancel, "customer changed mind")
		mu.Lock()
		results[errCode(err)]++
		mu.Unlock()
	})

	if results["OK"] != 1 || results["INVALID_STATE_TRANSITION"] != 9 {
		t.Fatalf("results = %v, want 1 OK and 9 INVALID_STATE_TRANSITION", results)
	}
	if onHand, reserved := stock(t, p.ID); onHand != 10 || reserved != 0 {
		t.Errorf("stock = %d/%d, want on_hand 10 reserved 0", onHand, reserved)
	}
	if n := count(t, "SELECT count(*) FROM outbox_events WHERE event_type = 'order.cancelled'"); n != 1 {
		t.Errorf("order.cancelled events = %d, want 1", n)
	}
}

// Multi-item orders that list the same products in opposite order must not
// deadlock, because rows are always locked in product-ID order.
func TestConcurrentMultiItemOrders_NoDeadlock(t *testing.T) {
	resetDB(t)
	a := createProduct(t, 1000, 100)
	b := createProduct(t, 1000, 100)
	const n = 60

	var mu sync.Mutex
	results := map[string]int{}
	runConcurrently(n, func(i int) {
		lines := []inventory.Line{{ProductID: a.ID, Quantity: 1}, {ProductID: b.ID, Quantity: 1}}
		if i%2 == 1 {
			lines[0], lines[1] = lines[1], lines[0]
		}
		_, _, err := orderSvc.Create(context.Background(), orderInput(fmt.Sprintf("multi-%d", i), lines...))
		mu.Lock()
		results[errCode(err)]++
		mu.Unlock()
	})

	if results["OK"] != n {
		t.Fatalf("results = %v, want all %d OK (a deadlock would surface as an unexpected error)", results, n)
	}
	for _, p := range []string{a.ID, b.ID} {
		if _, reserved := stock(t, p); reserved != n {
			t.Errorf("product %s reserved = %d, want %d", p, reserved, n)
		}
	}
}

// Stock adjustments racing with orders must never push stock below reservations.
func TestConcurrentAdjustmentsAndOrders_KeepInvariant(t *testing.T) {
	resetDB(t)
	p := createProduct(t, 50, 100)

	runConcurrently(80, func(i int) {
		ctx := context.Background()
		if i%2 == 0 {
			_, _, _ = orderSvc.Create(ctx, orderInput(fmt.Sprintf("mix-%d", i), inventory.Line{ProductID: p.ID, Quantity: 1}))
		} else {
			_, _ = productSvc.AdjustStock(ctx, merchantID, p.ID, productsAdjustment(-1))
		}
	})

	onHand, reserved := stock(t, p.ID)
	if onHand < 0 || reserved < 0 || reserved > onHand {
		t.Fatalf("invariant broken: on_hand %d reserved %d", onHand, reserved)
	}
	orderCount := count(t, "SELECT count(*) FROM orders")
	if reserved != orderCount {
		t.Errorf("reserved %d != number of open orders %d", reserved, orderCount)
	}
	adjustments := count(t, "SELECT count(*) FROM inventory_adjustments WHERE delta = -1")
	if onHand != 50-adjustments {
		t.Errorf("on_hand %d != 50 - %d successful adjustments", onHand, adjustments)
	}
}

// Regression for a deadlock found in review: lock order came from sorting the
// raw ID strings, and "{uuid}" sorts after every hex digit. Half of these
// orders list [A, "{B}"] and half [B, A]; without canonical IDs the two halves
// lock the two rows in opposite orders and Postgres aborts one with a deadlock.
func TestConcurrentOrders_MixedUUIDSpellings_NoDeadlock(t *testing.T) {
	resetDB(t)
	a := createProduct(t, 1000, 100)
	b := createProduct(t, 1000, 100)
	if a.ID < b.ID { // make B the lower ID so canonical order is B, A
		a, b = b, a
	}
	const n = 60

	var mu sync.Mutex
	results := map[string]int{}
	runConcurrently(n, func(i int) {
		lines := []inventory.Line{{ProductID: a.ID, Quantity: 1}, {ProductID: "{" + b.ID + "}", Quantity: 1}}
		if i%2 == 1 {
			lines = []inventory.Line{{ProductID: b.ID, Quantity: 1}, {ProductID: a.ID, Quantity: 1}}
		}
		_, _, err := orderSvc.Create(context.Background(), orderInput(fmt.Sprintf("spell-%d", i), lines...))
		mu.Lock()
		results[errCode(err)]++
		mu.Unlock()
	})
	if results["OK"] != n {
		t.Fatalf("results = %v, want all %d OK", results, n)
	}
}
