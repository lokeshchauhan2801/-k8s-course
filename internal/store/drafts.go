package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"helpdesk-ai/internal/models"
	"helpdesk-ai/internal/triage"
)

const draftCols = `d.id, d.ticket_id, d.body, d.summary, d.category, d.priority, d.kb_article_ids, d.model, d.steps,
	d.status, d.reviewer_id, d.review_note, d.message_id, d.reviewed_at, d.created_at`

func scanDraft(r rowScanner) (models.AIDraft, error) {
	var d models.AIDraft
	err := r.Scan(&d.ID, &d.TicketID, &d.Body, &d.Summary, &d.Category, &d.Priority, &d.KBArticleIDs, &d.Model,
		&d.Steps, &d.Status, &d.ReviewerID, &d.ReviewNote, &d.MessageID, &d.ReviewedAt, &d.CreatedAt)
	return d, notFound(err)
}

// ---- worker side -----------------------------------------------------------

// ClaimTriage atomically moves a ticket from pending to running and returns
// the agent input. ok=false means another worker has it or it is not pending,
// so enqueuing the same id twice is harmless.
func (s *Store) ClaimTriage(ctx context.Context, ticketID int64) (triage.Input, bool, error) {
	tag, err := s.db.Exec(ctx, `UPDATE tickets SET triage_status = 'running', triage_attempts = triage_attempts + 1,
		updated_at = now() WHERE id = $1 AND triage_status = 'pending'`, ticketID)
	if err != nil {
		return triage.Input{}, false, err
	}
	if tag.RowsAffected() == 0 {
		return triage.Input{}, false, nil
	}
	subject, body, err := s.TicketConversation(ctx, ticketID)
	if err != nil {
		return triage.Input{}, false, err
	}
	return triage.Input{TicketID: ticketID, Subject: subject, Body: body}, true, nil
}

// SaveTriage stores the agent's result in one transaction: earlier pending
// drafts are superseded, the new draft is inserted, and the ticket gets the
// suggested category/priority and triage_status=done. It does NOT post a
// message: only ApproveDraft does that.
func (s *Store) SaveTriage(ctx context.Context, ticketID int64, r triage.Result) (models.AIDraft, error) {
	var d models.AIDraft
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE tickets SET triage_status = 'done', triage_error = NULL,
			category = $2, priority = $3, updated_at = now()
			WHERE id = $1 AND triage_status = 'running'`, ticketID, r.Category, r.Priority)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("%w: ticket %d is not being triaged", ErrConflict, ticketID)
		}
		if _, err := tx.Exec(ctx, `UPDATE ai_drafts SET status = 'superseded'
			WHERE ticket_id = $1 AND status = 'pending'`, ticketID); err != nil {
			return err
		}
		ids := r.KBArticleIDs
		if ids == nil {
			ids = []int64{}
		}
		d, err = scanDraft(tx.QueryRow(ctx, `INSERT INTO ai_drafts AS d
			(ticket_id, body, summary, category, priority, kb_article_ids, model, steps)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+draftCols,
			ticketID, r.ReplyDraft, r.Summary, r.Category, r.Priority, ids, r.Model, r.Steps))
		return err
	})
	return d, err
}

// FailTriage records a failed run.
func (s *Store) FailTriage(ctx context.Context, ticketID int64, reason string) error {
	if len(reason) > 1000 {
		reason = reason[:1000]
	}
	_, err := s.db.Exec(ctx, `UPDATE tickets SET triage_status = 'failed', triage_error = $2, updated_at = now()
		WHERE id = $1 AND triage_status = 'running'`, ticketID, reason)
	return err
}

// ReleaseTriage puts a running ticket back to pending (used on shutdown, so
// the job is picked up again on the next start).
func (s *Store) ReleaseTriage(ctx context.Context, ticketID int64) error {
	_, err := s.db.Exec(ctx, `UPDATE tickets SET triage_status = 'pending'
		WHERE id = $1 AND triage_status = 'running'`, ticketID)
	return err
}

// ResetRunningTriage moves every running ticket back to pending. Called once
// at start-up: anything still "running" was interrupted by a crash.
func (s *Store) ResetRunningTriage(ctx context.Context) (int64, error) {
	tag, err := s.db.Exec(ctx, `UPDATE tickets SET triage_status = 'pending' WHERE triage_status = 'running'`)
	return tag.RowsAffected(), err
}

