package api

import (
	"net/http"
	"strings"

	"helpdesk-ai/internal/models"
)

type kbRequest struct {
	Title string   `json:"title"`
	Body  string   `json:"body"`
	Tags  []string `json:"tags"`
}

func (req *kbRequest) validate() validator {
	req.Title = strings.TrimSpace(req.Title)
	req.Body = strings.TrimSpace(req.Body)
	v := validator{}
	v.required("title", req.Title)
	v.maxLen("title", req.Title, 200)
	v.required("body", req.Body)
	v.maxLen("body", req.Body, 50000)
	v.check(len(req.Tags) <= 20, "tags", "at most 20 tags")
	clean := make([]string, 0, len(req.Tags))
	for _, t := range req.Tags {
		t = strings.ToLower(strings.TrimSpace(t))
		v.check(t != "" && len(t) <= 40, "tags", "tags must be 1-40 characters")
		clean = append(clean, t)
	}
	req.Tags = clean
	return v
}

// GET /kb?q=&page=&page_size= — list, or full-text search when q is set.
func (s *Server) handleListKB(w http.ResponseWriter, r *http.Request) {
	v := validator{}
	p := parsePage(r, v)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	v.maxLen("q", q, 200)
	if !v.ok() {
		validationFailed(w, r, v)
		return
	}
	if q != "" {
		res, err := s.store.SearchKB(r.Context(), q, p.Size)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, pageResponse[models.KBArticle]{Items: res, Page: 1, PageSize: p.Size, Total: len(res)})
		return
	}
	items, total, err := s.store.ListKBArticles(r.Context(), p.Size, p.offset())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pageResponse[models.KBArticle]{Items: items, Page: p.Page, PageSize: p.Size, Total: total})
}

// GET /kb/{id}
func (s *Server) handleGetKB(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w, r, "article")
		return
	}
	a, err := s.store.KBArticleByID(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err, "article")
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// POST /kb (staff)
func (s *Server) handleCreateKB(w http.ResponseWriter, r *http.Request) {
	var req kbRequest
	if !decode(w, r, &req) {
		return
	}
	if v := req.validate(); !v.ok() {
		validationFailed(w, r, v)
		return
	}
	u := userFrom(r.Context())
	a, err := s.store.CreateKBArticle(r.Context(), req.Title, req.Body, req.Tags, &u.ID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

// PUT /kb/{id} (staff)
func (s *Server) handleUpdateKB(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w, r, "article")
		return
	}
	var req kbRequest
	if !decode(w, r, &req) {
		return
	}
	if v := req.validate(); !v.ok() {
		validationFailed(w, r, v)
		return
	}
	a, err := s.store.UpdateKBArticle(r.Context(), id, req.Title, req.Body, req.Tags)
	if err != nil {
		s.storeError(w, r, err, "article")
		return
	}
	writeJSON(w, http.StatusOK, a)
}

// DELETE /kb/{id} (staff)
func (s *Server) handleDeleteKB(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w, r, "article")
		return
	}
	if err := s.store.DeleteKBArticle(r.Context(), id); err != nil {
		s.storeError(w, r, err, "article")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
