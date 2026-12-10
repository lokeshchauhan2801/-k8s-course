package api

import (
	"net/http"

	"helpdesk-ai/internal/models"
)

// GET /admin/users?role=&page=&page_size=
func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	v := validator{}
	p := parsePage(r, v)
	role := r.URL.Query().Get("role")
	if role != "" {
		v.oneOf("role", role, models.RoleCustomer, models.RoleStaff, models.RoleAdmin)
	}
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	users, total, err := s.store.ListUsers(r.Context(), role, p.Size, p.offset())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pageResponse[models.User]{Items: users, Page: p.Page, PageSize: p.Size, Total: total})
}

type roleRequest struct {
	Role string `json:"role"`
}

// PATCH /admin/users/{id}/role — the only way to make a user staff.
// Admins can switch users between customer and staff; the admin role itself
// is not granted through the API, and admins cannot demote themselves.
func (s *Server) handleSetRole(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w, r, "user")
		return
	}
	var req roleRequest
	if !decode(w, r, &req) {
		return
	}
	v := validator{}
	v.oneOf("role", req.Role, models.RoleCustomer, models.RoleStaff)
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	target, err := s.store.UserByID(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err, "user")
		return
	}
	if target.Role == models.RoleAdmin {
		conflict(w, r, "admin accounts cannot be changed through the API")
		return
	}
	u, err := s.store.SetUserRole(r.Context(), id, req.Role)
	if err != nil {
		s.storeError(w, r, err, "user")
		return
	}
	writeJSON(w, http.StatusOK, u)
}