// PendingTriage returns ids of tickets waiting for triage, oldest first.
func (s *Store) PendingTriage(ctx context.Context, limit int) ([]int64, error) {
	rows, err := s.db.Query(ctx, `SELECT id FROM tickets WHERE triage_status = 'pending' ORDER BY id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// RequeueTriage marks a ticket for another triage run (staff "re-run").
func (s *Store) RequeueTriage(ctx context.Context, ticketID int64) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var status, triageStatus string
		err := tx.QueryRow(ctx, `SELECT status, triage_status FROM tickets WHERE id = $1 FOR UPDATE`, ticketID).
			Scan(&status, &triageStatus)
		if err != nil {
			return notFound(err)
		}
		if status == models.StatusClosed {
			return fmt.Errorf("%w: %w", ErrConflict, models.ErrTicketClosed)
		}
		if triageStatus == models.TriagePending || triageStatus == models.TriageRunning {
			return fmt.Errorf("%w: triage is already %s", ErrConflict, triageStatus)
		}
		if _, err := tx.Exec(ctx, `UPDATE ai_drafts SET status = 'superseded'
			WHERE ticket_id = $1 AND status = 'pending'`, ticketID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE tickets SET triage_status = 'pending', triage_error = NULL, updated_at = now()
			WHERE id = $1`, ticketID)
		return err
	})
}

// ---- review side -----------------------------------------------------------

// DraftByID loads one draft.
func (s *Store) DraftByID(ctx context.Context, id int64) (models.AIDraft, error) {
	return scanDraft(s.db.QueryRow(ctx, `SELECT `+draftCols+` FROM ai_drafts d WHERE d.id = $1`, id))
}

