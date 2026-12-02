package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	maxJournalMarkdown = 512 * 1024
	maxFindings        = 50
)

type JournalInput struct {
	MissionID         string       `json:"mission_id"`
	Status            string       `json:"status"`
	Title             string       `json:"title"`
	Summary           string       `json:"summary"`
	Findings          []Finding    `json:"findings"`
	Resolved          []Resolution `json:"resolved"`
	DirectivesHandled []string     `json:"directives_handled"`
	Next              []string     `json:"next"`
	Markdown          string       `json:"markdown"`
	DurationSeconds   int          `json:"duration_seconds"`
}

type Journal struct {
	JournalMeta
	Markdown string `json:"markdown"`
}

// SubmitJournal stores a patroller's journal and updates issues and directives.
func (s *Service) SubmitJournal(patrollerID string, in JournalInput) (JournalMeta, error) {
	in.Title = clip(in.Title, 160)
	in.Summary = clip(in.Summary, 1000)
	in.Markdown = strings.TrimSpace(strings.ReplaceAll(in.Markdown, "\r\n", "\n"))
	switch in.Status {
	case "normal", "warning", "danger", "unknown":
	default:
		return JournalMeta{}, invalid("status must be normal, warning, danger or unknown")
	}
	if in.Title == "" || in.Markdown == "" {
		return JournalMeta{}, invalid("title and markdown are required")
	}
	if len(in.Markdown) > maxJournalMarkdown {
		return JournalMeta{}, invalid("markdown exceeds %d bytes", maxJournalMarkdown)
	}
	if len(in.Findings) > maxFindings {
		return JournalMeta{}, invalid("at most %d findings per journal", maxFindings)
	}
	for i := range in.Findings {
		f := &in.Findings[i]
		f.Message = clip(f.Message, 500)
		f.Key = clip(strings.ToLower(f.Key), 120)
		if f.Message == "" {
			return JournalMeta{}, invalid("finding %d has no message", i+1)
		}
		switch f.Severity {
		case SeverityInfo, SeverityWarning, SeverityDanger:
		case "":
			f.Severity = SeverityWarning
		default:
			return JournalMeta{}, invalid("finding severity must be info, warning or danger")
		}
		if f.Key == "" {
			sum := sha256.Sum256([]byte(strings.ToLower(f.Message)))
			f.Key = "msg:" + hex.EncodeToString(sum[:6])
		}
		if strings.HasPrefix(f.Key, "missed:") {
			return JournalMeta{}, invalid("finding keys starting with missed: are reserved")
		}
	}
	in.Next = cleanList(in.Next)
	in.DirectivesHandled = cleanList(in.DirectivesHandled)

	var meta JournalMeta
	err := s.mutate(func() error {
		now := s.now()
		s.sweepLocked(now)
		var m *Mission
		for i := range s.state.Missions {
			if s.state.Missions[i].ID == in.MissionID {
				m = &s.state.Missions[i]
			}
		}
		if m == nil || m.PatrollerID != patrollerID {
			return notFound("mission " + in.MissionID)
		}
		if m.Status == MissionCompleted {
			return conflict("mission %s already has journal %s", m.ID, m.JournalID)
		}
		for _, r := range in.Resolved {
			is := s.issueLocked(r.IssueID)
			if is == nil || is.PatrollerID != patrollerID {
				return invalid("issue %s does not belong to this patroller", r.IssueID)
			}
			if strings.TrimSpace(r.Note) == "" {
				return invalid("resolving %s needs a note with the evidence", r.IssueID)
			}
		}
		for _, id := range in.DirectivesHandled {
			if !contains(m.DirectiveIDs, id) {
				return invalid("directive %s was not part of mission %s", id, m.ID)
			}
		}

		meta = JournalMeta{
			ID: s.nextID("j"), MissionID: m.ID, PatrollerID: patrollerID, SubmittedAt: now,
			Status: in.Status, Title: in.Title, Summary: in.Summary, Findings: in.Findings,
			Resolved: in.Resolved, DirectivesHandled: in.DirectivesHandled, Next: in.Next,
			DurationSeconds: in.DurationSeconds,
		}
		for _, pb := range m.Playbooks {
			meta.Playbooks = append(meta.Playbooks, fmt.Sprintf("%s@v%d", pb.PlaybookID, pb.Version))
		}
		meta.File = meta.ID + ".md"
		if err := s.writeJournalFile(meta, in.Markdown); err != nil {
			return err
		}

		if m.Status == MissionMissed {
			m.Late = true
			if is := s.issueByKeyLocked(patrollerID, "missed:mission:"+m.ID); is != nil && is.Status == IssueOpen {
				is.Status, is.ClosedAt, is.ClosedBy, is.CloseNote = IssueClosed, now, &SystemActor, "journal arrived late"
			}
		}
		m.Status, m.JournalID, m.CompletedAt = MissionCompleted, meta.ID, now

		for _, f := range in.Findings {
			if f.Severity == SeverityInfo {
				continue
			}
			if is := s.openIssueByKeyLocked(patrollerID, f.Key); is != nil {
				is.ReportCount++
				is.LastSeenAt, is.Message = now, f.Message
				if f.Severity == SeverityDanger {
					is.Severity = SeverityDanger
				}
				is.JournalIDs = appendCapped(is.JournalIDs, meta.ID, 20)
				continue
			}
			s.state.Issues = append(s.state.Issues, Issue{
				ID: s.nextID("is"), PatrollerID: patrollerID, Key: f.Key, Kind: IssueFinding, Severity: f.Severity,
				Message: f.Message, Status: IssueOpen, FirstSeenAt: now, LastSeenAt: now, ReportCount: 1,
				JournalIDs: []string{meta.ID},
			})
		}
		actor := Actor{Kind: "patroller", ID: patrollerID, Name: patrollerID}
		for _, r := range in.Resolved {
			is := s.issueLocked(r.IssueID)
			if is.Status == IssueOpen {
				is.Status, is.ClosedAt, is.ClosedBy, is.CloseNote = IssueClosed, now, &actor, clip(r.Note, 1000)
				is.JournalIDs = appendCapped(is.JournalIDs, meta.ID, 20)
			}
		}
		for _, id := range in.DirectivesHandled {
			if d := s.directiveLocked(id); d != nil && !d.handledBy(patrollerID) {
				d.Handled = append(d.Handled, DirectiveHandling{PatrollerID: patrollerID, JournalID: meta.ID, At: now})
			}
		}
		s.expireDirectivesLocked(now)
		s.state.Journals = append(s.state.Journals, meta)
		return nil
	})
	if err != nil && meta.File != "" {
		_ = os.Remove(filepath.Join(s.journalDir, meta.File))
	}
	return meta, err
}

