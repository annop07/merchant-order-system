package orders

import (
	"bytes"
	"testing"

	"github.com/your-username/merchant-order-system/internal/platform/apperr"
)

const (
	merchantA = "00000000-0000-0000-0000-000000000001"
	productA  = "11111111-1111-1111-1111-111111111111"
	productB  = "22222222-2222-2222-2222-222222222222"
)

func validInput() CreateInput {
	return CreateInput{
		MerchantID:     merchantA,
		CustomerName:   "Somchai",
		IdempotencyKey: "key-1",
		Items:          []ItemInput{{ProductID: productA, Quantity: 1}},
	}
}

func TestValidateCreate(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(*CreateInput)
		wantCode string
	}{
		{"valid", func(*CreateInput) {}, ""},
		{"missing idempotency key", func(in *CreateInput) { in.IdempotencyKey = "  " }, "IDEMPOTENCY_KEY_REQUIRED"},
		{"bad merchant id", func(in *CreateInput) { in.MerchantID = "nope" }, "VALIDATION_FAILED"},
		{"empty customer name", func(in *CreateInput) { in.CustomerName = "" }, "VALIDATION_FAILED"},
		{"no items", func(in *CreateInput) { in.Items = nil }, "VALIDATION_FAILED"},
		{"zero quantity", func(in *CreateInput) { in.Items[0].Quantity = 0 }, "VALIDATION_FAILED"},
		{"negative quantity", func(in *CreateInput) { in.Items[0].Quantity = -5 }, "VALIDATION_FAILED"},
		{"bad product id", func(in *CreateInput) { in.Items[0].ProductID = "x" }, "VALIDATION_FAILED"},
		{"merged quantity over limit", func(in *CreateInput) {
			in.Items = []ItemInput{{productA, 60}, {productA, 60}}
		}, "VALIDATION_FAILED"},
		{"thai name counts characters not bytes", func(in *CreateInput) {
			in.CustomerName = "สมชาย ใจดี" // 10 characters, 28 bytes
		}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := validInput()
			tc.mutate(&in)
			_, err := validateCreate(&in)
			if tc.wantCode == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			appErr, ok := apperr.As(err)
			if !ok || appErr.Code != tc.wantCode {
				t.Fatalf("error = %v, want code %s", err, tc.wantCode)
			}
		})
	}
}

func TestRequestHash_IgnoresItemOrderAndSplitting(t *testing.T) {
	hashOf := func(items []ItemInput) []byte {
		in := validInput()
		in.Items = items
		lines, err := validateCreate(&in)
		if err != nil {
			t.Fatal(err)
		}
		return requestHash(in, lines)
	}

	base := hashOf([]ItemInput{{productA, 2}, {productB, 1}})
	reordered := hashOf([]ItemInput{{productB, 1}, {productA, 2}})
	split := hashOf([]ItemInput{{productA, 1}, {productB, 1}, {productA, 1}})
	different := hashOf([]ItemInput{{productA, 3}, {productB, 1}})

	if !bytes.Equal(base, reordered) {
		t.Error("item order changed the hash")
	}
	if !bytes.Equal(base, split) {
		t.Error("splitting a line changed the hash")
	}
	if bytes.Equal(base, different) {
		t.Error("different quantity produced the same hash")
	}
}
