package models

import (
	"errors"
	"slices"
	"time"
)

// Ticket statuses.
const (
	StatusOpen            = "open"
	StatusInProgress      = "in_progress"
	StatusWaitingCustomer = "waiting_customer"
	StatusResolved        = "resolved"
	StatusClosed          = "closed"
)

// Priorities, lowest to highest.
const (
	PriorityLow    = "low"
	PriorityNormal = "normal"
	PriorityHigh   = "high"
	PriorityUrgent = "urgent"
)

// Categories.
const (
	CategoryBilling   = "billing"
	CategoryTechnical = "technical"
	CategoryAccount   = "account"
	CategoryGeneral   = "general"
)

var (
	Statuses   = []string{StatusOpen, StatusInProgress, StatusWaitingCustomer, StatusResolved, StatusClosed}
	Priorities = []string{PriorityLow, PriorityNormal, PriorityHigh, PriorityUrgent}
	Categories = []string{CategoryBilling, CategoryTechnical, CategoryAccount, CategoryGeneral}
)

// ValidStatus, ValidPriority and ValidCategory check enum values.
func ValidStatus(s string) bool   { return slices.Contains(Statuses, s) }
func ValidPriority(s string) bool { return slices.Contains(Priorities, s) }
func ValidCategory(s string) bool { return slices.Contains(Categories, s) }

// ErrTicketClosed is returned when something tries to change a closed ticket.
var ErrTicketClosed = errors.New("ticket is closed")

// ErrInvalidTransition is returned for a status change the rules forbid.
var ErrInvalidTransition = errors.New("invalid status transition")

// transitions lists the statuses staff may move a ticket to from each status.
// Closed is terminal: a customer must open a new ticket.
var transitions = map[string][]string{
	StatusOpen:            {StatusInProgress, StatusWaitingCustomer, StatusResolved, StatusClosed},
	StatusInProgress:      {StatusOpen, StatusWaitingCustomer, StatusResolved, StatusClosed},
	StatusWaitingCustomer: {StatusOpen, StatusInProgress, StatusResolved, StatusClosed},
	StatusResolved:        {StatusOpen, StatusClosed},
	StatusClosed:          {},
}

// CanTransition reports whether staff may move a ticket from one status to
// another. Setting the same status is a no-op and always allowed (except on
// closed tickets, which cannot be edited).
func CanTransition(from, to string) bool {
	if from == StatusClosed {
		return false
	}
	return from == to || slices.Contains(transitions[from], to)
}

// StatusAfterMessage returns the ticket status after a message is added:
//   - nothing can be added to a closed ticket;
//   - an internal note never changes the status;
//   - a public staff reply means we are waiting on the customer;
//   - a customer reply to a waiting or resolved ticket re-opens it.
func StatusAfterMessage(current string, byStaff, internal bool) (string, error) {
	switch {
	case current == StatusClosed:
		return "", ErrTicketClosed
	case internal:
		return current, nil
	case byStaff:
		return StatusWaitingCustomer, nil
	case current == StatusWaitingCustomer || current == StatusResolved:
		return StatusOpen, nil
	default:
		return current, nil
	}
}

// Ticket is a customer request.
type Ticket struct {
	ID         int64     `json:"id"`
	CustomerID int64     `json:"customer_id"`
	AssigneeID *int64    `json:"assignee_id"`
	Subject    string    `json:"subject"`
	Status     string    `json:"status"`
	Priority   string    `json:"priority"`
	Category   string    `json:"category"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`

	// AI triage state; shown to staff only.
	TriageStatus   string  `json:"triage_status,omitempty"`
	TriageError    *string `json:"triage_error,omitempty"`
	TriageAttempts int     `json:"triage_attempts,omitempty"`
}

// Triage states.
const (
	TriagePending = "pending"
	TriageRunning = "running"
	TriageDone    = "done"
	TriageFailed  = "failed"
)

// ForViewer hides staff-only fields from customers.
func (t Ticket) ForViewer(u User) Ticket {
	if !u.IsStaff() {
		t.TriageStatus, t.TriageError, t.TriageAttempts = "", nil, 0
	}
	return t
}

// Draft statuses.
const (
	DraftPending    = "pending"
	DraftApproved   = "approved"
	DraftRejected   = "rejected"
	DraftSuperseded = "superseded"
)

// AIDraft is a reply written by the triage agent. It is never shown to the
// customer; staff approve (optionally editing) or reject it.
type AIDraft struct {
	ID           int64      `json:"id"`
	TicketID     int64      `json:"ticket_id"`
	Body         string     `json:"body"`
	Summary      string     `json:"summary"`
	Category     string     `json:"category"`
	Priority     string     `json:"priority"`
	KBArticleIDs []int64    `json:"kb_article_ids"`
	Model        string     `json:"model"`
	Steps        int        `json:"steps"`
	Status       string     `json:"status"`
	ReviewerID   *int64     `json:"reviewer_id"`
	ReviewNote   *string    `json:"review_note"`
	MessageID    *int64     `json:"message_id"`
	ReviewedAt   *time.Time `json:"reviewed_at"`
	CreatedAt    time.Time  `json:"created_at"`
}

// Message is one entry in a ticket's conversation. Internal notes are only
// visible to staff.
type Message struct {
	ID         int64     `json:"id"`
	TicketID   int64     `json:"ticket_id"`
	AuthorID   int64     `json:"author_id"`
	AuthorName string    `json:"author_name"`
	AuthorRole string    `json:"author_role"`
	Body       string    `json:"body"`
	Internal   bool      `json:"internal"`
	CreatedAt  time.Time `json:"created_at"`
}