func appendCapped(list []string, v string, n int) []string {
	list = append(list, v)
	if len(list) > n {
		list = list[len(list)-n:]
	}
	return list
}

// Journal files carry their metadata in a first-line comment so the
// directory stays readable and recoverable without the state file.
const journalHeaderPrefix = "<!-- outpost-journal "

func (s *Service) writeJournalFile(meta JournalMeta, markdown string) error {
	header, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	body := journalHeaderPrefix + string(header) + " -->\n\n" + markdown + "\n"
	return writeFileAtomic(filepath.Join(s.journalDir, meta.File), []byte(body))
}

type JournalFilter struct {
	PatrollerID string
	Status      string
	Limit       int
	Before      string // journal id; returns entries older than it
}

// Journals lists journal metadata, newest first.
func (s *Service) Journals(f JournalFilter) []JournalMeta {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	var out []JournalMeta
	s.view(func() {
		started := f.Before == ""
		for i := len(s.state.Journals) - 1; i >= 0 && len(out) < f.Limit; i-- {
			j := s.state.Journals[i]
			if !started {
				started = j.ID == f.Before
				continue
			}
			if f.PatrollerID != "" && j.PatrollerID != f.PatrollerID {
				continue
			}
			if f.Status != "" && j.Status != f.Status {
				continue
			}
			out = append(out, j)
		}
	})
	return out
}

func (s *Service) JournalCount() int {
	n := 0
	s.view(func() { n = len(s.state.Journals) })
	return n
}

func (s *Service) Journal(id string) (Journal, error) {
	var meta JournalMeta
	var ok bool
	s.view(func() {
		for _, j := range s.state.Journals {
			if j.ID == id {
				meta, ok = j, true
			}
		}
	})
	if !ok {
		return Journal{}, notFound("journal " + id)
	}
	data, err := os.ReadFile(filepath.Join(s.journalDir, filepath.Base(meta.File)))
	if errors.Is(err, os.ErrNotExist) {
		return Journal{JournalMeta: meta, Markdown: "(journal file is missing)"}, nil
	}
	if err != nil {
		return Journal{}, err
	}
	text := string(data)
	if strings.HasPrefix(text, journalHeaderPrefix) {
		if _, rest, found := strings.Cut(text, "\n"); found {
			text = rest
		}
	}
	return Journal{JournalMeta: meta, Markdown: strings.TrimSpace(text)}, nil
}

func (s *Service) lastJournalLocked(patrollerID string) *JournalMeta {
	for i := len(s.state.Journals) - 1; i >= 0; i-- {
		if s.state.Journals[i].PatrollerID == patrollerID {
			return &s.state.Journals[i]
		}
	}
	return nil
}

// ---------- issues ----------

type IssueFilter struct {
	PatrollerID string
	Status      string
	Limit       int
}

