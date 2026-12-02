package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/horrible-gh/Outpost/internal/core"
	"github.com/horrible-gh/Outpost/internal/markdown"
)

func (s *Server) routeTable() []route {
	return []route{
		// ----- discovery -----
		{Method: "GET", Path: "/api/help", Auth: authNone, Summary: "This contract.", handler: s.handleHelp},

		// ----- admin session -----
		{Method: "GET", Path: "/api/admin/setup", Auth: authNone, Summary: "Whether the administrator still has to be created.", handler: s.handleSetupState},
		{Method: "POST", Path: "/api/admin/setup", Auth: authNone, Summary: "Create the administrator with the one-time setup token from the data directory.", Body: `{"setup_token","login","password"}`, handler: s.handleSetup},
		{Method: "POST", Path: "/api/admin/login", Auth: authNone, Summary: "Sign in to the web console.", Body: `{"login","password"}`, handler: s.handleLogin},
		{Method: "POST", Path: "/api/admin/logout", Auth: authAdmin, Summary: "Sign out.", handler: s.handleLogout},
		{Method: "GET", Path: "/api/admin/me", Auth: authAdmin, Summary: "Current administrator.", handler: s.handleMe},
		{Method: "POST", Path: "/api/admin/password", Auth: authAdmin, Summary: "Change the password; ends every session.", Body: `{"current","next"}`, handler: s.handlePassword},
		{Method: "GET", Path: "/api/admin/overview", Auth: authAdmin, Summary: "Today's roster and counts. counts_only=1 skips the roster. Paged query: page, limit (max 200), summary=1 for compact roster with global roster_counts.", handler: s.handleOverview},

		{Method: "GET", Path: "/api/admin/patrollers", Auth: authAdmin, Summary: "List patrollers. Opt in to bounded pages with page=1&limit=20 (max 200); paged rows include applied playbook names and current credential expiry.", handler: s.handlePatrollers},
		{Method: "POST", Path: "/api/admin/patrollers", Auth: authAdmin, Summary: "Add a patroller.", Body: `{"id","label","window_start_minute","window_minutes"}`, handler: s.handleCreatePatroller},
		{Method: "PATCH", Path: "/api/admin/patrollers/{id}", Auth: authAdmin, Summary: "Update label, expected window or enabled.", Body: `{"label","window_start_minute","window_minutes","enabled"}`, handler: s.handleUpdatePatroller},
		{Method: "DELETE", Path: "/api/admin/patrollers/{id}", Auth: authAdmin, Summary: "Remove a patroller and revoke its credentials. History is kept.", handler: s.handleDeletePatroller},
		{Method: "POST", Path: "/api/admin/patrollers/{id}/registration", Auth: authAdmin, Summary: "Issue a one-time registration token (valid 24h).", handler: s.handleRegistration},

		{Method: "GET", Path: "/api/admin/tokens", Auth: authAdmin, Summary: "List tokens (hashes are never returned). Paged query: page, limit (max 200), kind (writer|patroller|enrollment), status (active|expired|revoked).", handler: s.handleTokens},
		{Method: "POST", Path: "/api/admin/tokens", Auth: authAdmin, Summary: "Issue a playbook-writer token. The secret is shown once.", Body: `{"name","lifetime_days"}`, handler: s.handleIssueWriter},
		{Method: "DELETE", Path: "/api/admin/tokens/{id}", Auth: authAdmin, Summary: "Revoke a token.", handler: s.handleRevokeToken},

		{Method: "POST", Path: "/api/admin/playbooks", Auth: authAdmin, Summary: "Create a playbook; applies immediately.", Body: playbookBody, handler: s.handleCreatePlaybook},
		{Method: "POST", Path: "/api/admin/playbooks/{id}/versions", Auth: authAdmin, Summary: "Save a new version; applies immediately.", Body: playbookBody, handler: s.handleSubmitVersion},
		{Method: "POST", Path: "/api/admin/playbooks/{id}/versions/{version}/approve", Auth: authAdmin, Summary: "Approve a pending draft.", Body: `{"note"}`, handler: s.handleDecide(true)},
		{Method: "POST", Path: "/api/admin/playbooks/{id}/versions/{version}/reject", Auth: authAdmin, Summary: "Reject a pending draft.", Body: `{"note"}`, handler: s.handleDecide(false)},
		{Method: "DELETE", Path: "/api/admin/playbooks/{id}", Auth: authAdmin, Summary: "Delete a playbook. Past missions keep their copy.", handler: s.handleDeletePlaybook},

		{Method: "POST", Path: "/api/admin/issues/{id}/close", Auth: authAdmin, Summary: "Close an issue.", Body: `{"note"}`, handler: s.handleCloseIssue},
		{Method: "GET", Path: "/api/admin/directives", Auth: authAdmin, Summary: "List directives. Paged query: page, limit (max 200), status (active|ended), target.", handler: s.handleDirectives},
		{Method: "POST", Path: "/api/admin/directives", Auth: authAdmin, Summary: "Leave a directive for the next missions.", Body: `{"title","body","target":"patroller id or empty for all","expiry":"once|until|manual","until":"RFC3339"}`, handler: s.handleCreateDirective},
		{Method: "POST", Path: "/api/admin/directives/{id}/end", Auth: authAdmin, Summary: "End a directive.", handler: s.handleEndDirective},
		{Method: "GET", Path: "/api/admin/missions/{id}", Auth: authAdmin, Summary: "One mission as issued.", handler: s.handleAdminMission},

		// ----- shared reads (admin or playbook writer) -----
		{Method: "GET", Path: "/api/v1/playbooks", Auth: authReader, Summary: "Legacy: all playbooks with every version. page=1&limit=20 returns compact summaries (max 200), group=pending|active|inactive; counts include all groups.", handler: s.handlePlaybooks},
		{Method: "GET", Path: "/api/v1/playbooks/{id}", Auth: authReader, Summary: "One playbook with every version; view=current returns only the active or latest version plus version_count.", handler: s.handlePlaybook},
		{Method: "GET", Path: "/api/v1/playbooks/{id}/versions", Auth: authReader, Summary: "Version metadata newest first, without instruction bodies. Query: page (default 1), limit (default 20, max 200).", handler: s.handlePlaybookVersions},
		{Method: "GET", Path: "/api/v1/playbooks/{id}/versions/{version}", Auth: authReader, Summary: "One complete playbook version, including instructions.", handler: s.handlePlaybookVersion},
		{Method: "GET", Path: "/api/v1/journals", Auth: authReader, Summary: "Journal metadata, newest first. Legacy query: patroller, status, limit (max 200), before (journal id). Paged query: page, limit (default 20), summary=1, patroller, status, from (inclusive RFC3339), until (exclusive RFC3339); cannot combine with before. total is filtered for pages.", handler: s.handleJournals},
		{Method: "GET", Path: "/api/v1/journals/{id}", Auth: authReader, Summary: "One journal with its Markdown body and a safe HTML rendering.", handler: s.handleJournal},
		{Method: "GET", Path: "/api/v1/issues", Auth: authReader, Summary: "Issues, open first. Query: patroller, status (open|closed), limit. Opt in with page=1&limit=20 (max 200), summary=1 omits journal_ids; counts reports open and closed totals for the patroller filter.", handler: s.handleIssues},

		// ----- playbook writer -----
		{Method: "POST", Path: "/api/v1/playbooks", Auth: authWriter, Summary: "Propose a new playbook. Always waits for approval.", Body: playbookBody, handler: s.handleCreatePlaybook},
		{Method: "POST", Path: "/api/v1/playbooks/{id}/drafts", Auth: authWriter, Summary: "Propose a new version. Text-only changes apply at once; allowed_commands or patrollers changes wait for approval. Send base_version = the active version you read.", Body: playbookBody, handler: s.handleSubmitVersion},

		// ----- patroller -----
		{Method: "POST", Path: "/api/v1/enroll", Auth: authNone, Summary: "Exchange a registration token for a patroller credential (shown once, valid 180 days).", Body: `{"registration_token"}`, handler: s.handleEnroll},
		{Method: "POST", Path: "/api/v1/credential/renew", Auth: authPatroller, Summary: "Replace the current credential with a new one; the old one stops working.", handler: s.handleRenew},
		{Method: "GET", Path: "/api/v1/missions/next", Auth: authPatroller, Summary: "Get the open mission or a new one: playbooks, allowed commands, directives, open issues, carry-over checks, deadline.", handler: s.handleNextMission},
		{Method: "GET", Path: "/api/v1/missions/{id}", Auth: authPatroller, Summary: "Re-read one of your missions.", handler: s.handlePatrollerMission},
		{Method: "POST", Path: "/api/v1/journals", Auth: authPatroller, MaxBody: maxBodyJournal, Summary: "Submit the journal for a mission.", Body: journalBody, handler: s.handleSubmitJournal},
	}
}

