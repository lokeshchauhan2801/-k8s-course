// Package api is the HTTP layer: routing, middleware and handlers.
package api

import (
	"net/http"

	"go.uber.org/zap"

	"helpdesk-ai/internal/auth"
	"helpdesk-ai/internal/models"
	"helpdesk-ai/internal/store"
)

// Server holds the dependencies shared by every handler.
type Server struct {
	store  *store.Store
	tokens *auth.Manager
	triage Enqueuer
	log    *zap.Logger
}

// Enqueuer schedules background triage (implemented by *worker.Pool).
type Enqueuer interface {
	Enqueue(ticketID int64) bool
}

// Options configures a Server.
type Options struct {
	Store  *store.Store
	Tokens *auth.Manager
	Triage Enqueuer // optional; nil disables background triage
	Logger *zap.Logger
}

// New builds a Server.
func New(o Options) *Server {
	if o.Logger == nil {
		o.Logger = zap.NewNop()
	}
	return &Server{store: o.Store, tokens: o.Tokens, triage: o.Triage, log: o.Logger}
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

	// Tickets and conversation (milestone 2)
	mux.HandleFunc("POST /tickets", s.requireRole(s.handleCreateTicket, models.RoleCustomer))
	mux.HandleFunc("GET /tickets", s.authenticated(s.handleListTickets))
	mux.HandleFunc("GET /tickets/{id}", s.authenticated(s.handleGetTicket))
	mux.HandleFunc("POST /tickets/{id}/messages", s.authenticated(s.handleAddMessage))
	mux.HandleFunc("PATCH /tickets/{id}", s.staffOnly(s.handlePatchTicket))

	// Knowledge base (milestone 3): everyone signed in can read, staff write.
	mux.HandleFunc("GET /kb", s.authenticated(s.handleListKB))
	mux.HandleFunc("GET /kb/{id}", s.authenticated(s.handleGetKB))
	mux.HandleFunc("POST /kb", s.staffOnly(s.handleCreateKB))
	mux.HandleFunc("PUT /kb/{id}", s.staffOnly(s.handleUpdateKB))
	mux.HandleFunc("DELETE /kb/{id}", s.staffOnly(s.handleDeleteKB))

	// AI drafts and review (milestone 4)
	mux.HandleFunc("GET /drafts", s.staffOnly(s.handleListDrafts))
	mux.HandleFunc("GET /drafts/{id}", s.staffOnly(s.handleGetDraft))
	mux.HandleFunc("POST /drafts/{id}/approve", s.staffOnly(s.handleApproveDraft))
	mux.HandleFunc("POST /drafts/{id}/reject", s.staffOnly(s.handleRejectDraft))
	mux.HandleFunc("GET /tickets/{id}/drafts", s.staffOnly(s.handleTicketDrafts))
	mux.HandleFunc("POST /tickets/{id}/triage", s.staffOnly(s.handleRerunTriage))
	mux.HandleFunc("GET /admin/stats", s.adminOnly(s.handleStats))

	// Anything else gets the standard JSON 404.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { notFound(w, r, "route") })

	var h http.Handler = mux
	h = s.recoverer(h)
	h = requestID(h)
	return h
}

// afterTicketCreated hands the new ticket to the triage pool. Enqueue never
// blocks; if it fails the ticket stays pending and the sweeper retries.
func (s *Server) afterTicketCreated(t models.Ticket) {
	if s.triage != nil {
		s.triage.Enqueue(t.ID)
	}
}
