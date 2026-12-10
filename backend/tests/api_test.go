package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/your-username/merchant-order-system/internal/server"
)

// apiClient is a tiny helper for calling the real router over HTTP.
type apiClient struct {
	t   *testing.T
	srv *httptest.Server
}

func newAPI(t *testing.T) *apiClient {
	srv := httptest.NewServer(server.New(pool, quietLog))
	t.Cleanup(srv.Close)
	return &apiClient{t: t, srv: srv}
}

type apiResponse struct {
	Status int
	Header http.Header
	Body   map[string]any
}

func (c *apiClient) do(method, path string, body any, headers map[string]string) apiResponse {
	c.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			c.t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, c.srv.URL+path, &buf)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := apiResponse{Status: resp.StatusCode, Header: resp.Header, Body: map[string]any{}}
	_ = json.NewDecoder(resp.Body).Decode(&out.Body)
	return out
}

var authHeader = map[string]string{"Authorization": "Bearer " + merchantToken}

func errorCodeOf(r apiResponse) string {
	e, _ := r.Body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func dataOf(r apiResponse) map[string]any {
	d, _ := r.Body["data"].(map[string]any)
	return d
}

func TestAPI_OrderFlowAndErrorContract(t *testing.T) {
	resetDB(t)
	api := newAPI(t)

	// Merchant endpoints require a token.
	if r := api.do("GET", "/api/v1/products", nil, nil); r.Status != 401 || errorCodeOf(r) != "UNAUTHORIZED" {
		t.Fatalf("no token: %d %v", r.Status, r.Body)
	}

	if r := api.do("GET", "/api/v1/merchant", nil, authHeader); r.Status != 200 || dataOf(r)["id"] != merchantID {
		t.Fatalf("merchant: %d %v", r.Status, r.Body)
	}

	r := api.do("POST", "/api/v1/products", map[string]any{
		"sku": "KAPRAO", "name": "Pad Kra Pao", "price_satang": 6500, "initial_stock": 3,
	}, authHeader)
	if r.Status != 201 {
		t.Fatalf("create product: %d %v", r.Status, r.Body)
	}
	productID := dataOf(r)["id"].(string)

	orderBody := map[string]any{
		"merchant_id":   merchantID,
		"customer_name": "Nok",
		"items":         []map[string]any{{"product_id": productID, "quantity": 2}},
	}

	// Idempotency-Key is mandatory.
	if r := api.do("POST", "/api/v1/orders", orderBody, nil); r.Status != 400 || errorCodeOf(r) != "IDEMPOTENCY_KEY_REQUIRED" {
		t.Fatalf("missing key: %d %v", r.Status, r.Body)
	}

	key := map[string]string{"Idempotency-Key": "api-test-1"}
	first := api.do("POST", "/api/v1/orders", orderBody, key)
	if first.Status != 201 {
		t.Fatalf("create order: %d %v", first.Status, first.Body)
	}
	orderID := dataOf(first)["id"].(string)

	replay := api.do("POST", "/api/v1/orders", orderBody, key)
	if replay.Status != 200 || replay.Header.Get("Idempotent-Replayed") != "true" || dataOf(replay)["id"] != orderID {
		t.Fatalf("replay: %d %v", replay.Status, replay.Body)
	}

	// Asking for 2 more when only 1 is left -> 409.
	r = api.do("POST", "/api/v1/orders", orderBody, map[string]string{"Idempotency-Key": "api-test-2"})
	if r.Status != 409 || errorCodeOf(r) != "INSUFFICIENT_INVENTORY" {
		t.Fatalf("oversell: %d %v", r.Status, r.Body)
	}

	// Invalid transition -> 409 with a request ID for tracing.
	r = api.do("POST", "/api/v1/orders/"+orderID+"/complete", nil, authHeader)
	if r.Status != 409 || errorCodeOf(r) != "INVALID_STATE_TRANSITION" {
		t.Fatalf("invalid transition: %d %v", r.Status, r.Body)
	}
	if r.Body["error"].(map[string]any)["request_id"] == "" {
		t.Error("error response has no request_id")
	}

	r = api.do("POST", "/api/v1/orders/"+orderID+"/accept", nil, authHeader)
	if r.Status != 200 || dataOf(r)["status"] != "ACCEPTED" {
		t.Fatalf("accept: %d %v", r.Status, r.Body)
	}

	// Validation errors list each bad field.
	r = api.do("POST", "/api/v1/orders", map[string]any{"merchant_id": "x", "items": []any{}},
		map[string]string{"Idempotency-Key": "bad"})
	details, _ := r.Body["error"].(map[string]any)["details"].(map[string]any)
	if r.Status != 400 || details["merchant_id"] == nil || details["items"] == nil || details["customer_name"] == nil {
		t.Fatalf("validation: %d %v", r.Status, r.Body)
	}

	// Unknown JSON fields are rejected rather than silently ignored.
	r = api.do("POST", "/api/v1/products", map[string]any{"sku": "X", "name": "X", "price": 1}, authHeader)
	if r.Status != 400 || errorCodeOf(r) != "INVALID_JSON" {
		t.Fatalf("unknown field: %d %v", r.Status, r.Body)
	}

	if r := api.do("GET", "/api/v1/orders/not-a-uuid", nil, authHeader); r.Status != 404 {
		t.Fatalf("malformed id: %d %v", r.Status, r.Body)
	}

	// Regressions from code review: unstorable text is a 400, not a 500;
	// other UUID spellings work; Thai names are measured in characters.
	r = api.do("POST", "/api/v1/orders", map[string]any{
		"merchant_id": merchantID, "customer_name": "Nok\u0000",
		"items": []map[string]any{{"product_id": productID, "quantity": 1}},
	}, map[string]string{"Idempotency-Key": "nul"})
	if r.Status != 400 || errorCodeOf(r) != "VALIDATION_FAILED" {
		t.Fatalf("NUL in name: %d %v", r.Status, r.Body)
	}
	if r := api.do("GET", "/api/v1/orders/urn:uuid:"+orderID, nil, authHeader); r.Status != 200 {
		t.Fatalf("urn:uuid order id: %d %v", r.Status, r.Body)
	}
	thaiName := strings.Repeat("ก", 150) // 150 characters, 450 bytes
	r = api.do("POST", "/api/v1/products", map[string]any{"sku": "THAI-LONG", "name": thaiName, "price_satang": 100}, authHeader)
	if r.Status != 201 {
		t.Fatalf("150-character Thai name: %d %v", r.Status, r.Body)
	}
	if r := api.do("GET", "/api/v1/orders?sort=sideways", nil, authHeader); r.Status != 400 {
		t.Fatalf("bad sort: %d", r.Status)
	}
}

func TestAPI_OrderHistoryPagination(t *testing.T) {
	resetDB(t)
	api := newAPI(t)
	p := createProduct(t, 100, 100)

	const total = 5
	for i := range total {
		r := api.do("POST", "/api/v1/orders", map[string]any{
			"merchant_id": merchantID, "customer_name": "C",
			"items": []map[string]any{{"product_id": p.ID, "quantity": 1}},
		}, map[string]string{"Idempotency-Key": fmt.Sprintf("page-%d", i)})
		if r.Status != 201 {
			t.Fatalf("create: %d %v", r.Status, r.Body)
		}
	}

	seen := map[string]bool{}
	cursor, pages := "", 0
	for {
		path := "/api/v1/orders?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		r := api.do("GET", path, nil, authHeader)
		if r.Status != 200 {
			t.Fatalf("list: %d %v", r.Status, r.Body)
		}
		pages++
		for _, o := range r.Body["data"].([]any) {
			id := o.(map[string]any)["id"].(string)
			if seen[id] {
				t.Fatalf("order %s returned twice", id)
			}
			seen[id] = true
		}
		next, _ := r.Body["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != total || pages != 3 {
		t.Errorf("saw %d orders in %d pages, want %d in 3", len(seen), pages, total)
	}

	// Oldest first (the kitchen board): ascending order numbers across pages.
	var numbers []float64
	cursor = ""
	for {
		path := "/api/v1/orders?limit=2&sort=oldest"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		r := api.do("GET", path, nil, authHeader)
		for _, o := range r.Body["data"].([]any) {
			numbers = append(numbers, o.(map[string]any)["order_number"].(float64))
		}
		next, _ := r.Body["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = next
	}
	if len(numbers) != total {
		t.Fatalf("oldest-first returned %d orders, want %d", len(numbers), total)
	}
	for i := 1; i < len(numbers); i++ {
		if numbers[i] <= numbers[i-1] {
			t.Fatalf("oldest-first not ascending: %v", numbers)
		}
	}

	r := api.do("GET", "/api/v1/orders/stats", nil, authHeader)
	counts := dataOf(r)["count_by_status"].(map[string]any)
	if r.Status != 200 || counts["CREATED"].(float64) != total {
		t.Fatalf("stats: %d %v", r.Status, r.Body)
	}
}