const playbookBody = `{"name","instructions":"Markdown","allowed_commands":["..."],"patrollers":["patroller id"],"deadline_minutes":60,"reason":"why this change","base_version":7}`
const journalBody = `{"mission_id","status":"normal|warning|danger|unknown","title","summary","findings":[{"key":"stable id e.g. disk:/var","severity":"info|warning|danger","message"}],"resolved":[{"issue_id","note"}],"directives_handled":["dir-1"],"next":["..."],"markdown","duration_seconds"}`

type handler = func(w http.ResponseWriter, r *http.Request, actor core.Actor, tok core.Token)

// ---------- admin session ----------

func (s *Server) handleSetupState(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	writeJSON(w, http.StatusOK, map[string]bool{"needs_setup": s.svc.NeedsSetup()})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	var req struct {
		SetupToken string `json:"setup_token"`
		Login      string `json:"login"`
		Password   string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	ip, now := clientIP(r), time.Now()
	if s.limiter.blocked(ip, now) {
		writeError(w, http.StatusTooManyRequests, "too many attempts; wait 10 minutes")
		return
	}
	if !s.svc.NeedsSetup() {
		writeError(w, http.StatusConflict, "administrator already exists")
		return
	}
	if !s.checkSetupToken(req.SetupToken) {
		s.limiter.fail(ip, now)
		writeError(w, http.StatusUnauthorized, "setup token does not match the file in the data directory")
		return
	}
	if err := s.svc.SetupAdmin(req.Login, req.Password); err != nil {
		writeServiceError(w, err)
		return
	}
	_ = removeFile(s.cfg.SetupTokenPath)
	s.limiter.reset(ip)
	writeJSON(w, http.StatusCreated, map[string]string{"login": req.Login})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	var req struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	ip, now := clientIP(r), time.Now()
	if s.limiter.blocked(ip, now) {
		writeError(w, http.StatusTooManyRequests, "too many failed sign-ins; wait 10 minutes")
		return
	}
	secret, expires, err := s.svc.Login(req.Login, req.Password)
	if err != nil {
		s.limiter.fail(ip, now)
		writeError(w, http.StatusUnauthorized, "login or password is wrong")
		return
	}
	s.limiter.reset(ip)
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: secret, Path: "/", Expires: expires, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.cfg.SecureCookies})
	writeJSON(w, http.StatusOK, map[string]any{"expires_at": expires})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = s.svc.Logout(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.cfg.SecureCookies})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, actor core.Actor, _ core.Token) {
	writeJSON(w, http.StatusOK, actor)
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	var req struct{ Current, Next string }
	if !decode(w, r, &req) {
		return
	}
	if err := s.svc.ChangePassword(req.Current, req.Next); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if s.handlePagedOverview(w, r) {
		return
	}
	ov, err := s.svc.Overview()
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

// ---------- patrollers ----------

func (s *Server) handlePatrollers(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if s.handlePagedPatrollers(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"patrollers": nonNil(s.svc.Patrollers())})
}

