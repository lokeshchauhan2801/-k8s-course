package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"runtime/debug"
	"strings"

	"go.uber.org/zap"

	"helpdesk-ai/internal/models"
	"helpdesk-ai/internal/store"
)

type ctxKey int

const (
	ctxUser ctxKey = iota
	ctxRequestID
)

func userFrom(ctx context.Context) models.User {
	u, _ := ctx.Value(ctxUser).(models.User)
	return u
}

func requestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(ctxRequestID).(string)
	return id
}

var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// requestID takes a safe X-Request-ID from the client or generates one, puts
// it on the context and echoes it in the response.
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if !validRequestID.MatchString(id) {
			b := make([]byte, 8)
			_, _ = rand.Read(b)
			id = hex.EncodeToString(b)
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxRequestID, id)))
	})
}

// recoverer turns a panic into a 500 with the standard error shape.
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				s.log.Error("panic", zap.Any("panic", rec), zap.ByteString("stack", debug.Stack()),
					zap.String("request_id", requestIDFrom(r.Context())))
				writeError(w, r, http.StatusInternalServerError, "internal", "internal server error", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// authenticated requires a valid bearer token and loads the current user.
// The user is re-read on every request so role changes apply immediately.
func (s *Server) authenticated(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		token, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || token == "" {
			unauthorized(w, r, "missing bearer token")
			return
		}
		id, err := s.tokens.ParseAccess(token)
		if err != nil {
			unauthorized(w, r, "invalid or expired token")
			return
		}
		u, err := s.store.UserByID(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) {
			unauthorized(w, r, "user no longer exists")
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxUser, u)))
	}
}

// requireRole wraps authenticated and allows only the given roles.
func (s *Server) requireRole(next http.HandlerFunc, roles ...string) http.HandlerFunc {
	return s.authenticated(func(w http.ResponseWriter, r *http.Request) {
		u := userFrom(r.Context())
		for _, role := range roles {
			if u.Role == role {
				next(w, r)
				return
			}
		}
		forbidden(w, r)
	})
}

func (s *Server) staffOnly(next http.HandlerFunc) http.HandlerFunc {
	return s.requireRole(next, models.RoleStaff, models.RoleAdmin)
}

func (s *Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return s.requireRole(next, models.RoleAdmin)
}
