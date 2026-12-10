package orders

import (
	"fmt"
	"sort"

	"github.com/your-username/merchant-order-system/internal/events"
	"github.com/your-username/merchant-order-system/internal/platform/apperr"
)

// Status is the lifecycle state of an order.
type Status string

const (
	StatusCreated   Status = "CREATED"
	StatusAccepted  Status = "ACCEPTED"
	StatusPreparing Status = "PREPARING"
	StatusReady     Status = "READY"
	StatusCompleted Status = "COMPLETED"
	StatusRejected  Status = "REJECTED"
	StatusCancelled Status = "CANCELLED"
)

// AllStatuses lists every status, in lifecycle order.
var AllStatuses = []Status{
	StatusCreated, StatusAccepted, StatusPreparing, StatusReady,
	StatusCompleted, StatusRejected, StatusCancelled,
}

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	for _, known := range AllStatuses {
		if s == known {
			return true
		}
	}
	return false
}

// IsTerminal reports whether no further transition is possible from s.
func (s Status) IsTerminal() bool {
	return s == StatusCompleted || s == StatusRejected || s == StatusCancelled
}

// Action is something a merchant (or customer) asks to do to an order.
// Clients request actions, never target statuses, so they cannot jump the lifecycle.
type Action string

const (
	ActionAccept           Action = "accept"
	ActionReject           Action = "reject"
	ActionStartPreparation Action = "start-preparation"
	ActionMarkReady        Action = "mark-ready"
	ActionComplete         Action = "complete"
	ActionCancel           Action = "cancel"
)

// InventoryEffect is what a transition does to the order's stock reservation.
type InventoryEffect int

const (
	InventoryNone    InventoryEffect = iota
	InventoryRelease                 // give reserved stock back (reject / cancel)
	InventoryConsume                 // reserved stock is used up (cooking starts)
)

// Transition is the result of applying an action in a given status.
type Transition struct {
	From      Status
	Action    Action
	To        Status
	Inventory InventoryEffect
	EventType string
}

type transitionKey struct {
	from   Status
	action Action
}

// transitions is the complete state machine. Anything not listed is rejected.
// Business rules are documented in docs/requirements.md (section "Business rules").
var transitions = map[transitionKey]Transition{}

func init() {
	for _, t := range []Transition{
		{StatusCreated, ActionAccept, StatusAccepted, InventoryNone, events.OrderAccepted},
		{StatusCreated, ActionReject, StatusRejected, InventoryRelease, events.OrderRejected},
		{StatusCreated, ActionCancel, StatusCancelled, InventoryRelease, events.OrderCancelled},
		{StatusAccepted, ActionStartPreparation, StatusPreparing, InventoryConsume, events.OrderPreparationStarted},
		{StatusAccepted, ActionCancel, StatusCancelled, InventoryRelease, events.OrderCancelled},
		{StatusPreparing, ActionMarkReady, StatusReady, InventoryNone, events.OrderReady},
		{StatusReady, ActionComplete, StatusCompleted, InventoryNone, events.OrderCompleted},
	} {
		transitions[transitionKey{t.From, t.Action}] = t
	}
}

// Next returns the transition for applying action in status from, or an
// INVALID_STATE_TRANSITION error. It is a pure function: easy to unit test.
func Next(from Status, action Action) (Transition, error) {
	t, ok := transitions[transitionKey{from, action}]
	if !ok {
		return Transition{}, apperr.New(apperr.KindConflict, "INVALID_STATE_TRANSITION",
			fmt.Sprintf("Cannot %s an order with status %s.", action, from)).
			WithDetails(map[string]string{"status": string(from), "action": string(action)})
	}
	return t, nil
}

// AllowedActions lists the actions possible from s. The dashboard uses this
// (via the API) to decide which buttons to show; the backend still validates.
func AllowedActions(s Status) []Action {
	actions := []Action{}
	for k := range transitions {
		if k.from == s {
			actions = append(actions, k.action)
		}
	}
	sort.Slice(actions, func(i, j int) bool { return actions[i] < actions[j] })
	return actions
}