func (s *Server) handleCreatePatroller(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	var in core.PatrollerInput
	if !decode(w, r, &in) {
		return
	}
	p, err := s.svc.CreatePatroller(in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleUpdatePatroller(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	var in core.PatrollerInput
	if !decode(w, r, &in) {
		return
	}
	p, err := s.svc.UpdatePatroller(r.PathValue("id"), in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleDeletePatroller(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if err := s.svc.DeletePatroller(r.PathValue("id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRegistration(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	t, err := s.svc.IssueEnrollmentToken(r.PathValue("id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	t.Token.Hash = ""
	writeJSON(w, http.StatusCreated, t)
}

// ---------- tokens ----------

func (s *Server) handleTokens(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if s.handlePagedTokens(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": nonNil(s.svc.Tokens())})
}

func (s *Server) handleIssueWriter(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	var req struct {
		Name         string `json:"name"`
		LifetimeDays int    `json:"lifetime_days"`
	}
	if !decode(w, r, &req) {
		return
	}
	t, err := s.svc.IssueWriterToken(req.Name, time.Duration(req.LifetimeDays)*24*time.Hour)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	t.Token.Hash = ""
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if err := s.svc.RevokeToken(r.PathValue("id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- playbooks ----------

func (s *Server) handlePlaybooks(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if s.handlePagedPlaybooks(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"playbooks": nonNil(s.svc.Playbooks())})
}

func (s *Server) handlePlaybook(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if s.handleCurrentPlaybook(w, r) {
		return
	}
	pb, err := s.svc.Playbook(r.PathValue("id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pb)
}

func (s *Server) handleCreatePlaybook(w http.ResponseWriter, r *http.Request, actor core.Actor, _ core.Token) {
	var in core.PlaybookInput
	if !decode(w, r, &in) {
		return
	}
	res, err := s.svc.CreatePlaybook(actor, in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeSubmitResult(w, res)
}

// writeSubmitResult answers 201 when the version was applied and 202 when it
// waits for the administrator.
func writeSubmitResult(w http.ResponseWriter, res core.SubmitResult) {
	status := http.StatusCreated
	if !res.Applied {
		status = http.StatusAccepted
	}
	writeJSON(w, status, res)
}

func (s *Server) handleSubmitVersion(w http.ResponseWriter, r *http.Request, actor core.Actor, _ core.Token) {
	var in core.PlaybookInput
	if !decode(w, r, &in) {
		return
	}
	res, err := s.svc.SubmitVersion(actor, r.PathValue("id"), in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeSubmitResult(w, res)
}

func (s *Server) handleDecide(approve bool) handler {
	return func(w http.ResponseWriter, r *http.Request, actor core.Actor, _ core.Token) {
		version, err := strconv.Atoi(r.PathValue("version"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "version must be a number")
			return
		}
		var req struct {
			Note string `json:"note"`
		}
		if r.ContentLength != 0 && !decode(w, r, &req) {
			return
		}
		v, err := s.svc.DecideVersion(actor, r.PathValue("id"), version, approve, req.Note)
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

func (s *Server) handleDeletePlaybook(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if err := s.svc.DeletePlaybook(r.PathValue("id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- journals, issues, directives ----------

func (s *Server) handleJournals(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if s.handlePagedJournals(w, r) {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	list := s.svc.Journals(core.JournalFilter{PatrollerID: q.Get("patroller"), Status: q.Get("status"), Limit: limit, Before: q.Get("before")})
	writeJSON(w, http.StatusOK, map[string]any{"journals": nonNil(list), "total": s.svc.JournalCount()})
}

func (s *Server) handleJournal(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	j, err := s.svc.Journal(r.PathValue("id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		core.Journal
		HTML string `json:"html"`
	}{j, markdown.Render(j.Markdown)})
}

func (s *Server) handleIssues(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if s.handlePagedIssues(w, r) {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	writeJSON(w, http.StatusOK, map[string]any{"issues": nonNil(s.svc.Issues(core.IssueFilter{PatrollerID: q.Get("patroller"), Status: q.Get("status"), Limit: limit}))})
}

func (s *Server) handleCloseIssue(w http.ResponseWriter, r *http.Request, actor core.Actor, _ core.Token) {
	var req struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	is, err := s.svc.CloseIssue(actor, r.PathValue("id"), req.Note)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, is)
}

func (s *Server) handleDirectives(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if s.handlePagedDirectives(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"directives": nonNil(s.svc.Directives())})
}

func (s *Server) handleCreateDirective(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	var in core.DirectiveInput
	if !decode(w, r, &in) {
		return
	}
	d, err := s.svc.CreateDirective(in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, d)
}

func (s *Server) handleEndDirective(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	if err := s.svc.EndDirective(r.PathValue("id")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminMission(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	m, err := s.svc.Mission(r.PathValue("id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// ---------- patroller ----------

func (s *Server) handleEnroll(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	var req struct {
		RegistrationToken string `json:"registration_token"`
	}
	if !decode(w, r, &req) {
		return
	}
	ip, now := clientIP(r), time.Now()
	if s.limiter.blocked(ip, now) {
		writeError(w, http.StatusTooManyRequests, "too many attempts; wait 10 minutes")
		return
	}
	t, err := s.svc.Enroll(req.RegistrationToken)
	if err != nil {
		s.limiter.fail(ip, now)
		writeError(w, http.StatusUnauthorized, "registration token is invalid, used or expired; issue a new one in the web console")
		return
	}
	t.Token.Hash = ""
	writeJSON(w, http.StatusCreated, map[string]any{"patroller_id": t.Token.PatrollerID, "credential": t.Secret, "expires_at": t.Token.ExpiresAt})
}

func (s *Server) handleRenew(w http.ResponseWriter, r *http.Request, _ core.Actor, tok core.Token) {
	t, err := s.svc.RenewCredential(tok.ID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"patroller_id": t.Token.PatrollerID, "credential": t.Secret, "expires_at": t.Token.ExpiresAt})
}

func (s *Server) handleNextMission(w http.ResponseWriter, r *http.Request, actor core.Actor, _ core.Token) {
	mv, err := s.svc.NextMission(actor.ID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mv)
}

func (s *Server) handlePatrollerMission(w http.ResponseWriter, r *http.Request, actor core.Actor, _ core.Token) {
	mv, err := s.svc.MissionViewFor(actor.ID, r.PathValue("id"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mv)
}

func (s *Server) handleSubmitJournal(w http.ResponseWriter, r *http.Request, actor core.Actor, _ core.Token) {
	var in core.JournalInput
	if !decode(w, r, &in) {
		return
	}
	meta, err := s.svc.SubmitJournal(actor.ID, in)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, meta)
}

func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}
