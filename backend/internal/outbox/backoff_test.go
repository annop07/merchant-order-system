package outbox

import (
	"testing"
	"time"
)

func TestBackoff_GrowsExponentiallyWithinJitterBounds(t *testing.T) {
	base, max := time.Second, time.Minute
	for attempt, full := range map[int]time.Duration{
		1:  1 * time.Second,
		2:  2 * time.Second,
		3:  4 * time.Second,
		4:  8 * time.Second,
		6:  32 * time.Second,
		7:  time.Minute, // 64s capped to 60s
		30: time.Minute,
	} {
		lo := Backoff(attempt, base, max, 0)
		hi := Backoff(attempt, base, max, 0.999999)
		if lo != full/2 {
			t.Errorf("attempt %d: min delay = %v, want %v", attempt, lo, full/2)
		}
		if hi > full || hi < full*99/100 {
			t.Errorf("attempt %d: max delay = %v, want just under %v", attempt, hi, full)
		}
	}
}

func TestBackoff_JitterSpreadsRetries(t *testing.T) {
	seen := map[time.Duration]bool{}
	for _, r := range []float64{0, 0.25, 0.5, 0.75} {
		seen[Backoff(3, time.Second, time.Minute, r)] = true
	}
	if len(seen) != 4 {
		t.Errorf("different random inputs produced only %d distinct delays", len(seen))
	}
}

func TestBackoff_HugeAttemptDoesNotOverflow(t *testing.T) {
	if d := Backoff(10_000, time.Second, 5*time.Minute, 0.5); d <= 0 || d > 5*time.Minute {
		t.Fatalf("Backoff(10000) = %v", d)
	}
}
