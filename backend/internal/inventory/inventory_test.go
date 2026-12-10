package inventory

import (
	"reflect"
	"testing"
)

func TestNormalize_MergesAndSortsByProductID(t *testing.T) {
	got := Normalize([]Line{
		{ProductID: "c", Quantity: 1},
		{ProductID: "a", Quantity: 2},
		{ProductID: "c", Quantity: 3},
		{ProductID: "b", Quantity: 1},
	})
	want := []Line{
		{ProductID: "a", Quantity: 2},
		{ProductID: "b", Quantity: 1},
		{ProductID: "c", Quantity: 4},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize() = %v, want %v", got, want)
	}
}
