// Package api is the HTTP layer: routing, middleware and handlers.
package api

import (
	"net/http"

	"go.uber.org/zap"

	"helpdesk-ai/internal/auth"
	"helpdesk-ai/internal/store"
)

// Server holds the dependencies shared by every handler.
type Server struct {
	store  *store.Store
	tokens *auth.Manager
	log    *zap.Logger
}

// Options configures a Server.
type Options struct {
	Store  *store.Store
	Tokens *auth.Manager
	Logger *zap.Logger
}

// New builds a Server.
func New(o Options) *Server {
	if o.Logger == nil {
		o.Logger = zap.NewNop()
	}
	return &Server{store: o.Store, tokens: o.Tokens, log: o.Logger}
}

// Handler returns the full HTTP handler with middleware applied.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Accounts (milestone 1)
	mux.HandleFunc("POST /auth/register", s.handleRegister)
	mux.HandleFunc("POST /auth/login", s.handleLogin)
	mux.HandleFunc("POST /auth/refresh", s.handleRefresh)
	mux.HandleFunc("POST /auth/logout", s.handleLogout)
	mux.HandleFunc("GET /me", s.authenticated(s.handleMe))
	mux.HandleFunc("GET /admin/users", s.adminOnly(s.handleListUsers))
	mux.HandleFunc("PATCH /admin/users/{id}/role", s.adminOnly(s.handleSetRole))

	// Anything else gets the standard JSON 404.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { notFound(w, r, "route") })

	var h http.Handler = mux
	h = s.recoverer(h)
	h = requestID(h)
	return h
}
