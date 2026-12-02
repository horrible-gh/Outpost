package core

import (
	"sort"
	"time"
)

const DefaultPageLimit = 20
const MaxPageLimit = 200

// PageRequest opts a caller into a bounded result set. Histories are never
// deleted by pagination; a page beyond the end resolves to the last page.
type PageRequest struct {
	Page  int
	Limit int
}

type PageInfo struct {
	Total   int  `json:"total"`
	Page    int  `json:"page"`
	Limit   int  `json:"limit"`
	HasMore bool `json:"has_more"`
}

type Page[T any] struct {
	PageInfo
	Items []T
}

func pageBounds(total int, req PageRequest) (PageInfo, int, int) {
	if req.Limit <= 0 {
		req.Limit = DefaultPageLimit
	}
	if req.Limit > MaxPageLimit {
		req.Limit = MaxPageLimit
	}
	if req.Page < 1 {
		req.Page = 1
	}
	last := 1
	if total > 0 {
		last = (total-1)/req.Limit + 1
	}
	if req.Page > last {
		req.Page = last
	}
	start := (req.Page - 1) * req.Limit
	end := min(start+req.Limit, total)
	return PageInfo{Total: total, Page: req.Page, Limit: req.Limit, HasMore: end < total}, start, end
}

// pageIndices sorts indexes rather than copying every historical payload. The
// state lock must remain held until the selected response rows have been copied.
func pageIndices[T any](rows []T, req PageRequest, match func(T) bool, less func(T, T) bool) (PageInfo, []int) {
	indices := make([]int, 0, len(rows))
	for i, row := range rows {
		if match == nil || match(row) {
			indices = append(indices, i)
		}
	}
	// The original position provides a deterministic tie-break for equal dates.
	sort.Slice(indices, func(i, j int) bool {
		a, b := rows[indices[i]], rows[indices[j]]
		if less(a, b) {
			return true
		}
		if less(b, a) {
			return false
		}
		return indices[i] > indices[j]
	})
	info, start, end := pageBounds(len(indices), req)
	return info, indices[start:end]
}

type JournalPageFilter struct {
	PageRequest
	PatrollerID string
	Status      string
	From        time.Time // inclusive
	Until       time.Time // exclusive
}

func (s *Service) JournalsPage(f JournalPageFilter) Page[JournalMeta] {
	out := Page[JournalMeta]{Items: []JournalMeta{}}
	s.view(func() {
		var selected []int
		out.PageInfo, selected = pageIndices(s.state.Journals, f.PageRequest, func(j JournalMeta) bool {
			return (f.PatrollerID == "" || j.PatrollerID == f.PatrollerID) &&
				(f.Status == "" || j.Status == f.Status) &&
				(f.From.IsZero() || !j.SubmittedAt.Before(f.From)) &&
				(f.Until.IsZero() || j.SubmittedAt.Before(f.Until))
		}, func(a, b JournalMeta) bool { return a.SubmittedAt.After(b.SubmittedAt) })
		for _, i := range selected {
			out.Items = append(out.Items, cloneJournalMeta(s.state.Journals[i]))
		}
	})
	return out
}

// JournalSummary is the list projection: the detailed findings, local file
// name and Markdown are only needed when a reader selects a journal.
type JournalSummary struct {
	ID              string    `json:"id"`
	MissionID       string    `json:"mission_id"`
	PatrollerID     string    `json:"patroller_id"`
	SubmittedAt     time.Time `json:"submitted_at"`
	Status          string    `json:"status"`
	Title           string    `json:"title"`
	DurationSeconds int       `json:"duration_seconds,omitempty"`
	FindingsCount   int       `json:"findings_count"`
}

func SummarizeJournal(j JournalMeta) JournalSummary {
	return JournalSummary{ID: j.ID, MissionID: j.MissionID, PatrollerID: j.PatrollerID,
		SubmittedAt: j.SubmittedAt, Status: j.Status, Title: j.Title, DurationSeconds: j.DurationSeconds, FindingsCount: len(j.Findings)}
}

func cloneJournalMeta(j JournalMeta) JournalMeta {
	j.Findings = append([]Finding(nil), j.Findings...)
	j.Resolved = append([]Resolution(nil), j.Resolved...)
	j.DirectivesHandled = append([]string(nil), j.DirectivesHandled...)
	j.Next = append([]string(nil), j.Next...)
	j.Playbooks = append([]string(nil), j.Playbooks...)
	return j
}

