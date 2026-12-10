package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"helpdesk-ai/internal/models"
)

func TestRegisterAlwaysCreatesCustomer(t *testing.T) {
	e := newEnv(t)
	// Even if a client tries to smuggle a role, the unknown field is rejected.
	r := e.do("POST", "/auth/register", "", map[string]string{
		"email": "eve@example.com", "password": "password123", "name": "Eve", "role": "admin",
	})
	e.expect(r, http.StatusBadRequest)

	r = e.expect(e.do("POST", "/auth/register", "", map[string]string{
		"email": "Eve@Example.com", "password": "password123", "name": "Eve",
	}), http.StatusCreated)
	var tr tokenResponse
	r.decode(t, &tr)
	if tr.User.Role != models.RoleCustomer || tr.User.Email != "eve@example.com" {
		t.Fatalf("user = %+v", tr.User)
	}
	if tr.AccessToken == "" || tr.RefreshToken == "" || tr.TokenType != "Bearer" {
		t.Fatalf("tokens missing: %+v", tr)
	}
	if strings.Contains(string(r.Body), "password") {
		t.Fatal("password hash leaked in response")
	}

	// Duplicate email (case-insensitive) is a conflict.
	r = e.do("POST", "/auth/register", "", map[string]string{
		"email": "EVE@example.com", "password": "password123", "name": "Eve",
	})
	e.expect(r, http.StatusConflict)
}

func TestRegisterValidation(t *testing.T) {
	e := newEnv(t)
	r := e.expect(e.do("POST", "/auth/register", "", map[string]string{
		"email": "not-an-email", "password": "short", "name": "",
	}), http.StatusUnprocessableEntity)
	var b errorBody
	r.decode(t, &b)
	if b.Error.Code != "validation_failed" {
		t.Fatalf("code = %s", b.Error.Code)
	}
	for _, f := range []string{"email", "password", "name"} {
		if b.Error.Details[f] == "" {
			t.Errorf("missing detail for %s: %v", f, b.Error.Details)
		}
	}
	e.expect(e.do("POST", "/auth/register", "", "{bad json"), http.StatusBadRequest)
	e.expect(e.do("POST", "/auth/register", "", `{"email":"a@b.co"} {"x":1}`), http.StatusBadRequest)
	e.expect(e.do("POST", "/auth/register", "", ""), http.StatusBadRequest)
}

func TestLoginRefreshMe(t *testing.T) {
	e := newEnv(t)
	e.expect(e.do("POST", "/auth/register", "", map[string]string{
		"email": "sam@example.com", "password": "password123", "name": "Sam",
	}), http.StatusCreated)

	e.expect(e.do("POST", "/auth/login", "", map[string]string{"email": "sam@example.com", "password": "wrong-pass"}), http.StatusUnauthorized)
	e.expect(e.do("POST", "/auth/login", "", map[string]string{"email": "nobody@example.com", "password": "password123"}), http.StatusUnauthorized)
	e.expect(e.do("POST", "/auth/login", "", map[string]string{"email": "", "password": ""}), http.StatusUnprocessableEntity)

	r := e.expect(e.do("POST", "/auth/login", "", map[string]string{"email": "SAM@example.com", "password": "password123"}), http.StatusOK)
	var tr tokenResponse
	r.decode(t, &tr)

	r = e.expect(e.do("GET", "/me", tr.AccessToken, nil), http.StatusOK)
	var me models.User
	r.decode(t, &me)
	if me.Email != "sam@example.com" || me.Role != "customer" {
		t.Fatalf("me = %+v", me)
	}

	// Refresh rotates: the new pair works, the old refresh token does not.
	r = e.expect(e.do("POST", "/auth/refresh", "", map[string]string{"refresh_token": tr.RefreshToken}), http.StatusOK)
	var tr2 tokenResponse
	r.decode(t, &tr2)
	if tr2.RefreshToken == tr.RefreshToken {
		t.Fatal("refresh token not rotated")
	}
	e.expect(e.do("POST", "/auth/refresh", "", map[string]string{"refresh_token": tr.RefreshToken}), http.StatusUnauthorized)
	e.expect(e.do("POST", "/auth/refresh", "", map[string]string{"refresh_token": ""}), http.StatusUnprocessableEntity)

	// Logout revokes the refresh token.
	e.expect(e.do("POST", "/auth/logout", "", map[string]string{"refresh_token": tr2.RefreshToken}), http.StatusNoContent)
	e.expect(e.do("POST", "/auth/refresh", "", map[string]string{"refresh_token": tr2.RefreshToken}), http.StatusUnauthorized)
}

