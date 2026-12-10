package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"helpdesk-ai/internal/models"
)

func (e *env) createTicket(token, subject, body string) ticketDetail {
	e.t.Helper()
	r := e.expect(e.do("POST", "/tickets", token, map[string]string{"subject": subject, "body": body}), http.StatusCreated)
	var d ticketDetail
	r.decode(e.t, &d)
	return d
}

func (e *env) patch(token string, id int64, body map[string]any) resp {
	e.t.Helper()
	return e.do("PATCH", fmt.Sprintf("/tickets/%d", id), token, body)
}

func TestCustomerTicketIsolation(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.register("alice")
	bob, _ := e.register("bob")
	staffTok, _ := e.staff("sue")

	a := e.createTicket(alice, "Cannot log in", "I forgot my password")
	if a.Ticket.Status != models.StatusOpen || len(a.Messages) != 1 {
		t.Fatalf("created = %+v", a)
	}
	e.createTicket(bob, "Refund please", "Charged twice")

	// Staff adds an internal note.
	e.expect(e.do("POST", fmt.Sprintf("/tickets/%d/messages", a.Ticket.ID), staffTok,
		map[string]any{"body": "SECRET: customer is on legacy plan", "internal": true}), http.StatusCreated)

	// Bob cannot see, reply to, or discover Alice's ticket: 404, not 403.
	path := fmt.Sprintf("/tickets/%d", a.Ticket.ID)
	if r := e.expect(e.do("GET", path, bob, nil), http.StatusNotFound); r.errCode(t) != "not_found" {
		t.Fatal("expected not_found")
	}
	e.expect(e.do("POST", path+"/messages", bob, map[string]any{"body": "hi"}), http.StatusNotFound)

	// Bob's list only has his own ticket.
	var list pageResponse[models.Ticket]
	e.expect(e.do("GET", "/tickets", bob, nil), http.StatusOK).decode(t, &list)
	if list.Total != 1 || list.Items[0].Subject != "Refund please" {
		t.Fatalf("bob list = %+v", list)
	}

	// Alice sees her ticket but never the internal note.
	r := e.expect(e.do("GET", path, alice, nil), http.StatusOK)
	if strings.Contains(string(r.Body), "SECRET") {
		t.Fatal("internal note leaked to customer")
	}
	// Staff sees it.
	r = e.expect(e.do("GET", path, staffTok, nil), http.StatusOK)
	var d ticketDetail
	r.decode(t, &d)
	if len(d.Messages) != 2 || !d.Messages[1].Internal {
		t.Fatalf("staff view = %+v", d.Messages)
	}

	// Customers cannot write internal notes or PATCH.
	e.expect(e.do("POST", path+"/messages", alice, map[string]any{"body": "x", "internal": true}), http.StatusForbidden)
	e.expect(e.patch(alice, a.Ticket.ID, map[string]any{"status": "closed"}), http.StatusForbidden)

	// Staff cannot raise tickets; ids that do not exist are 404.
	e.expect(e.do("POST", "/tickets", staffTok, map[string]string{"subject": "s", "body": "b"}), http.StatusForbidden)
	e.expect(e.do("GET", "/tickets/999999", staffTok, nil), http.StatusNotFound)
	e.expect(e.do("GET", "/tickets/abc", staffTok, nil), http.StatusNotFound)
}

func TestCreateTicketValidation(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.register("alice")
	r := e.expect(e.do("POST", "/tickets", alice, map[string]string{"subject": " ", "body": ""}), http.StatusUnprocessableEntity)
	var b errorBody
	r.decode(t, &b)
	if b.Error.Details["subject"] == "" || b.Error.Details["body"] == "" {
		t.Fatalf("details = %v", b.Error.Details)
	}
	e.expect(e.do("POST", "/tickets", alice, map[string]string{"subject": strings.Repeat("x", 201), "body": "b"}), http.StatusUnprocessableEntity)
}

