package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"helpdesk-ai/internal/auth"
	"helpdesk-ai/internal/models"
	"helpdesk-ai/internal/store"
)

type tokenResponse struct {
	AccessToken      string      `json:"access_token"`
	AccessExpiresAt  time.Time   `json:"access_expires_at"`
	RefreshToken     string      `json:"refresh_token"`
	RefreshExpiresAt time.Time   `json:"refresh_expires_at"`
	TokenType        string      `json:"token_type"`
	User             models.User `json:"user"`
}

func (s *Server) issueTokens(r *http.Request, u models.User) (tokenResponse, error) {
	access, exp, err := s.tokens.IssueAccess(u.ID, u.Role)
	if err != nil {
		return tokenResponse{}, err
	}
	raw, hash, err := auth.NewRefreshToken()
	if err != nil {
		return tokenResponse{}, err
	}
	rexp := time.Now().Add(s.tokens.RefreshTTL())
	if err := s.store.SaveRefreshToken(r.Context(), hash, u.ID, rexp); err != nil {
		return tokenResponse{}, err
	}
	return tokenResponse{AccessToken: access, AccessExpiresAt: exp, RefreshToken: raw,
		RefreshExpiresAt: rexp, TokenType: "Bearer", User: u}, nil
}

type registerRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Name     string `json:"name"`
}

// POST /auth/register — always creates a customer. Roles are never accepted
// from the client; only an admin can promote a user (PATCH /admin/users/{id}/role).
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if !decode(w, r, &req) {
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	req.Name = strings.TrimSpace(req.Name)
	v := validator{}
	v.required("email", req.Email)
	v.email("email", req.Email)
	v.maxLen("email", req.Email, 254)
	v.required("name", req.Name)
	v.maxLen("name", req.Name, 100)
	v.check(len(req.Password) >= 8, "password", "must be at least 8 characters")
	v.check(len(req.Password) <= 72, "password", "must be at most 72 bytes")
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	u, err := s.store.CreateUser(r.Context(), req.Email, req.Name, hash, models.RoleCustomer)
	if errors.Is(err, store.ErrDuplicate) {
		conflict(w, r, "an account with this email already exists")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	resp, err := s.issueTokens(r, u)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, resp)
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// dummyHash is compared when the email is unknown so login timing does not
// reveal which emails have accounts.
var dummyHash, _ = auth.HashPassword("timing-equaliser-password")

// POST /auth/login
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !decode(w, r, &req) {
		return
	}
	v := validator{}
	v.required("email", req.Email)
	v.required("password", req.Password)
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	u, err := s.store.UserByEmail(r.Context(), strings.TrimSpace(req.Email))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	if err != nil {
		auth.CheckPassword(dummyHash, req.Password)
		unauthorized(w, r, "invalid email or password")
		return
	}
	if !auth.CheckPassword(u.PasswordHash, req.Password) {
		unauthorized(w, r, "invalid email or password")
		return
	}
	resp, err := s.issueTokens(r, u)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// POST /auth/refresh — rotates the refresh token: the old one is revoked.
func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req refreshRequest
	if !decode(w, r, &req) {
		return
	}
	if req.RefreshToken == "" {
		validationFailed(w, r, map[string]string{"refresh_token": "is required"})
		return
	}
	userID, err := s.store.ConsumeRefreshToken(r.Context(), auth.HashRefreshToken(req.RefreshToken))
	if errors.Is(err, store.ErrNotFound) {
		unauthorized(w, r, "invalid or expired refresh token")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	u, err := s.store.UserByID(r.Context(), userID)
	if err != nil {
		s.storeError(w, r, err, "user")
		return
	}
	resp, err := s.issueTokens(r, u)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// POST /auth/logout — revokes a refresh token.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	var req refreshRequest
	if !decode(w, r, &req) {
		return
	}
	if err := s.store.RevokeRefreshToken(r.Context(), auth.HashRefreshToken(req.RefreshToken)); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /me
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, userFrom(r.Context()))
}