func (s *Service) Issues(f IssueFilter) []Issue {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 200
	}
	var out []Issue
	s.view(func() {
		for i := len(s.state.Issues) - 1; i >= 0; i-- {
			is := s.state.Issues[i]
			if f.PatrollerID != "" && is.PatrollerID != f.PatrollerID {
				continue
			}
			if f.Status != "" && is.Status != f.Status {
				continue
			}
			out = append(out, is)
		}
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Status != out[j].Status {
			return out[i].Status == IssueOpen
		}
		return out[i].LastSeenAt.After(out[j].LastSeenAt)
	})
	if len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out
}

func (s *Service) CloseIssue(admin Actor, id, note string) (Issue, error) {
	var out Issue
	err := s.mutate(func() error {
		is := s.issueLocked(id)
		if is == nil {
			return notFound("issue " + id)
		}
		if is.Status != IssueOpen {
			return conflict("issue %s is already closed", id)
		}
		a := admin
		is.Status, is.ClosedAt, is.ClosedBy, is.CloseNote = IssueClosed, s.now(), &a, clip(note, 1000)
		out = *is
		return nil
	})
	return out, err
}

func (s *Service) issueLocked(id string) *Issue {
	for i := range s.state.Issues {
		if s.state.Issues[i].ID == id {
			return &s.state.Issues[i]
		}
	}
	return nil
}

func (s *Service) issueByKeyLocked(patrollerID, key string) *Issue {
	for i := len(s.state.Issues) - 1; i >= 0; i-- {
		if s.state.Issues[i].PatrollerID == patrollerID && s.state.Issues[i].Key == key {
			return &s.state.Issues[i]
		}
	}
	return nil
}

func (s *Service) openIssueByKeyLocked(patrollerID, key string) *Issue {
	for i := range s.state.Issues {
		is := &s.state.Issues[i]
		if is.PatrollerID == patrollerID && is.Key == key && is.Status == IssueOpen {
			return is
		}
	}
	return nil
}

// ---------- overview ----------

type RosterEntry struct {
	Patroller     Patroller    `json:"patroller"`
	WindowStart   time.Time    `json:"window_start"`
	WindowEnd     time.Time    `json:"window_end"`
	State         string       `json:"state"` // done, findings, open, missed, not_started, waiting, disabled
	Mission       *Mission     `json:"mission,omitempty"`
	Journal       *JournalMeta `json:"journal,omitempty"`
	OpenIssues    int          `json:"open_issues"`
	FindingsCount int          `json:"findings_count,omitempty"`
}

type Overview struct {
	Now              time.Time     `json:"now"`
	Day              string        `json:"day"`
	Roster           []RosterEntry `json:"roster"`
	OpenIssues       int           `json:"open_issues"`
	PendingDrafts    int           `json:"pending_drafts"`
	JournalCount     int           `json:"journal_count"`
	ActiveDirectives int           `json:"active_directives"`
}

// Overview summarizes today's patrols for the dashboard.
func (s *Service) Overview() (Overview, error) {
	var out Overview
	err := s.sweepThen(func(now time.Time) error {
		midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		out = Overview{Now: now, Day: midnight.Format("2006-01-02"), JournalCount: len(s.state.Journals)}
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
		for _, p := range s.state.Patrollers {
			start := midnight.Add(time.Duration(p.WindowStart) * time.Minute)
			end := start.Add(time.Duration(p.WindowMinutes) * time.Minute)
			e := RosterEntry{Patroller: p, WindowStart: start, WindowEnd: end}
			for _, is := range s.state.Issues {
				if is.PatrollerID == p.ID && is.Status == IssueOpen {
					e.OpenIssues++
				}
			}
			// The most recent mission issued today (or within 12h before the window).
			for i := len(s.state.Missions) - 1; i >= 0; i-- {
				m := s.state.Missions[i]
				if m.PatrollerID == p.ID && !m.IssuedAt.Before(minTime(midnight, start.Add(-12*time.Hour))) {
					mc := m
					e.Mission = &mc
					break
				}
			}
			switch {
			case !p.Enabled:
				e.State = "disabled"
			case e.Mission == nil && now.Before(end):
				e.State = "waiting"
			case e.Mission == nil:
				e.State = "not_started"
			case e.Mission.Status == MissionOpen:
				e.State = "open"
			case e.Mission.Status == MissionMissed:
				e.State = "missed"
			default:
				for i := range s.state.Journals {
					if s.state.Journals[i].ID == e.Mission.JournalID {
						jc := s.state.Journals[i]
						e.Journal = &jc
					}
				}
				e.State = "done"
				if e.Journal != nil && e.Journal.Status != "normal" {
					e.State = "findings"
				}
			}
			out.Roster = append(out.Roster, e)
		}
		return nil
	})
	return out, err
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
