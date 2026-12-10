package api

import (
	"fmt"
	"net/http"
	"testing"

	"helpdesk-ai/internal/models"
)

func TestKnowledgeBase(t *testing.T) {
	e := newEnv(t)
	cust, _ := e.register("alice")
	staffTok, _ := e.staff("sue")

	// Customers cannot write.
	e.expect(e.do("POST", "/kb", cust, map[string]any{"title": "t", "body": "b"}), http.StatusForbidden)

	var refund, reset models.KBArticle
	e.expect(e.do("POST", "/kb", staffTok, map[string]any{
		"title": "Refunds for duplicate charges",
		"body":  "If your card was charged twice, the duplicate payment is refunded within 5 business days.",
		"tags":  []string{" Billing ", "refund"},
	}), http.StatusCreated).decode(t, &refund)
	e.expect(e.do("POST", "/kb", staffTok, map[string]any{
		"title": "Reset your password",
		"body":  "Use the Forgot password link on the sign-in page to get a reset email.",
	}), http.StatusCreated).decode(t, &reset)
	if refund.Tags[0] != "billing" || len(reset.Tags) != 0 {
		t.Fatalf("tags = %v %v", refund.Tags, reset.Tags)
	}
	e.expect(e.do("POST", "/kb", staffTok, map[string]any{"title": "", "body": "", "tags": []string{""}}), http.StatusUnprocessableEntity)

	// Full-text search: stemming ("charges" ~ "charged") and ranking.
	var res pageResponse[models.KBArticle]
	e.expect(e.do("GET", "/kb?q=charged+twice", cust, nil), http.StatusOK).decode(t, &res)
	if len(res.Items) != 1 || res.Items[0].ID != refund.ID || res.Items[0].Snippet == "" {
		t.Fatalf("search = %+v", res)
	}
	// Natural-language questions fall back to OR matching.
	e.expect(e.do("GET", "/kb?q=how+do+I+reset+my+forgotten+password+quickly", cust, nil), http.StatusOK).decode(t, &res)
	if len(res.Items) == 0 || res.Items[0].ID != reset.ID {
		t.Fatalf("loose search = %+v", res)
	}
	e.expect(e.do("GET", "/kb?q=kubernetes", cust, nil), http.StatusOK).decode(t, &res)
	if len(res.Items) != 0 {
		t.Fatalf("expected no results: %+v", res)
	}

	// List, get, update, delete.
	e.expect(e.do("GET", "/kb?page_size=1", cust, nil), http.StatusOK).decode(t, &res)
	if res.Total != 2 || len(res.Items) != 1 {
		t.Fatalf("list = %+v", res)
	}
	var got models.KBArticle
	e.expect(e.do("GET", fmt.Sprintf("/kb/%d", reset.ID), cust, nil), http.StatusOK).decode(t, &got)
	if got.Body == "" {
		t.Fatal("body missing")
	}
	e.expect(e.do("PUT", fmt.Sprintf("/kb/%d", reset.ID), staffTok, map[string]any{
		"title": "Reset your password", "body": "Click Forgot password. Links expire after 1 hour.",
	}), http.StatusOK)
	e.expect(e.do("GET", "/kb?q=expire", cust, nil), http.StatusOK).decode(t, &res)
	if len(res.Items) != 1 {
		t.Fatalf("updated article not searchable: %+v", res)
	}
	e.expect(e.do("PUT", "/kb/999999", staffTok, map[string]any{"title": "t", "body": "b"}), http.StatusNotFound)
	e.expect(e.do("PUT", fmt.Sprintf("/kb/%d", reset.ID), staffTok, map[string]any{"title": ""}), http.StatusUnprocessableEntity)
	e.expect(e.do("DELETE", fmt.Sprintf("/kb/%d", reset.ID), staffTok, nil), http.StatusNoContent)
	e.expect(e.do("DELETE", fmt.Sprintf("/kb/%d", reset.ID), staffTok, nil), http.StatusNotFound)
	e.expect(e.do("GET", fmt.Sprintf("/kb/%d", reset.ID), cust, nil), http.StatusNotFound)
	e.expect(e.do("GET", "/kb/x", cust, nil), http.StatusNotFound)
	e.expect(e.do("PUT", "/kb/x", staffTok, map[string]any{}), http.StatusNotFound)
	e.expect(e.do("DELETE", "/kb/x", staffTok, nil), http.StatusNotFound)
}