func TestStaffQueueSortsByPriority(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.register("alice")
	staffTok, staffUser := e.staff("sue")

	low := e.createTicket(alice, "low one", "b").Ticket
	urgent := e.createTicket(alice, "urgent one", "b").Ticket
	normal := e.createTicket(alice, "normal one", "b").Ticket
	high := e.createTicket(alice, "high one", "b").Ticket

	e.expect(e.patch(staffTok, low.ID, map[string]any{"priority": "low"}), http.StatusOK)
	e.expect(e.patch(staffTok, urgent.ID, map[string]any{"priority": "urgent", "category": "technical"}), http.StatusOK)
	e.expect(e.patch(staffTok, high.ID, map[string]any{"priority": "high", "assignee_id": staffUser.ID}), http.StatusOK)

	var list pageResponse[models.Ticket]
	e.expect(e.do("GET", "/tickets", staffTok, nil), http.StatusOK).decode(t, &list)
	var got []int64
	for _, tk := range list.Items {
		got = append(got, tk.ID)
	}
	want := []int64{urgent.ID, high.ID, normal.ID, low.ID}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("queue order = %v, want %v", got, want)
	}

	// Filters and pagination.
	e.expect(e.do("GET", "/tickets?category=technical", staffTok, nil), http.StatusOK).decode(t, &list)
	if list.Total != 1 || list.Items[0].ID != urgent.ID {
		t.Fatalf("category filter = %+v", list)
	}
	e.expect(e.do("GET", "/tickets?assignee=me", staffTok, nil), http.StatusOK).decode(t, &list)
	if list.Total != 1 || list.Items[0].ID != high.ID {
		t.Fatalf("assignee=me = %+v", list)
	}
	e.expect(e.do("GET", fmt.Sprintf("/tickets?assignee=%d", staffUser.ID), staffTok, nil), http.StatusOK).decode(t, &list)
	if list.Total != 1 {
		t.Fatalf("assignee=id = %+v", list)
	}
	e.expect(e.do("GET", "/tickets?assignee=none", staffTok, nil), http.StatusOK).decode(t, &list)
	if list.Total != 3 {
		t.Fatalf("assignee=none = %+v", list)
	}
	e.expect(e.do("GET", "/tickets?page=2&page_size=3", staffTok, nil), http.StatusOK).decode(t, &list)
	if list.Total != 4 || len(list.Items) != 1 || list.Items[0].ID != low.ID || list.Page != 2 {
		t.Fatalf("page 2 = %+v", list)
	}
	e.expect(e.do("GET", "/tickets?q=URGENT&priority=urgent&status=open", staffTok, nil), http.StatusOK).decode(t, &list)
	if list.Total != 1 {
		t.Fatalf("q filter = %+v", list)
	}
	e.expect(e.do("GET", "/tickets?q=100%25", staffTok, nil), http.StatusOK).decode(t, &list)
	if list.Total != 0 {
		t.Fatalf("LIKE wildcard not escaped: %+v", list)
	}
	e.expect(e.do("GET", "/tickets?status=bogus&priority=x&category=y", staffTok, nil), http.StatusUnprocessableEntity)
	e.expect(e.do("GET", "/tickets?assignee=someone", staffTok, nil), http.StatusUnprocessableEntity)
	e.expect(e.do("GET", "/tickets?page=0", staffTok, nil), http.StatusUnprocessableEntity)
}

func TestStatusRules(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.register("alice")
	staffTok, _ := e.staff("sue")
	tk := e.createTicket(alice, "Help", "please").Ticket
	msgs := fmt.Sprintf("/tickets/%d/messages", tk.ID)

	reply := func(tok string, internal bool) messageResponse {
		t.Helper()
		var mr messageResponse
		e.expect(e.do("POST", msgs, tok, map[string]any{"body": "hello", "internal": internal}), http.StatusCreated).decode(t, &mr)
		return mr
	}

	if s := reply(staffTok, true).Ticket.Status; s != models.StatusOpen {
		t.Fatalf("internal note changed status to %s", s)
	}
	if s := reply(staffTok, false).Ticket.Status; s != models.StatusWaitingCustomer {
		t.Fatalf("staff reply status = %s", s)
	}
	mr := reply(alice, false)
	if mr.Ticket.Status != models.StatusOpen || mr.Message.AuthorRole != "customer" {
		t.Fatalf("customer reply = %+v", mr)
	}

	// Invalid transition: resolved -> in_progress.
	e.expect(e.patch(staffTok, tk.ID, map[string]any{"status": "resolved"}), http.StatusOK)
	r := e.expect(e.patch(staffTok, tk.ID, map[string]any{"status": "in_progress"}), http.StatusConflict)
	if !strings.Contains(string(r.Body), "invalid status transition") {
		t.Fatalf("body = %s", r.Body)
	}
	// Customer reply re-opens a resolved ticket.
	if s := reply(alice, false).Ticket.Status; s != models.StatusOpen {
		t.Fatalf("reopen status = %s", s)
	}

	// Validation errors.
	e.expect(e.patch(staffTok, tk.ID, map[string]any{}), http.StatusUnprocessableEntity)
	e.expect(e.patch(staffTok, tk.ID, map[string]any{"status": "pending"}), http.StatusUnprocessableEntity)
	e.expect(e.patch(staffTok, tk.ID, map[string]any{"assignee_id": 1, "unassign": true}), http.StatusUnprocessableEntity)
	_, cust := e.register("notstaff")
	e.expect(e.patch(staffTok, tk.ID, map[string]any{"assignee_id": cust.ID}), http.StatusUnprocessableEntity)
	e.expect(e.patch(staffTok, tk.ID, map[string]any{"assignee_id": 999999}), http.StatusUnprocessableEntity)
	e.expect(e.patch(staffTok, tk.ID, map[string]any{"unassign": true}), http.StatusOK)
	e.expect(e.patch(staffTok, 999999, map[string]any{"status": "closed"}), http.StatusNotFound)
	e.expect(e.do("PATCH", "/tickets/x", staffTok, map[string]any{"status": "closed"}), http.StatusNotFound)
	e.expect(e.do("POST", msgs, alice, map[string]any{"body": "  "}), http.StatusUnprocessableEntity)

	// Closed is terminal: no replies, no edits.
	e.expect(e.patch(staffTok, tk.ID, map[string]any{"status": "closed"}), http.StatusOK)
	e.expect(e.do("POST", msgs, alice, map[string]any{"body": "again"}), http.StatusConflict)
	e.expect(e.patch(staffTok, tk.ID, map[string]any{"priority": "high"}), http.StatusConflict)
}
