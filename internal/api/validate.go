package api

import (
	"fmt"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"unicode/utf8"
)

// validator collects field errors so a client sees every problem at once.
type validator map[string]string

func (v validator) check(ok bool, field, msg string) {
	if !ok {
		if _, exists := v[field]; !exists {
			v[field] = msg
		}
	}
}

func (v validator) required(field, value string) {
	v.check(strings.TrimSpace(value) != "", field, "is required")
}

func (v validator) maxLen(field, value string, n int) {
	v.check(utf8.RuneCountInString(value) <= n, field, fmt.Sprintf("must be at most %d characters", n))
}

func (v validator) email(field, value string) {
	addr, err := mail.ParseAddress(value)
	v.check(err == nil && addr.Address == value && strings.Contains(value, "."), field, "must be a valid email address")
}

func (v validator) oneOf(field, value string, allowed ...string) {
	for _, a := range allowed {
		if value == a {
			return
		}
	}
	v.check(false, field, "must be one of: "+strings.Join(allowed, ", "))
}

func (v validator) ok() bool { return len(v) == 0 }

// pathID parses a positive integer path parameter.
func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

// pagination reads ?page=&page_size= with sane defaults and limits.
type page struct {
	Page, Size int
}

func (p page) offset() int { return (p.Page - 1) * p.Size }

func parsePage(r *http.Request, v validator) page {
	p := page{Page: 1, Size: 20}
	q := r.URL.Query()
	if s := q.Get("page"); s != "" {
		n, err := strconv.Atoi(s)
		v.check(err == nil && n >= 1 && n <= 100000, "page", "must be a positive integer")
		if err == nil && n >= 1 {
			p.Page = n
		}
	}
	if s := q.Get("page_size"); s != "" {
		n, err := strconv.Atoi(s)
		v.check(err == nil && n >= 1 && n <= 100, "page_size", "must be between 1 and 100")
		if err == nil && n >= 1 && n <= 100 {
			p.Size = n
		}
	}
	return p
}

type pageResponse[T any] struct {
	Items    []T `json:"items"`
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
	Total    int `json:"total"`
}
