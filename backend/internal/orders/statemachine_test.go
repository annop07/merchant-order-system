package orders

import (
	"testing"

	"github.com/your-username/merchant-order-system/internal/platform/apperr"
)

var allActions = []Action{
	ActionAccept, ActionReject, ActionStartPreparation, ActionMarkReady, ActionComplete, ActionCancel,
}

// TestNext_AllowedTransitions pins down every allowed transition and its side effects.
func TestNext_AllowedTransitions(t *testing.T) {
	tests := []struct {
		from      Status
		action    Action
		to        Status
		inventory InventoryEffect
	}{
		{StatusCreated, ActionAccept, StatusAccepted, InventoryNone},
		{StatusCreated, ActionReject, StatusRejected, InventoryRelease},
		{StatusCreated, ActionCancel, StatusCancelled, InventoryRelease},
		{StatusAccepted, ActionStartPreparation, StatusPreparing, InventoryConsume},
		{StatusAccepted, ActionCancel, StatusCancelled, InventoryRelease},
		{StatusPreparing, ActionMarkReady, StatusReady, InventoryNone},
		{StatusReady, ActionComplete, StatusCompleted, InventoryNone},
	}
	for _, tc := range tests {
		t.Run(string(tc.from)+"/"+string(tc.action), func(t *testing.T) {
			got, err := Next(tc.from, tc.action)
			if err != nil {
				t.Fatalf("Next(%s, %s) returned error: %v", tc.from, tc.action, err)
			}
			if got.To != tc.to || got.Inventory != tc.inventory {
				t.Errorf("Next(%s, %s) = (to %s, inventory %d), want (to %s, inventory %d)",
					tc.from, tc.action, got.To, got.Inventory, tc.to, tc.inventory)
			}
			if got.EventType == "" {
				t.Errorf("transition %s/%s has no event type", tc.from, tc.action)
			}
		})
	}
	if len(tests) != len(transitions) {
		t.Errorf("test covers %d transitions but the state machine defines %d", len(tests), len(transitions))
	}
}

// TestNext_EverythingElseIsRejected checks the full status x action matrix,
// so adding a transition by accident makes this test fail.
func TestNext_EverythingElseIsRejected(t *testing.T) {
	for _, from := range AllStatuses {
		for _, action := range allActions {
			if _, allowed := transitions[transitionKey{from, action}]; allowed {
				continue
			}
			_, err := Next(from, action)
			appErr, ok := apperr.As(err)
			if !ok || appErr.Code != "INVALID_STATE_TRANSITION" {
				t.Errorf("Next(%s, %s) error = %v, want INVALID_STATE_TRANSITION", from, action, err)
			}
		}
	}
}

func TestTerminalStatesHaveNoActions(t *testing.T) {
	for _, s := range AllStatuses {
		actions := AllowedActions(s)
		if s.IsTerminal() && len(actions) != 0 {
			t.Errorf("terminal status %s allows %v", s, actions)
		}
		if !s.IsTerminal() && len(actions) == 0 {
			t.Errorf("non-terminal status %s allows no actions (order would be stuck)", s)
		}
	}
}

// Business rule: once cooking has started the order can no longer be cancelled,
// because the stock has already been consumed.
func TestCannotCancelAfterPreparationStarted(t *testing.T) {
	for _, s := range []Status{StatusPreparing, StatusReady, StatusCompleted} {
		if _, err := Next(s, ActionCancel); err == nil {
			t.Errorf("cancel allowed from %s", s)
		}
	}
}
