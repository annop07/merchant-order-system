// Package server wires modules into an HTTP router. It is shared by
// cmd/api and the API tests so both exercise exactly the same routes.
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/your-username/merchant-order-system/internal/auth"
	"github.com/your-username/merchant-order-system/internal/orders"
	"github.com/your-username/merchant-order-system/internal/outbox"
	"github.com/your-username/merchant-order-system/internal/platform/apperr"
	"github.com/your-username/merchant-order-system/internal/platform/httpx"
	"github.com/your-username/merchant-order-system/internal/products"
)

// New builds the application router.
func New(pool *pgxpool.Pool, log *slog.Logger) http.Handler {
	productHandler := products.NewHandler(products.NewService(pool))
	orderHandler := orders.NewHandler(orders.NewService(pool))

	r := chi.NewRouter()
	r.Use(requestID)
	// RealIP trusts True-Client-IP / X-Real-IP / X-Forwarded-For. That is only safe
	// because every client reaches the API through nginx, which overwrites those
	// headers with the address it saw (frontend/nginx.conf.template); in production
	// the API port is not published (docker-compose.prod.yml). Anything keyed by
	// client IP (e.g. a future rate limiter) depends on this.
	r.Use(middleware.RealIP)
	r.Use(requestLogger(log))
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(15 * time.Second))

	r.Get("/health/live", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteData(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/health/ready", func(w http.ResponseWriter, r *http.Request) {
		if err := pool.Ping(r.Context()); err != nil {
			log.ErrorContext(r.Context(), "readiness check failed", "err", err)
			httpx.WriteJSON(w, http.StatusServiceUnavailable, httpx.ErrorBody{Error: httpx.ErrorPayload{
				Code: "NOT_READY", Message: "Database is not reachable.",
			}})
			return
		}
		httpx.WriteData(w, http.StatusOK, map[string]string{"status": "ready"})
	})

	r.Route("/api/v1", func(r chi.Router) {
		// Public: a customer places an order.
		r.Route("/orders", func(r chi.Router) {
			orderHandler.CustomerRoutes(r)

			r.Group(func(r chi.Router) {
				r.Use(auth.Middleware(pool))
				orderHandler.MerchantRoutes(r)
			})
		})

		// Lets the dashboard verify a token and learn which merchant it belongs to.
		r.With(auth.Middleware(pool)).Get("/merchant", func(w http.ResponseWriter, r *http.Request) {
			var m struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}
			err := pool.QueryRow(r.Context(), "SELECT id, name FROM merchants WHERE id = $1",
				auth.MerchantID(r.Context())).Scan(&m.ID, &m.Name)
			if err != nil {
				httpx.WriteError(w, r, err)
				return
			}
			httpx.WriteData(w, http.StatusOK, m)
		})

		r.Route("/outbox", func(r chi.Router) {
			r.Use(auth.Middleware(pool))
			outbox.NewAdmin(pool).Routes(r)
		})

		r.Route("/products", func(r chi.Router) {
			r.Use(auth.Middleware(pool))
			productHandler.Routes(r)
		})
	})

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, r, apperr.New(apperr.KindNotFound, "ROUTE_NOT_FOUND", "Route not found."))
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusMethodNotAllowed, httpx.ErrorBody{Error: httpx.ErrorPayload{
			Code: "METHOD_NOT_ALLOWED", Message: "Method not allowed.",
		}})
	})
	return r
}

// requestID gives every request a random ID (or keeps a well-formed one sent
// by the client/proxy in X-Request-Id), returns it in the response header and
// stores it where middleware.GetReqID finds it. chi's built-in version embeds
// the machine's hostname, which should not leak to clients.
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if !validRequestID(id) {
			b := make([]byte, 12)
			_, _ = rand.Read(b)
			id = hex.EncodeToString(b)
		}
		w.Header().Set("X-Request-Id", id)
		ctx := context.WithValue(r.Context(), middleware.RequestIDKey, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func validRequestID(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// requestLogger logs one structured line per request with its latency,
// so slow endpoints and errors can be traced by request ID.
func requestLogger(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			log.InfoContext(r.Context(), "http request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.Status(),
				"duration_ms", float64(time.Since(start).Microseconds())/1000,
				"request_id", middleware.GetReqID(r.Context()),
				"remote_ip", r.RemoteAddr,
			)
		})
	}
}