func TestAuthRequired(t *testing.T) {
	e := newEnv(t)
	r := e.expect(e.do("GET", "/me", "", nil), http.StatusUnauthorized)
	if r.errCode(t) != "unauthorized" {
		t.Fatal("wrong error code")
	}
	e.expect(e.do("GET", "/me", "garbage", nil), http.StatusUnauthorized)
}

func TestOnlyAdminCanPromote(t *testing.T) {
	e := newEnv(t)
	custTok, cust := e.register("carol")
	_, other := e.register("dave")

	// A customer cannot promote anyone, including themselves.
	e.expect(e.do("PATCH", fmt.Sprintf("/admin/users/%d/role", cust.ID), custTok, map[string]string{"role": "staff"}), http.StatusForbidden)
	e.expect(e.do("GET", "/admin/users", custTok, nil), http.StatusForbidden)

	// Admin promotes dave to staff.
	r := e.expect(e.do("PATCH", fmt.Sprintf("/admin/users/%d/role", other.ID), e.admin, map[string]string{"role": "staff"}), http.StatusOK)
	var u models.User
	r.decode(t, &u)
	if u.Role != models.RoleStaff {
		t.Fatalf("role = %s", u.Role)
	}

	// Staff still cannot promote.
	staffTok := e.login(other.Email, "password123")
	e.expect(e.do("PATCH", fmt.Sprintf("/admin/users/%d/role", cust.ID), staffTok, map[string]string{"role": "staff"}), http.StatusForbidden)

	// The admin role cannot be granted, admins cannot be changed, bad ids 404.
	e.expect(e.do("PATCH", fmt.Sprintf("/admin/users/%d/role", cust.ID), e.admin, map[string]string{"role": "admin"}), http.StatusUnprocessableEntity)
	var admin models.User
	e.expect(e.do("GET", "/me", e.admin, nil), http.StatusOK).decode(t, &admin)
	e.expect(e.do("PATCH", fmt.Sprintf("/admin/users/%d/role", admin.ID), e.admin, map[string]string{"role": "customer"}), http.StatusConflict)
	e.expect(e.do("PATCH", "/admin/users/999999/role", e.admin, map[string]string{"role": "staff"}), http.StatusNotFound)
	e.expect(e.do("PATCH", "/admin/users/abc/role", e.admin, map[string]string{"role": "staff"}), http.StatusNotFound)

	// Admin can list users and filter by role.
	var list pageResponse[models.User]
	e.expect(e.do("GET", "/admin/users?role=staff", e.admin, nil), http.StatusOK).decode(t, &list)
	if list.Total != 1 || list.Items[0].ID != other.ID {
		t.Fatalf("staff list = %+v", list)
	}
	e.expect(e.do("GET", "/admin/users?role=wizard", e.admin, nil), http.StatusUnprocessableEntity)
	e.expect(e.do("GET", "/admin/users?page_size=1000", e.admin, nil), http.StatusUnprocessableEntity)
}

func TestUnknownRoute(t *testing.T) {
	e := newEnv(t)
	r := e.expect(e.do("GET", "/nope", "", nil), http.StatusNotFound)
	if r.errCode(t) != "not_found" || r.Header.Get("X-Request-ID") == "" {
		t.Fatalf("body=%s headers=%v", r.Body, r.Header)
	}
}