// ListDrafts lists drafts, optionally filtered by status and/or ticket.
func (s *Store) ListDrafts(ctx context.Context, status string, ticketID int64, limit, offset int) ([]models.AIDraft, int, error) {
	const where = ` WHERE ($1 = '' OR d.status = $1) AND ($2 = 0 OR d.ticket_id = $2)`
	var total int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM ai_drafts d`+where, status, ticketID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(ctx, `SELECT `+draftCols+` FROM ai_drafts d`+where+`
		ORDER BY d.created_at DESC, d.id DESC LIMIT $3 OFFSET $4`, status, ticketID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []models.AIDraft{}
	for rows.Next() {
		d, err := scanDraft(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, d)
	}
	return out, total, rows.Err()
}

// ErrDraftNotPending is returned when approving/rejecting a reviewed draft.
var ErrDraftNotPending = errors.New("draft is not pending")

// ApproveDraft is the only code path that turns AI output into a message the
// customer can see. In one transaction it locks the draft and ticket, posts
// the (optionally edited) reply as the approving staff member, marks the
// draft approved and sets the ticket to waiting_customer.
func (s *Store) ApproveDraft(ctx context.Context, draftID int64, reviewer models.User, body string) (models.AIDraft, models.Message, models.Ticket, error) {
	var d models.AIDraft
	var m models.Message
	var t models.Ticket
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		d, err = scanDraft(tx.QueryRow(ctx, `SELECT `+draftCols+` FROM ai_drafts d WHERE d.id = $1 FOR UPDATE`, draftID))
		if err != nil {
			return err
		}
		if d.Status != models.DraftPending {
			return fmt.Errorf("%w: %w (status %s)", ErrConflict, ErrDraftNotPending, d.Status)
		}
		t, err = scanTicket(tx.QueryRow(ctx, `SELECT `+ticketCols+` FROM tickets t WHERE t.id = $1 FOR UPDATE`, d.TicketID))
		if err != nil {
			return err
		}
		if t.Status == models.StatusClosed {
			return fmt.Errorf("%w: %w", ErrConflict, models.ErrTicketClosed)
		}
		if body == "" {
			body = d.Body
		}
		if m, err = insertMessage(ctx, tx, t.ID, reviewer.ID, body, false); err != nil {
			return err
		}
		d, err = scanDraft(tx.QueryRow(ctx, `UPDATE ai_drafts d SET status = 'approved', reviewer_id = $2,
			reviewed_at = now(), message_id = $3 WHERE d.id = $1 RETURNING `+draftCols, draftID, reviewer.ID, m.ID))
		if err != nil {
			return err
		}
		t, err = scanTicket(tx.QueryRow(ctx, `UPDATE tickets t SET status = 'waiting_customer', updated_at = now()
			WHERE t.id = $1 RETURNING `+ticketCols, t.ID))
		return err
	})
	return d, m, t, err
}

// RejectDraft marks a pending draft rejected with an optional note.
func (s *Store) RejectDraft(ctx context.Context, draftID int64, reviewer models.User, note string) (models.AIDraft, error) {
	var notePtr *string
	if note != "" {
		notePtr = &note
	}
	d, err := scanDraft(s.db.QueryRow(ctx, `UPDATE ai_drafts d SET status = 'rejected', reviewer_id = $2,
		review_note = $3, reviewed_at = now() WHERE d.id = $1 AND d.status = 'pending' RETURNING `+draftCols,
		draftID, reviewer.ID, notePtr))
	if errors.Is(err, ErrNotFound) {
		if _, err2 := s.DraftByID(ctx, draftID); err2 == nil {
			return models.AIDraft{}, fmt.Errorf("%w: %w", ErrConflict, ErrDraftNotPending)
		}
	}
	return d, err
}

// ---- admin stats -----------------------------------------------------------

// Stats is the admin dashboard summary.
type Stats struct {
	Users   map[string]int `json:"users_by_role"`
	Tickets struct {
		Total      int            `json:"total"`
		ByStatus   map[string]int `json:"by_status"`
		ByPriority map[string]int `json:"by_priority"`
		ByCategory map[string]int `json:"by_category"`
	} `json:"tickets"`
	Triage map[string]int `json:"triage"`
	Drafts struct {
		ByStatus     map[string]int `json:"by_status"`
		ApprovalRate *float64       `json:"approval_rate"` // approved / (approved + rejected)
		AvgSteps     *float64       `json:"avg_steps"`
	} `json:"drafts"`
}

// Stats computes counts for the admin dashboard.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	count := func(q string, enum []string) (map[string]int, error) {
		m := map[string]int{}
		for _, e := range enum {
			m[e] = 0
		}
		rows, err := s.db.Query(ctx, q)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			var n int
			if err := rows.Scan(&k, &n); err != nil {
				return nil, err
			}
			m[k] = n
		}
		return m, rows.Err()
	}
	var err error
	if st.Users, err = count(`SELECT role, count(*) FROM users GROUP BY role`,
		[]string{models.RoleCustomer, models.RoleStaff, models.RoleAdmin}); err != nil {
		return st, err
	}
	if st.Tickets.ByStatus, err = count(`SELECT status, count(*) FROM tickets GROUP BY status`, models.Statuses); err != nil {
		return st, err
	}
	if st.Tickets.ByPriority, err = count(`SELECT priority, count(*) FROM tickets GROUP BY priority`, models.Priorities); err != nil {
		return st, err
	}
	if st.Tickets.ByCategory, err = count(`SELECT category, count(*) FROM tickets GROUP BY category`, models.Categories); err != nil {
		return st, err
	}
	if st.Triage, err = count(`SELECT triage_status, count(*) FROM tickets GROUP BY triage_status`,
		[]string{models.TriagePending, models.TriageRunning, models.TriageDone, models.TriageFailed}); err != nil {
		return st, err
	}
	if st.Drafts.ByStatus, err = count(`SELECT status, count(*) FROM ai_drafts GROUP BY status`,
		[]string{models.DraftPending, models.DraftApproved, models.DraftRejected, models.DraftSuperseded}); err != nil {
		return st, err
	}
	for _, n := range st.Tickets.ByStatus {
		st.Tickets.Total += n
	}
	if reviewed := st.Drafts.ByStatus[models.DraftApproved] + st.Drafts.ByStatus[models.DraftRejected]; reviewed > 0 {
		rate := float64(st.Drafts.ByStatus[models.DraftApproved]) / float64(reviewed)
		st.Drafts.ApprovalRate = &rate
	}
	err = s.db.QueryRow(ctx, `SELECT avg(steps)::float8 FROM ai_drafts`).Scan(&st.Drafts.AvgSteps)
	return st, err
}
