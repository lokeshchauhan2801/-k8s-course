// Package models holds the domain types shared by the store, API and agent.
package models

import "time"

// Roles.
const (
	RoleCustomer = "customer"
	RoleStaff    = "staff"
	RoleAdmin    = "admin"
)

// User is an account. PasswordHash is never serialised.
type User struct {
	ID           int64     `json:"id"`
	Email        string    `json:"email"`
	Name         string    `json:"name"`
	Role         string    `json:"role"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// IsStaff reports whether the user works the queue (staff or admin).
func (u User) IsStaff() bool { return u.Role == RoleStaff || u.Role == RoleAdmin }

// KBArticle is a knowledge-base article. Snippet and Rank are filled in by
// search results only.
type KBArticle struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body,omitempty"`
	Tags      []string  `json:"tags"`
	AuthorID  *int64    `json:"author_id,omitempty"`
	Snippet   string    `json:"snippet,omitempty"`
	Rank      float32   `json:"rank,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
