package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"helpdesk-ai/internal/models"
)

const ticketCols = `t.id, t.customer_id, t.assignee_id, t.subject, t.status, t.priority, t.category,
	t.created_at, t.updated_at, t.triage_status, t.triage_error, t.triage_attempts`

func scanTicket(r rowScanner) (models.Ticket, error) {
	var t models.Ticket
	err := r.Scan(&t.ID, &t.CustomerID, &t.AssigneeID, &t.Subject, &t.Status, &t.Priority, &t.Category,
		&t.CreatedAt, &t.UpdatedAt, &t.TriageStatus, &t.TriageError, &t.TriageAttempts)
	return t, notFound(err)
}

// priorityRank orders the staff queue: urgent first.
const priorityRank = `CASE t.priority WHEN 'urgent' THEN 4 WHEN 'high' THEN 3 WHEN 'normal' THEN 2 ELSE 1 END`

// CreateTicket inserts a ticket and its first message in one transaction.
func (s *Store) CreateTicket(ctx context.Context, customerID int64, subject, body string) (models.Ticket, models.Message, error) {
	var t models.Ticket
	var m models.Message
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		t, err = scanTicket(tx.QueryRow(ctx, `INSERT INTO tickets AS t (customer_id, subject)
			VALUES ($1, $2) RETURNING `+ticketCols, customerID, subject))
		if err != nil {
			return err
		}
		m, err = insertMessage(ctx, tx, t.ID, customerID, body, false)
		return err
	})
	return t, m, err
}

// TicketByID loads one ticket.
func (s *Store) TicketByID(ctx context.Context, id int64) (models.Ticket, error) {
	return scanTicket(s.db.QueryRow(ctx, `SELECT `+ticketCols+` FROM tickets t WHERE t.id = $1`, id))
}

// TicketFilter selects tickets for a list.
type TicketFilter struct {
	CustomerID *int64 // set for customers: only their own tickets
	Status     string
	Priority   string
	Category   string
	AssigneeID *int64
	Unassigned bool
	Query      string // matched against the subject
	Limit      int
	Offset     int
	QueueOrder bool // staff queue: priority first, then oldest first
}