type IssuePage struct {
	Page[Issue]
	Counts map[string]int `json:"counts"`
}

func (s *Service) IssuesPage(req PageRequest, f IssueFilter, summary bool) IssuePage {
	out := IssuePage{Page: Page[Issue]{Items: []Issue{}}, Counts: map[string]int{IssueOpen: 0, IssueClosed: 0}}
	s.view(func() {
		for _, is := range s.state.Issues {
			if f.PatrollerID == "" || is.PatrollerID == f.PatrollerID {
				out.Counts[is.Status]++
			}
		}
		var selected []int
		out.PageInfo, selected = pageIndices(s.state.Issues, req, func(is Issue) bool {
			return (f.PatrollerID == "" || is.PatrollerID == f.PatrollerID) && (f.Status == "" || is.Status == f.Status)
		}, issueLess)
		for _, i := range selected {
			is := s.state.Issues[i]
			is.Params = cloneMap(is.Params)
			if summary {
				is.JournalIDs = nil
			} else {
				is.JournalIDs = append([]string(nil), is.JournalIDs...)
			}
			out.Items = append(out.Items, is)
		}
	})
	return out
}

func issueLess(a, b Issue) bool {
	if a.Status != b.Status {
		return a.Status == IssueOpen
	}
	if a.Status == IssueClosed && !a.ClosedAt.Equal(b.ClosedAt) {
		return a.ClosedAt.After(b.ClosedAt)
	}
	return a.LastSeenAt.After(b.LastSeenAt)
}

func cloneMap(src map[string]string) map[string]string {
	if src == nil {
		return nil
	}
	out := make(map[string]string, len(src))
	for key, value := range src {
		out[key] = value
	}
	return out
}

func (s *Service) DirectivesPage(req PageRequest, status, target string) Page[Directive] {
	out := Page[Directive]{Items: []Directive{}}
	s.view(func() {
		s.expireDirectivesLocked(s.now())
		var selected []int
		out.PageInfo, selected = pageIndices(s.state.Directives, req, func(d Directive) bool {
			return (target == "" || d.Target == target) &&
				(status == "" || (status == "active" && d.EndedAt.IsZero()) || (status == "ended" && !d.EndedAt.IsZero()))
		}, func(a, b Directive) bool { return a.CreatedAt.After(b.CreatedAt) })
		for _, i := range selected {
			d := s.state.Directives[i]
			d.Handled = append([]DirectiveHandling(nil), d.Handled...)
			out.Items = append(out.Items, d)
		}
	})
	return out
}

func (s *Service) TokensPage(req PageRequest, kind, status string) Page[Token] {
	out := Page[Token]{Items: []Token{}}
	s.view(func() {
		now := s.now()
		var selected []int
		out.PageInfo, selected = pageIndices(s.state.Tokens, req, func(t Token) bool {
			state := "active"
			if !t.RevokedAt.IsZero() {
				state = "revoked"
			} else if !t.Active(now) {
				state = "expired"
			}
			return (kind == "" || t.Kind == kind) && (status == "" || state == status)
		}, func(a, b Token) bool { return a.CreatedAt.After(b.CreatedAt) })
		for _, i := range selected {
			t := s.state.Tokens[i]
			t.Hash = ""
			out.Items = append(out.Items, t)
		}
	})
	return out
}

type PlaybookRef struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
}

type PatrollerSummary struct {
	Patroller
	Playbooks           []PlaybookRef `json:"playbooks"`
	CredentialExpiresAt *time.Time    `json:"credential_expires_at,omitempty"`
}

func (s *Service) PatrollersPage(req PageRequest) Page[PatrollerSummary] {
	out := Page[PatrollerSummary]{Items: []PatrollerSummary{}}
	s.view(func() {
		var selected []int
		out.PageInfo, selected = pageIndices(s.state.Patrollers, req, nil, func(a, b Patroller) bool { return a.ID < b.ID })
		now := s.now()
		for _, i := range selected {
			p := PatrollerSummary{Patroller: s.state.Patrollers[i], Playbooks: []PlaybookRef{}}
			for _, pb := range s.state.Playbooks {
				if v := pb.Active(); v != nil && contains(v.Patrollers, p.ID) {
					p.Playbooks = append(p.Playbooks, PlaybookRef{ID: pb.ID, Name: v.Name, Version: v.Version})
				}
			}
			for _, tok := range s.state.Tokens {
				if tok.Kind == TokenPatroller && tok.PatrollerID == p.ID && tok.Active(now) &&
					(p.CredentialExpiresAt == nil || tok.ExpiresAt.After(*p.CredentialExpiresAt)) {
					expires := tok.ExpiresAt
					p.CredentialExpiresAt = &expires
				}
			}
			out.Items = append(out.Items, p)
		}
	})
	return out
}

