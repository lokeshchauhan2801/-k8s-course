package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"helpdesk-ai/internal/auth"
	"helpdesk-ai/internal/models"
	"helpdesk-ai/internal/store"
	"helpdesk-ai/internal/testutil"
)

func init() { auth.BcryptCost = bcrypt.MinCost }

type env struct {
	t     *testing.T
	srv   *httptest.Server
	store *store.Store
	admin string // admin access token
}

var emailSeq atomic.Int64

func newEnv(t *testing.T, opts ...func(*Options)) *env {
	t.Helper()
	pool := testutil.NewDB(t)
	st := store.New(pool)
	o := Options{Store: st, Tokens: auth.NewManager("test-secret", time.Minute, time.Hour)}
	for _, f := range opts {
		f(&o)
	}
	s := New(o)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	e := &env{t: t, srv: srv, store: st}

	hash, _ := auth.HashPassword("admin-password")
	if _, _, err := st.EnsureAdmin(context.Background(), "admin@test.local", "Admin", hash); err != nil {
		t.Fatal(err)
	}
	e.admin = e.login("admin@test.local", "admin-password")
	return e
}

type resp struct {
	Status int
	Body   []byte
	Header http.Header
}

func (r resp) decode(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("decode %s: %v", r.Body, err)
	}
}

func (r resp) errCode(t *testing.T) string {
	t.Helper()
	var b errorBody
	r.decode(t, &b)
	return b.Error.Code
}

func (e *env) do(method, path, token string, body any) resp {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		if s, ok := body.(string); ok {
			rdr = bytes.NewBufferString(s)
		} else {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rdr)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{Status: res.StatusCode, Body: b, Header: res.Header}
}

func (e *env) expect(r resp, status int) resp {
	e.t.Helper()
	if r.Status != status {
		e.t.Fatalf("status = %d, want %d; body: %s", r.Status, status, r.Body)
	}
	return r
}

// register creates a customer and returns its token and user.
func (e *env) register(name string) (string, models.User) {
	e.t.Helper()
	email := fmt.Sprintf("%s%d@example.com", name, emailSeq.Add(1))
	r := e.expect(e.do("POST", "/auth/register", "", map[string]string{
		"email": email, "password": "password123", "name": name,
	}), http.StatusCreated)
	var tr tokenResponse
	r.decode(e.t, &tr)
	return tr.AccessToken, tr.User
}

func (e *env) login(email, password string) string {
	e.t.Helper()
	r := e.expect(e.do("POST", "/auth/login", "", map[string]string{"email": email, "password": password}), http.StatusOK)
	var tr tokenResponse
	r.decode(e.t, &tr)
	return tr.AccessToken
}

// staff registers a user and has the admin promote it to staff.
func (e *env) staff(name string) (string, models.User) {
	e.t.Helper()
	tok, u := e.register(name)
	e.expect(e.do("PATCH", fmt.Sprintf("/admin/users/%d/role", u.ID), e.admin, map[string]string{"role": "staff"}), http.StatusOK)
	u.Role = models.RoleStaff
	return tok, u
}

func jsonDecode(res *http.Response, v any) error {
	return json.NewDecoder(res.Body).Decode(v)
}