// ListTickets returns one page of tickets and the total count.
func (s *Store) ListTickets(ctx context.Context, f TicketFilter) ([]models.Ticket, int, error) {
	var where []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.CustomerID != nil {
		add("t.customer_id = $%d", *f.CustomerID)
	}
	if f.Status != "" {
		add("t.status = $%d", f.Status)
	}
	if f.Priority != "" {
		add("t.priority = $%d", f.Priority)
	}
	if f.Category != "" {
		add("t.category = $%d", f.Category)
	}
	if f.AssigneeID != nil {
		add("t.assignee_id = $%d", *f.AssigneeID)
	}
	if f.Unassigned {
		where = append(where, "t.assignee_id IS NULL")
	}
	if f.Query != "" {
		add("t.subject ILIKE '%%' || $%d || '%%'", escapeLike(f.Query))
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM tickets t`+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	order := " ORDER BY t.created_at DESC, t.id DESC"
	if f.QueueOrder {
		order = " ORDER BY " + priorityRank + " DESC, t.created_at ASC, t.id ASC"
	}
	args = append(args, f.Limit, f.Offset)
	q := `SELECT ` + ticketCols + ` FROM tickets t` + cond + order +
		fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args))
	rows, err := s.db.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []models.Ticket{}
	for rows.Next() {
		t, err := scanTicket(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

const messageCols = `m.id, m.ticket_id, m.author_id, u.name, u.role, m.body, m.internal, m.created_at`

func scanMessage(r rowScanner) (models.Message, error) {
	var m models.Message
	err := r.Scan(&m.ID, &m.TicketID, &m.AuthorID, &m.AuthorName, &m.AuthorRole, &m.Body, &m.Internal, &m.CreatedAt)
	return m, notFound(err)
}

func insertMessage(ctx context.Context, tx pgx.Tx, ticketID, authorID int64, body string, internal bool) (models.Message, error) {
	return scanMessage(tx.QueryRow(ctx, `WITH m AS (
			INSERT INTO messages (ticket_id, author_id, body, internal) VALUES ($1, $2, $3, $4) RETURNING *
		) SELECT `+messageCols+` FROM m JOIN users u ON u.id = m.author_id`,
		ticketID, authorID, body, internal))
}

// ListMessages returns a ticket's conversation, oldest first. Internal notes
// are left out unless includeInternal is true (staff only).
func (s *Store) ListMessages(ctx context.Context, ticketID int64, includeInternal bool) ([]models.Message, error) {
	rows, err := s.db.Query(ctx, `SELECT `+messageCols+` FROM messages m JOIN users u ON u.id = m.author_id
		WHERE m.ticket_id = $1 AND ($2 OR NOT m.internal) ORDER BY m.created_at, m.id`, ticketID, includeInternal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddMessage adds a reply or internal note and applies the status rules from
// models.StatusAfterMessage, all under a row lock on the ticket.
func (s *Store) AddMessage(ctx context.Context, ticketID int64, author models.User, body string, internal bool) (models.Message, models.Ticket, error) {
	var m models.Message
	var t models.Ticket
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		t, err = scanTicket(tx.QueryRow(ctx, `SELECT `+ticketCols+` FROM tickets t WHERE t.id = $1 FOR UPDATE`, ticketID))
		if err != nil {
			return err
		}
		next, err := models.StatusAfterMessage(t.Status, author.IsStaff(), internal)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrConflict, err)
		}
		if m, err = insertMessage(ctx, tx, ticketID, author.ID, body, internal); err != nil {
			return err
		}
		t, err = scanTicket(tx.QueryRow(ctx, `UPDATE tickets t SET status = $2, updated_at = now()
			WHERE t.id = $1 RETURNING `+ticketCols, ticketID, next))
		return err
	})
	return m, t, err
}

// TicketPatch holds the fields staff can change. Nil means unchanged.
type TicketPatch struct {
	Status     *string
	Priority   *string
	Category   *string
	AssigneeID *int64
	Unassign   bool
}

// ErrBadAssignee is returned when the assignee is not a staff member.
var ErrBadAssignee = errors.New("assignee must be a staff member")

// UpdateTicket applies a staff edit, enforcing the status transition rules.
func (s *Store) UpdateTicket(ctx context.Context, id int64, p TicketPatch) (models.Ticket, error) {
	var t models.Ticket
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		t, err = scanTicket(tx.QueryRow(ctx, `SELECT `+ticketCols+` FROM tickets t WHERE t.id = $1 FOR UPDATE`, id))
		if err != nil {
			return err
		}
		if t.Status == models.StatusClosed {
			return fmt.Errorf("%w: %w", ErrConflict, models.ErrTicketClosed)
		}
		if p.Status != nil {
			if !models.CanTransition(t.Status, *p.Status) {
				return fmt.Errorf("%w: %w from %s to %s", ErrConflict, models.ErrInvalidTransition, t.Status, *p.Status)
			}
			t.Status = *p.Status
		}
		if p.Priority != nil {
			t.Priority = *p.Priority
		}
		if p.Category != nil {
			t.Category = *p.Category
		}
		if p.Unassign {
			t.AssigneeID = nil
		} else if p.AssigneeID != nil {
			var role string
			err := tx.QueryRow(ctx, `SELECT role FROM users WHERE id = $1`, *p.AssigneeID).Scan(&role)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && role == models.RoleCustomer) {
				return ErrBadAssignee
			}
			if err != nil {
				return err
			}
			t.AssigneeID = p.AssigneeID
		}
		t, err = scanTicket(tx.QueryRow(ctx, `UPDATE tickets t SET status = $2, priority = $3, category = $4,
			assignee_id = $5, updated_at = now() WHERE t.id = $1 RETURNING `+ticketCols,
			id, t.Status, t.Priority, t.Category, t.AssigneeID))
		return err
	})
	return t, err
}

// TicketConversation returns the subject and the public conversation as
// plain text — the input for AI triage. Internal notes are never included.
func (s *Store) TicketConversation(ctx context.Context, ticketID int64) (string, string, error) {
	t, err := s.TicketByID(ctx, ticketID)
	if err != nil {
		return "", "", err
	}
	msgs, err := s.ListMessages(ctx, ticketID, false)
	if err != nil {
		return "", "", err
	}
	var b strings.Builder
	for i, m := range msgs {
		if i > 0 {
			b.WriteString("\n\n")
		}
		if len(msgs) > 1 {
			fmt.Fprintf(&b, "[%s]\n", m.AuthorRole)
		}
		b.WriteString(m.Body)
	}
	return t.Subject, b.String(), nil
}
