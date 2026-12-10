// Package httpx contains small JSON request/response helpers shared by handlers.
package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/your-username/merchant-order-system/internal/platform/apperr"
)

const maxBodyBytes = 1 << 20 // 1 MiB

// DataResponse is the success envelope: {"data": ...}.
type DataResponse struct {
	Data any `json:"data"`
}

// ErrorBody is the error envelope: {"error": {...}}.
type ErrorBody struct {
	Error ErrorPayload `json:"error"`
}

// ErrorPayload describes an error. RequestID lets a client report a failure we can trace in logs.
type ErrorPayload struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	Details   map[string]string `json:"details,omitempty"`
	RequestID string            `json:"request_id,omitempty"`
}

// WriteJSON writes v as JSON with the given status code.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("encode response", "err", err)
	}
}

// WriteData writes {"data": v}.
func WriteData(w http.ResponseWriter, status int, v any) {
	WriteJSON(w, status, DataResponse{Data: v})
}

// WriteError converts err into the API error format. Unknown errors become a
// generic 500 so internal details (SQL, stack traces) never leak to clients.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	reqID := middleware.GetReqID(r.Context())

	appErr, ok := apperr.As(err)
	if !ok {
		slog.ErrorContext(r.Context(), "unhandled error",
			"err", err, "method", r.Method, "path", r.URL.Path, "request_id", reqID)
		WriteJSON(w, http.StatusInternalServerError, ErrorBody{Error: ErrorPayload{
			Code: "INTERNAL_ERROR", Message: "An unexpected error occurred.", RequestID: reqID,
		}})
		return
	}

	WriteJSON(w, statusFor(appErr.Kind), ErrorBody{Error: ErrorPayload{
		Code: appErr.Code, Message: appErr.Message, Details: appErr.Details, RequestID: reqID,
	}})
}

func statusFor(k apperr.Kind) int {
	switch k {
	case apperr.KindInvalid:
		return http.StatusBadRequest
	case apperr.KindUnauthorized:
		return http.StatusUnauthorized
	case apperr.KindNotFound:
		return http.StatusNotFound
	case apperr.KindConflict:
		return http.StatusConflict
	case apperr.KindUnprocessable:
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

// DecodeJSON strictly decodes a single JSON object from the request body.
// Unknown fields are rejected so client typos fail loudly instead of being ignored.
// An empty body decodes to the zero value when allowEmpty is true.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) && allowEmpty {
			return nil
		}
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return apperr.New(apperr.KindInvalid, "BODY_TOO_LARGE", "Request body is too large.")
		}
		return apperr.New(apperr.KindInvalid, "INVALID_JSON", fmt.Sprintf("Request body is not valid JSON: %v", err))
	}
	if dec.More() {
		return apperr.New(apperr.KindInvalid, "INVALID_JSON", "Request body must contain a single JSON object.")
	}
	return nil
}
