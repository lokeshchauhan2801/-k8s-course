package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"go.uber.org/zap"

	"helpdesk-ai/internal/store"
)

// errorBody is the single error shape every endpoint returns:
//
//	{"error": {"code": "not_found", "message": "ticket not found", "request_id": "..."}}
type errorBody struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	Details   map[string]string `json:"details,omitempty"`
	RequestID string            `json:"request_id,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, msg string, details map[string]string) {
	writeJSON(w, status, errorBody{Error: apiError{
		Code: code, Message: msg, Details: details, RequestID: requestIDFrom(r.Context()),
	}})
}

func badRequest(w http.ResponseWriter, r *http.Request, msg string) {
	writeError(w, r, http.StatusBadRequest, "bad_request", msg, nil)
}

func notFound(w http.ResponseWriter, r *http.Request, what string) {
	writeError(w, r, http.StatusNotFound, "not_found", what+" not found", nil)
}

func forbidden(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusForbidden, "forbidden", "you do not have permission to do this", nil)
}

func unauthorized(w http.ResponseWriter, r *http.Request, msg string) {
	writeError(w, r, http.StatusUnauthorized, "unauthorized", msg, nil)
}

func conflict(w http.ResponseWriter, r *http.Request, msg string) {
	writeError(w, r, http.StatusConflict, "conflict", msg, nil)
}

func validationFailed(w http.ResponseWriter, r *http.Request, details map[string]string) {
	writeError(w, r, http.StatusUnprocessableEntity, "validation_failed", "request validation failed", details)
}

// internalError logs the real error and returns a generic message.
func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("internal error", zap.Error(err), zap.String("request_id", requestIDFrom(r.Context())),
		zap.String("path", r.URL.Path))
	writeError(w, r, http.StatusInternalServerError, "internal", "internal server error", nil)
}

// storeError maps store sentinel errors to responses.
func (s *Server) storeError(w http.ResponseWriter, r *http.Request, err error, what string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		notFound(w, r, what)
	case errors.Is(err, store.ErrConflict):
		conflict(w, r, err.Error())
	case errors.Is(err, store.ErrDuplicate):
		conflict(w, r, what+" already exists")
	default:
		s.internalError(w, r, err)
	}
}

// decode reads a single JSON object, rejecting unknown fields and trailing data.
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		writeError(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json", nil)
		return false
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		switch {
		case errors.As(err, &maxErr):
			writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", "request body too large", nil)
		case errors.Is(err, io.EOF):
			badRequest(w, r, "request body is empty")
		default:
			badRequest(w, r, fmt.Sprintf("invalid JSON: %s", err.Error()))
		}
		return false
	}
	if dec.More() {
		badRequest(w, r, "request body must contain a single JSON object")
		return false
	}
	return true
}
