package orders

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/your-username/merchant-order-system/internal/auth"
	"github.com/your-username/merchant-order-system/internal/platform/apperr"
	"github.com/your-username/merchant-order-system/internal/platform/httpx"
)

// Handler exposes order endpoints.
type Handler struct {
	svc *Service
}

// NewHandler creates a Handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// CustomerRoutes are public: a (simulated) customer places an order.
func (h *Handler) CustomerRoutes(r chi.Router) {
	r.Post("/", h.create)
}

// MerchantRoutes require merchant authentication.
func (h *Handler) MerchantRoutes(r chi.Router) {
	r.Get("/", h.list)
	r.Get("/stats", h.stats)
	r.Get("/{id}", h.get)
	for _, a := range []Action{ActionAccept, ActionReject, ActionStartPreparation, ActionMarkReady, ActionComplete, ActionCancel} {
		r.Post("/{id}/"+string(a), h.transition(a))
	}
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in CreateInput
	if err := httpx.DecodeJSON(w, r, &in, false); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	in.IdempotencyKey = r.Header.Get("Idempotency-Key")

	order, replayed, err := h.svc.Create(r.Context(), in)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotent-Replayed", "true")
		httpx.WriteData(w, http.StatusOK, order)
		return
	}
	httpx.WriteData(w, http.StatusCreated, order)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := ListParams{Status: Status(q.Get("status")), Cursor: q.Get("cursor")}
	switch q.Get("sort") {
	case "", "newest":
	case "oldest":
		p.Oldest = true
	default:
		httpx.WriteError(w, r, apperr.Validation{"sort": "must be newest or oldest"}.Err())
		return
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			httpx.WriteError(w, r, apperr.Validation{"limit": "must be an integer"}.Err())
			return
		}
		p.Limit = n
	}
	page, err := h.svc.List(r.Context(), auth.MerchantID(r.Context()), p)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, page)
}

func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	st, err := h.svc.Stats(r.Context(), auth.MerchantID(r.Context()))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteData(w, http.StatusOK, st)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	o, err := h.svc.Get(r.Context(), auth.MerchantID(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteData(w, http.StatusOK, o)
}

func (h *Handler) transition(action Action) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in TransitionInput
		if err := httpx.DecodeJSON(w, r, &in, true); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		o, err := h.svc.Transition(r.Context(), auth.MerchantID(r.Context()), chi.URLParam(r, "id"), action, in.Reason)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		httpx.WriteData(w, http.StatusOK, o)
	}
}
