package api

import (
	"net/http"
	"strconv"
	"strings"

	"helpdesk-ai/internal/models"
)

// GET /drafts?status=pending&ticket_id=&page=&page_size= (staff) — the
// review queue. Defaults to pending drafts.
func (s *Server) handleListDrafts(w http.ResponseWriter, r *http.Request) {
	v := validator{}
	p := parsePage(r, v)
	q := r.URL.Query()
	status := q.Get("status")
	switch status {
	case "":
		status = models.DraftPending
	case "all":
		status = ""
	default:
		v.oneOf("status", status, models.DraftPending, models.DraftApproved, models.DraftRejected, models.DraftSuperseded, "all")
	}
	var ticketID int64
	if raw := q.Get("ticket_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		v.check(err == nil && id > 0, "ticket_id", "must be a positive integer")
		ticketID = id
	}
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	drafts, total, err := s.store.ListDrafts(r.Context(), status, ticketID, p.Size, p.offset())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pageResponse[models.AIDraft]{Items: drafts, Page: p.Page, PageSize: p.Size, Total: total})
}

// GET /tickets/{id}/drafts (staff) — every draft for one ticket, newest first.
func (s *Server) handleTicketDrafts(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTicket(w, r)
	if !ok {
		return
	}
	drafts, _, err := s.store.ListDrafts(r.Context(), "", t.ID, 100, 0)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": drafts})
}

// GET /drafts/{id} (staff)
func (s *Server) handleGetDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w, r, "draft")
		return
	}
	d, err := s.store.DraftByID(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err, "draft")
		return
	}
	writeJSON(w, http.StatusOK, d)
}

type approveRequest struct {
	// Body optionally replaces the AI text (staff edits before sending).
	Body string `json:"body"`
}

type approveResponse struct {
	Draft   models.AIDraft `json:"draft"`
	Message models.Message `json:"message"`
	Ticket  models.Ticket  `json:"ticket"`
}

// POST /drafts/{id}/approve (staff) — posts the reply to the customer and
// sets the ticket to waiting_customer, in one transaction.
func (s *Server) handleApproveDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w, r, "draft")
		return
	}
	var req approveRequest
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	req.Body = strings.TrimSpace(req.Body)
	v := validator{}
	v.maxLen("body", req.Body, 10000)
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	d, m, t, err := s.store.ApproveDraft(r.Context(), id, userFrom(r.Context()), req.Body)
	if err != nil {
		s.storeError(w, r, err, "draft")
		return
	}
	writeJSON(w, http.StatusOK, approveResponse{Draft: d, Message: m, Ticket: t})
}

type rejectRequest struct {
	Note string `json:"note"`
}

// POST /drafts/{id}/reject (staff)
func (s *Server) handleRejectDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w, r, "draft")
		return
	}
	var req rejectRequest
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	req.Note = strings.TrimSpace(req.Note)
	v := validator{}
	v.maxLen("note", req.Note, 1000)
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	d, err := s.store.RejectDraft(r.Context(), id, userFrom(r.Context()), req.Note)
	if err != nil {
		s.storeError(w, r, err, "draft")
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// POST /tickets/{id}/triage (staff) — re-run the agent, e.g. after a failed
// run or a rejected draft. Any pending draft is superseded.
func (s *Server) handleRerunTriage(w http.ResponseWriter, r *http.Request) {
	t, ok := s.loadTicket(w, r)
	if !ok {
		return
	}
	if err := s.store.RequeueTriage(r.Context(), t.ID); err != nil {
		s.storeError(w, r, err, "ticket")
		return
	}
	queued := s.triage != nil && s.triage.Enqueue(t.ID)
	writeJSON(w, http.StatusAccepted, map[string]any{"ticket_id": t.ID, "triage_status": models.TriagePending, "queued": queued})
}

// GET /admin/stats (admin)
func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.Stats(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