type PlaybookSummary struct {
	ID             string    `json:"id"`
	CreatedAt      time.Time `json:"created_at"`
	VersionCount   int       `json:"version_count"`
	Version        int       `json:"version"`
	Status         string    `json:"status"`
	Name           string    `json:"name"`
	PatrollerCount int       `json:"patroller_count"`
	Author         Actor     `json:"author"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type PlaybookPage struct {
	Page[PlaybookSummary]
	Counts map[string]int `json:"counts"`
}

func (s *Service) PlaybooksPage(req PageRequest, group string) PlaybookPage {
	out := PlaybookPage{Page: Page[PlaybookSummary]{Items: []PlaybookSummary{}}, Counts: map[string]int{"pending": 0, "active": 0, "inactive": 0}}
	s.view(func() {
		rows := []PlaybookSummary{}
		for _, pb := range s.state.Playbooks {
			makeRow := func(v PlaybookVersion) PlaybookSummary {
				return PlaybookSummary{ID: pb.ID, CreatedAt: pb.CreatedAt, VersionCount: len(pb.Versions), Version: v.Version,
					Status: v.Status, Name: v.Name, PatrollerCount: len(v.Patrollers), Author: v.Author, UpdatedAt: v.CreatedAt}
			}
			for _, v := range pb.Versions {
				if v.Status == VersionPending {
					out.Counts["pending"]++
					if group == "pending" {
						rows = append(rows, makeRow(v))
					}
				}
			}
			active := pb.Active()
			if active != nil {
				out.Counts["active"]++
				if group == "active" || group == "" {
					rows = append(rows, makeRow(*active))
				}
			} else if len(pb.Versions) > 0 {
				out.Counts["inactive"]++
				if group == "inactive" || group == "" {
					rows = append(rows, makeRow(pb.Versions[len(pb.Versions)-1]))
				}
			}
		}
		var selected []int
		out.PageInfo, selected = pageIndices(rows, req, nil, func(a, b PlaybookSummary) bool { return a.UpdatedAt.After(b.UpdatedAt) })
		for _, i := range selected {
			out.Items = append(out.Items, rows[i])
		}
	})
	return out
}

type CurrentPlaybook struct {
	Playbook
	VersionCount int `json:"version_count"`
}

// CurrentPlaybook contains just the active version, or latest version when no
// version is active. This keeps editing one book independent of history size.
func (s *Service) CurrentPlaybook(id string) (CurrentPlaybook, error) {
	var out CurrentPlaybook
	found := false
	s.view(func() {
		pb := s.playbookLocked(id)
		if pb == nil {
			return
		}
		found = true
		out = CurrentPlaybook{Playbook: Playbook{ID: pb.ID, CreatedAt: pb.CreatedAt, Versions: []PlaybookVersion{}}, VersionCount: len(pb.Versions)}
		v := pb.Active()
		if v == nil && len(pb.Versions) > 0 {
			v = &pb.Versions[len(pb.Versions)-1]
		}
		if v != nil {
			out.Versions = append(out.Versions, cloneVersion(*v))
		}
	})
	if !found {
		return out, notFound("playbook " + id)
	}
	return out, nil
}

type PlaybookVersionSummary struct {
	Version         int       `json:"version"`
	Status          string    `json:"status"`
	Name            string    `json:"name"`
	Reason          string    `json:"reason,omitempty"`
	BaseVersion     int       `json:"base_version"`
	Author          Actor     `json:"author"`
	CreatedAt       time.Time `json:"created_at"`
	ApprovalReasons []string  `json:"approval_reasons,omitempty"`
	DecidedAt       time.Time `json:"decided_at,omitempty"`
	DecidedBy       *Actor    `json:"decided_by,omitempty"`
	DecisionNote    string    `json:"decision_note,omitempty"`
}

func (s *Service) PlaybookVersionsPage(id string, req PageRequest) (Page[PlaybookVersionSummary], error) {
	out := Page[PlaybookVersionSummary]{Items: []PlaybookVersionSummary{}}
	found := false
	s.view(func() {
		pb := s.playbookLocked(id)
		if pb == nil {
			return
		}
		found = true
		var selected []int
		out.PageInfo, selected = pageIndices(pb.Versions, req, nil, func(a, b PlaybookVersion) bool { return a.Version > b.Version })
		for _, i := range selected {
			v := pb.Versions[i]
			out.Items = append(out.Items, PlaybookVersionSummary{Version: v.Version, Status: v.Status, Name: v.Name,
				Reason: v.Reason, BaseVersion: v.BaseVersion, Author: v.Author, CreatedAt: v.CreatedAt,
				ApprovalReasons: append([]string(nil), v.ApprovalReasons...), DecidedAt: v.DecidedAt, DecidedBy: v.DecidedBy, DecisionNote: v.DecisionNote})
		}
	})
	if !found {
		return out, notFound("playbook " + id)
	}
	return out, nil
}

func (s *Service) PlaybookVersion(id string, version int) (PlaybookVersion, error) {
	var out PlaybookVersion
	found := false
	s.view(func() {
		if pb := s.playbookLocked(id); pb != nil {
			for _, v := range pb.Versions {
				if v.Version == version {
					out, found = cloneVersion(v), true
					break
				}
			}
		}
	})
	if !found {
		return out, notFound("playbook version")
	}
	return out, nil
}

func cloneVersion(v PlaybookVersion) PlaybookVersion {
	v.AllowedCommands = append([]string{}, v.AllowedCommands...)
	v.Patrollers = append([]string{}, v.Patrollers...)
	v.ApprovalReasons = append([]string(nil), v.ApprovalReasons...)
	return v
}

// OverviewCounts avoids constructing the roster and its mission snapshots when
// the console only needs navigation badges.
func (s *Service) OverviewCounts() (Overview, error) {
	var out Overview
	err := s.sweepThen(func(now time.Time) error {
		out = Overview{Now: now, Day: now.Format("2006-01-02"), JournalCount: len(s.state.Journals), Roster: []RosterEntry{}}
		for _, is := range s.state.Issues {
			if is.Status == IssueOpen {
				out.OpenIssues++
			}
		}
		for _, pb := range s.state.Playbooks {
			for _, v := range pb.Versions {
				if v.Status == VersionPending {
					out.PendingDrafts++
				}
			}
		}
		for _, d := range s.state.Directives {
			if d.EndedAt.IsZero() {
				out.ActiveDirectives++
			}
		}
		return nil
	})
	return out, err
}

type OverviewPage struct {
	Overview
	PageInfo
	RosterCounts map[string]int `json:"roster_counts"`
}

func (s *Service) OverviewPage(req PageRequest, summary bool) (OverviewPage, error) {
	ov, err := s.Overview()
	out := OverviewPage{Overview: ov, RosterCounts: map[string]int{}}
	if err != nil {
		return out, err
	}
	for _, row := range ov.Roster {
		out.RosterCounts[row.State]++
	}
	// ID ordering stays stable as states change throughout the day.
	sort.Slice(ov.Roster, func(i, j int) bool { return ov.Roster[i].Patroller.ID < ov.Roster[j].Patroller.ID })
	var start, end int
	out.PageInfo, start, end = pageBounds(len(ov.Roster), req)
	out.Roster = append([]RosterEntry{}, ov.Roster[start:end]...)
	if summary {
		for i := range out.Roster {
			r := &out.Roster[i]
			if r.Mission != nil {
				m := *r.Mission
				m.Playbooks, m.DirectiveIDs, m.IssueIDs, m.CarryNext = nil, nil, nil, nil
				r.Mission = &m
			}
			if r.Journal != nil {
				j := *r.Journal
				r.FindingsCount = len(j.Findings)
				j.Summary, j.File = "", ""
				j.Findings, j.Resolved, j.DirectivesHandled, j.Next, j.Playbooks = nil, nil, nil, nil, nil
				r.Journal = &j
			}
		}
	}
	return out, nil
}
