// Package auth authenticates merchants with bearer API tokens.
//
// This is a deliberately simple first version (see docs/decisions/ADR-007):
// each merchant has one API token, stored only as a SHA-256 hash. A login flow
// with user accounts and short-lived JWTs can replace it later without
// changing the handlers, because they only read MerchantID(ctx).
package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/your-username/merchant-order-system/internal/platform/apperr"
	"github.com/your-username/merchant-order-system/internal/platform/httpx"
)

type ctxKey struct{}

// HashToken returns the SHA-256 hash stored in merchants.api_token_hash.
// A fast hash is fine here because tokens are long random strings, not
// human-chosen passwords (which would need bcrypt/argon2).
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// Middleware rejects requests without a valid "Authorization: Bearer <token>"
// header and stores the authenticated merchant ID in the request context.
func Middleware(pool *pgxpool.Pool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || strings.TrimSpace(token) == "" {
				httpx.WriteError(w, r, apperr.New(apperr.KindUnauthorized, "UNAUTHORIZED", "Missing bearer token."))
				return
			}

			var merchantID string
			err := pool.QueryRow(r.Context(),
				"SELECT id FROM merchants WHERE api_token_hash = $1", HashToken(token),
			).Scan(&merchantID)
			if errors.Is(err, pgx.ErrNoRows) {
				httpx.WriteError(w, r, apperr.New(apperr.KindUnauthorized, "UNAUTHORIZED", "Invalid bearer token."))
				return
			}
			if err != nil {
				httpx.WriteError(w, r, err)
				return
			}

			ctx := context.WithValue(r.Context(), ctxKey{}, merchantID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// MerchantID returns the authenticated merchant. It panics if called on a
// route that is not behind Middleware, which is a programming error.
func MerchantID(ctx context.Context) string {
	id, ok := ctx.Value(ctxKey{}).(string)
	if !ok {
		panic("auth.MerchantID called on an unauthenticated route")
	}
	return id
}

// WithMerchantID is used by tests to build an authenticated context.
func WithMerchantID(ctx context.Context, merchantID string) context.Context {
	return context.WithValue(ctx, ctxKey{}, merchantID)
}

// EnsureMerchant creates or updates a merchant with a known ID and token.
// It is used for the development seed and in tests.
func EnsureMerchant(ctx context.Context, pool *pgxpool.Pool, id, name, token string) error {
	_, err := pool.Exec(ctx, `
		INSERT INTO merchants (id, name, api_token_hash) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, api_token_hash = EXCLUDED.api_token_hash`,
		id, name, HashToken(token))
	return err
}
