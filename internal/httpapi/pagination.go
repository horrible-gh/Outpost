package httpapi

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/horrible-gh/Outpost/internal/core"
)

func pageRequested(q url.Values) bool         { return q.Has("page") || queryFlag(q, "summary") }
func queryFlag(q url.Values, key string) bool { return q.Get(key) == "1" || q.Get(key) == "true" }

func parsePage(w http.ResponseWriter, q url.Values) (core.PageRequest, bool) {
	out := core.PageRequest{Page: 1, Limit: core.DefaultPageLimit}
	for key, dest := range map[string]*int{"page": &out.Page, "limit": &out.Limit} {
		if !q.Has(key) {
			continue
		}
		n, err := strconv.Atoi(q.Get(key))
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, key+" must be a positive integer")
			return out, false
		}
		*dest = n
	}
	if out.Limit > core.MaxPageLimit {
		out.Limit = core.MaxPageLimit
	}
	return out, true
}

func queryChoice(w http.ResponseWriter, q url.Values, key string, choices ...string) bool {
	v := q.Get(key)
	if v == "" {
		return true
	}
	for _, choice := range choices {
		if v == choice {
			return true
		}
	}
	writeError(w, http.StatusBadRequest, "unsupported "+key)
	return false
}

func pageResponse[T any](key string, page core.Page[T]) map[string]any {
	return map[string]any{key: nonNil(page.Items), "total": page.Total, "page": page.PageInfo.Page, "limit": page.Limit, "has_more": page.HasMore}
}

func (s *Server) handlePagedJournals(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query()
	if !pageRequested(q) && !q.Has("from") && !q.Has("until") {
		return false
	}
	req, ok := parsePage(w, q)
	if !ok || !queryChoice(w, q, "status", "normal", "warning", "danger", "unknown") {
		return true
	}
	if q.Get("before") != "" {
		writeError(w, http.StatusBadRequest, "before cannot be combined with page, summary or date filters")
		return true
	}
	f := core.JournalPageFilter{PageRequest: req, PatrollerID: q.Get("patroller"), Status: q.Get("status")}
	for key, dest := range map[string]*time.Time{"from": &f.From, "until": &f.Until} {
		if value := q.Get(key); value != "" {
			parsed, err := time.Parse(time.RFC3339, value)
			if err != nil {
				writeError(w, http.StatusBadRequest, key+" must be an RFC3339 timestamp")
				return true
			}
			*dest = parsed
		}
	}
	if !f.From.IsZero() && !f.Until.IsZero() && !f.Until.After(f.From) {
		writeError(w, http.StatusBadRequest, "until must be after from")
		return true
	}
	page := s.svc.JournalsPage(f)
	body := pageResponse("journals", page)
	if queryFlag(q, "summary") {
		rows := make([]core.JournalSummary, 0, len(page.Items))
		for _, j := range page.Items {
			rows = append(rows, core.SummarizeJournal(j))
		}
		body["journals"] = rows
	}
	writeJSON(w, http.StatusOK, body)
	return true
}

func (s *Server) handlePagedIssues(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query()
	if !pageRequested(q) {
		return false
	}
	req, ok := parsePage(w, q)
	if !ok || !queryChoice(w, q, "status", "open", "closed") {
		return true
	}
	page := s.svc.IssuesPage(req, core.IssueFilter{PatrollerID: q.Get("patroller"), Status: q.Get("status")}, queryFlag(q, "summary"))
	body := pageResponse("issues", page.Page)
	body["counts"] = page.Counts
	writeJSON(w, http.StatusOK, body)
	return true
}

func (s *Server) handlePagedDirectives(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query()
	if !pageRequested(q) {
		return false
	}
	req, ok := parsePage(w, q)
	if !ok || !queryChoice(w, q, "status", "active", "ended") {
		return true
	}
	writeJSON(w, http.StatusOK, pageResponse("directives", s.svc.DirectivesPage(req, q.Get("status"), q.Get("target"))))
	return true
}

func (s *Server) handlePagedTokens(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query()
	if !pageRequested(q) {
		return false
	}
	req, ok := parsePage(w, q)
	if !ok || !queryChoice(w, q, "kind", core.TokenEnrollment, core.TokenPatroller, core.TokenWriter) ||
		!queryChoice(w, q, "status", "active", "expired", "revoked") {
		return true
	}
	writeJSON(w, http.StatusOK, pageResponse("tokens", s.svc.TokensPage(req, q.Get("kind"), q.Get("status"))))
	return true
}

func (s *Server) handlePagedPatrollers(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query()
	if !pageRequested(q) {
		return false
	}
	req, ok := parsePage(w, q)
	if !ok {
		return true
	}
	writeJSON(w, http.StatusOK, pageResponse("patrollers", s.svc.PatrollersPage(req)))
	return true
}

func (s *Server) handlePagedPlaybooks(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query()
	if !pageRequested(q) {
		return false
	}
	req, ok := parsePage(w, q)
	if !ok || !queryChoice(w, q, "group", "pending", "active", "inactive") {
		return true
	}
	page := s.svc.PlaybooksPage(req, q.Get("group"))
	body := pageResponse("playbooks", page.Page)
	body["counts"] = page.Counts
	writeJSON(w, http.StatusOK, body)
	return true
}

func (s *Server) handleCurrentPlaybook(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Query().Get("view") != "current" {
		return false
	}
	pb, err := s.svc.CurrentPlaybook(r.PathValue("id"))
	if err != nil {
		writeServiceError(w, err)
	} else {
		writeJSON(w, http.StatusOK, pb)
	}
	return true
}

func (s *Server) handlePlaybookVersions(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	req, ok := parsePage(w, r.URL.Query())
	if !ok {
		return
	}
	page, err := s.svc.PlaybookVersionsPage(r.PathValue("id"), req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pageResponse("versions", page))
}

func (s *Server) handlePlaybookVersion(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	version, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || version < 1 {
		writeError(w, http.StatusBadRequest, "version must be a positive integer")
		return
	}
	v, err := s.svc.PlaybookVersion(r.PathValue("id"), version)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handlePagedOverview(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query()
	if queryFlag(q, "counts_only") {
		ov, err := s.svc.OverviewCounts()
		if err != nil {
			writeServiceError(w, err)
		} else {
			writeJSON(w, http.StatusOK, ov)
		}
		return true
	}
	if !pageRequested(q) {
		return false
	}
	req, ok := parsePage(w, q)
	if !ok {
		return true
	}
	ov, err := s.svc.OverviewPage(req, queryFlag(q, "summary"))
	if err != nil {
		writeServiceError(w, err)
	} else {
		writeJSON(w, http.StatusOK, ov)
	}
	return true
}
