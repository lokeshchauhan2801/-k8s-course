package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"helpdesk-ai/internal/models"
	"helpdesk-ai/internal/store"
)

type createTicketRequest struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

type ticketDetail struct {
	Ticket   models.Ticket    `json:"ticket"`
	Messages []models.Message `json:"messages"`
}

// POST /tickets — customers raise tickets. The response is immediate; AI
// triage runs in the background (see milestone 4).
func (s *Server) handleCreateTicket(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	var req createTicketRequest
	if !decode(w, r, &req) {
		return
	}
	req.Subject = strings.TrimSpace(req.Subject)
	req.Body = strings.TrimSpace(req.Body)
	v := validator{}
	v.required("subject", req.Subject)
	v.maxLen("subject", req.Subject, 200)
	v.required("body", req.Body)
	v.maxLen("body", req.Body, 10000)
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	t, m, err := s.store.CreateTicket(r.Context(), u.ID, req.Subject, req.Body)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.afterTicketCreated(t)
	writeJSON(w, http.StatusCreated, ticketDetail{Ticket: t.ForViewer(u), Messages: []models.Message{m}})
}

// GET /tickets — customers see their own tickets (newest first); staff see
// the queue sorted by priority then age, with filters.
func (s *Server) handleListTickets(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	q := r.URL.Query()
	v := validator{}
	p := parsePage(r, v)
	f := store.TicketFilter{
		Status: q.Get("status"), Priority: q.Get("priority"), Category: q.Get("category"),
		Query: strings.TrimSpace(q.Get("q")), Limit: p.Size, Offset: p.offset(),
	}
	if f.Status != "" {
		v.oneOf("status", f.Status, models.Statuses...)
	}
	if f.Priority != "" {
		v.oneOf("priority", f.Priority, models.Priorities...)
	}
	if f.Category != "" {
		v.oneOf("category", f.Category, models.Categories...)
	}
	v.maxLen("q", f.Query, 200)
	if u.IsStaff() {
		f.QueueOrder = true
		switch a := q.Get("assignee"); a {
		case "":
		case "me":
			f.AssigneeID = &u.ID
		case "none":
			f.Unassigned = true
		default:
			id, err := strconv.ParseInt(a, 10, 64)
			v.check(err == nil && id > 0, "assignee", "must be 'me', 'none' or a user id")
			f.AssigneeID = &id
		}
	} else {
		f.CustomerID = &u.ID
	}
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	tickets, total, err := s.store.ListTickets(r.Context(), f)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i := range tickets {
		tickets[i] = tickets[i].ForViewer(u)
	}
	writeJSON(w, http.StatusOK, pageResponse[models.Ticket]{Items: tickets, Page: p.Page, PageSize: p.Size, Total: total})
}

// loadTicket fetches a ticket the caller may see. Customers get 404 (not
// 403) for other people's tickets so ticket ids cannot be probed.
func (s *Server) loadTicket(w http.ResponseWriter, r *http.Request) (models.Ticket, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w, r, "ticket")
		return models.Ticket{}, false
	}
	t, err := s.store.TicketByID(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err, "ticket")
		return models.Ticket{}, false
	}
	u := userFrom(r.Context())
	if !u.IsStaff() && t.CustomerID != u.ID {
		notFound(w, r, "ticket")
		return models.Ticket{}, false
	}
	return t, true
}

// GET /tickets/{id}
func (s *Server) handleGetTicket(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTicket(w, r)
	if !ok {
		return
	}
	u := userFrom(r.Context())
	msgs, err := s.store.ListMessages(r.Context(), t.ID, u.IsStaff())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ticketDetail{Ticket: t.ForViewer(u), Messages: msgs})
}

type messageRequest struct {
	Body     string `json:"body"`
	Internal bool   `json:"internal"`
}

type messageResponse struct {
	Message models.Message `json:"message"`
	Ticket  models.Ticket  `json:"ticket"`
}

// POST /tickets/{id}/messages — a reply, or (staff only) an internal note.
func (s *Server) handleAddMessage(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTicket(w, r)
	if !ok {
		return
	}
	u := userFrom(r.Context())
	var req messageRequest
	if !decode(w, r, &req) {
		return
	}
	req.Body = strings.TrimSpace(req.Body)
	v := validator{}
	v.required("body", req.Body)
	v.maxLen("body", req.Body, 10000)
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	if req.Internal && !u.IsStaff() {
		forbidden(w, r)
		return
	}
	m, t, err := s.store.AddMessage(r.Context(), t.ID, u, req.Body, req.Internal)
	if err != nil {
		s.storeError(w, r, err, "ticket")
		return
	}
	writeJSON(w, http.StatusCreated, messageResponse{Message: m, Ticket: t.ForViewer(u)})
}

type patchTicketRequest struct {
	Status     *string `json:"status"`
	Priority   *string `json:"priority"`
	Category   *string `json:"category"`
	AssigneeID *int64  `json:"assignee_id"`
	Unassign   bool    `json:"unassign"`
}

// PATCH /tickets/{id} — staff change status, priority, category or assignee.
func (s *Server) handlePatchTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w, r, "ticket")
		return
	}
	var req patchTicketRequest
	if !decode(w, r, &req) {
		return
	}
	v := validator{}
	if req.Status != nil {
		v.oneOf("status", *req.Status, models.Statuses...)
	}
	if req.Priority != nil {
		v.oneOf("priority", *req.Priority, models.Priorities...)
	}
	if req.Category != nil {
		v.oneOf("category", *req.Category, models.Categories...)
	}
	v.check(!(req.Unassign && req.AssigneeID != nil), "assignee_id", "cannot be set together with unassign")
	v.check(req.Status != nil || req.Priority != nil || req.Category != nil || req.AssigneeID != nil || req.Unassign,
		"body", "at least one field must be provided")
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	t, err := s.store.UpdateTicket(r.Context(), id, store.TicketPatch{
		Status: req.Status, Priority: req.Priority, Category: req.Category,
		AssigneeID: req.AssigneeID, Unassign: req.Unassign,
	})
	if errors.Is(err, store.ErrBadAssignee) {
		validationFailed(w, r, map[string]string{"assignee_id": err.Error()})
		return
	}
	if err != nil {
		s.storeError(w, r, err, "ticket")
		return
	}
	writeJSON(w, http.StatusOK, t)
}
