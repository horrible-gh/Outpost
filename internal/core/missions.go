package core

import (
	"fmt"
	"sort"
	"time"
)

// Guardrails are sent with every mission. They are advisory: the patroller's
// own execution environment must enforce the allowed-command list.
var Guardrails = []string{
	"Observe only. Do not change the server: no restarts, installs, file edits, account or firewall changes.",
	"Run only commands that match allowed_commands. If a check needs something else, say so in the journal instead of running it.",
	"Handle directives first, then open issues and carry_next, then the playbook instructions.",
	"Built-in baseline output is evidence, not an investigation. Do at least one justified extra check, or explain why none was useful.",
	"Report each finding separately with a stable key so repeated findings are tracked as one issue.",
	"Close an open issue only with evidence from this patrol, using resolved[].",
}

type MissionDirective struct {
	ID     string    `json:"id"`
	Title  string    `json:"title"`
	Body   string    `json:"body"`
	Expiry string    `json:"expiry"`
	Until  time.Time `json:"until,omitempty"`
}

type MissionIssue struct {
	ID          string    `json:"id"`
	Key         string    `json:"key"`
	Kind        string    `json:"kind"`
	Severity    string    `json:"severity"`
	Message     string    `json:"message"`
	ReportCount int       `json:"report_count"`
	FirstSeenAt time.Time `json:"first_seen_at"`
}

// MissionView is what a patroller receives.
type MissionView struct {
	Mission         Mission            `json:"mission"`
	PatrollerLabel  string             `json:"patroller_label,omitempty"`
	AllowedCommands []string           `json:"allowed_commands"`
	Directives      []MissionDirective `json:"directives"`
	OpenIssues      []MissionIssue     `json:"open_issues"`
	Guardrails      []string           `json:"guardrails"`
	Submit          map[string]any     `json:"submit"`
	Reused          bool               `json:"reused"`
}

// NextMission returns the patroller's open mission, issuing a new one when
// none is open. Calling it twice during one patrol is safe.
func (s *Service) NextMission(patrollerID string) (MissionView, error) {
	var out MissionView
	err := s.mutate(func() error {
		now := s.now()
		s.sweepLocked(now)
		p := s.patrollerLocked(patrollerID)
		if p == nil || !p.Enabled {
			return ErrForbidden
		}
		for i := range s.state.Missions {
			m := &s.state.Missions[i]
			if m.PatrollerID == patrollerID && m.Status == MissionOpen {
				out = s.missionViewLocked(*m)
				out.Reused = true
				return nil
			}
		}
		m := Mission{ID: s.nextID("m"), PatrollerID: patrollerID, IssuedAt: now, Status: MissionOpen, DirectiveIDs: []string{}, IssueIDs: []string{}, CarryNext: []string{}}
		deadline := 0
		for _, pb := range s.state.Playbooks {
			v := pb.Active()
			if v == nil || !contains(v.Patrollers, patrollerID) {
				continue
			}
			m.Playbooks = append(m.Playbooks, MissionPlaybook{PlaybookID: pb.ID, Name: v.Name, Version: v.Version, Instructions: v.Instructions, AllowedCommands: append([]string(nil), v.AllowedCommands...)})
			if v.DeadlineMinutes > deadline {
				deadline = v.DeadlineMinutes
			}
		}
		if m.Playbooks == nil {
			m.Playbooks = []MissionPlaybook{}
		}
		if deadline == 0 {
			deadline = defaultDeadline
		}
		m.Deadline = now.Add(time.Duration(deadline) * time.Minute)
		for _, d := range s.state.Directives {
			if d.appliesTo(patrollerID, now) {
				m.DirectiveIDs = append(m.DirectiveIDs, d.ID)
			}
		}
		for _, is := range s.state.Issues {
			if is.PatrollerID == patrollerID && is.Status == IssueOpen {
				m.IssueIDs = append(m.IssueIDs, is.ID)
			}
		}
		if last := s.lastJournalLocked(patrollerID); last != nil {
			m.CarryNext = append(m.CarryNext, last.Next...)
		}
		// A patrol that starts after its window already raised a missed-window
		// issue; starting now resolves it.
		for i := range s.state.Issues {
			is := &s.state.Issues[i]
			if is.PatrollerID == patrollerID && is.Status == IssueOpen && is.Code == "missed_window" && now.Sub(is.FirstSeenAt) < 24*time.Hour {
				is.Status, is.ClosedAt, is.ClosedBy = IssueClosed, now, &SystemActor
				is.CloseNote = "patrol started after its window"
			}
		}
		s.state.Missions = append(s.state.Missions, m)
		out = s.missionViewLocked(m)
		return nil
	})
	return out, err
}

func (s *Service) Mission(id string) (Mission, error) {
	var out Mission
	var ok bool
	s.view(func() {
		for _, m := range s.state.Missions {
			if m.ID == id {
				out, ok = m, true
			}
		}
	})
	if !ok {
		return Mission{}, notFound("mission " + id)
	}
	return out, nil
}

// MissionViewFor rebuilds the patroller-facing view of one of its missions.
func (s *Service) MissionViewFor(patrollerID, id string) (MissionView, error) {
	var out MissionView
	var found bool
	s.view(func() {
		for _, m := range s.state.Missions {
			if m.ID == id && m.PatrollerID == patrollerID {
				out, found = s.missionViewLocked(m), true
			}
		}
	})
	if !found {
		return MissionView{}, notFound("mission " + id)
	}
	return out, nil
}

func (s *Service) missionViewLocked(m Mission) MissionView {
	v := MissionView{Mission: m, Guardrails: Guardrails, Directives: []MissionDirective{}, OpenIssues: []MissionIssue{}}
	if p := s.patrollerLocked(m.PatrollerID); p != nil {
		v.PatrollerLabel = p.Label
	}
	var cmds []string
	for _, pb := range m.Playbooks {
		cmds = append(cmds, pb.AllowedCommands...)
	}
	v.AllowedCommands = cleanList(cmds)
	sort.Strings(v.AllowedCommands)
	for _, id := range m.DirectiveIDs {
		if d := s.directiveLocked(id); d != nil {
			v.Directives = append(v.Directives, MissionDirective{ID: d.ID, Title: d.Title, Body: d.Body, Expiry: d.Expiry, Until: d.Until})
		}
	}
	for _, id := range m.IssueIDs {
		if is := s.issueLocked(id); is != nil {
			v.OpenIssues = append(v.OpenIssues, MissionIssue{ID: is.ID, Key: is.Key, Kind: is.Kind, Severity: is.Severity, Message: is.Message, ReportCount: is.ReportCount, FirstSeenAt: is.FirstSeenAt})
		}
	}
	v.Submit = map[string]any{
		"method":   "POST",
		"path":     "/api/v1/journals",
		"deadline": m.Deadline,
		"body": map[string]string{
			"mission_id":         m.ID,
			"status":             "normal | warning | danger | unknown",
			"title":              "one line",
			"summary":            "optional short summary",
			"findings":           "[{key, severity: info|warning|danger, message}]",
			"resolved":           "[{issue_id, note}] for open issues this patrol showed are fixed",
			"directives_handled": "[directive id]",
			"next":               "[checks for the next patrol]",
			"markdown":           "full journal body",
			"duration_seconds":   "optional",
		},
	}
	return v
}

// Sweep applies time-based rules: expired missions, missed windows and
// directive expiry. The server calls it periodically.
func (s *Service) Sweep() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sweepLocked(s.now()) {
		return s.saveLocked()
	}
	return nil
}

// sweepThen runs the time-based rules and then fn under the lock, writing the
// state only when the sweep changed something. Read paths use it so that
// opening the dashboard does not rewrite the state file every time.
func (s *Service) sweepThen(fn func(now time.Time) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	changed := s.sweepLocked(now)
	if err := fn(now); err != nil {
		return err
	}
	if changed {
		return s.saveLocked()
	}
	return nil
}

func (s *Service) sweepLocked(now time.Time) bool {
	changed := s.expireDirectivesLocked(now)
	for i := range s.state.Missions {
		m := &s.state.Missions[i]
		if m.Status != MissionOpen || now.Before(m.Deadline) {
			continue
		}
		m.Status = MissionMissed
		changed = true
		s.openSystemIssueLocked(m.PatrollerID, "missed:mission:"+m.ID, "missed_mission", now,
			fmt.Sprintf("Mission %s was issued at %s but no journal arrived by %s.", m.ID, m.IssuedAt.Format("15:04"), m.Deadline.Format("15:04")),
			map[string]string{"mission_id": m.ID, "issued_at": m.IssuedAt.Format(time.RFC3339), "deadline": m.Deadline.Format(time.RFC3339)}, m.ID)
	}
	for _, p := range s.state.Patrollers {
		if !p.Enabled {
			continue
		}
		start, end := windowAround(p, now)
		if end.After(now) { // current window still running; look at the previous one
			start, end = start.AddDate(0, 0, -1), end.AddDate(0, 0, -1)
		}
		if !end.After(p.CreatedAt) || now.Sub(end) > 24*time.Hour {
			continue
		}
		key := "missed:window:" + start.Format("2006-01-02")
		if s.issueByKeyLocked(p.ID, key) != nil {
			continue
		}
		started := false
		for _, m := range s.state.Missions {
			if m.PatrollerID == p.ID && !m.IssuedAt.Before(start.Add(-12*time.Hour)) && !m.IssuedAt.After(end) {
				started = true
				break
			}
		}
		if started {
			continue
		}
		changed = true
		s.openSystemIssueLocked(p.ID, key, "missed_window", now,
			fmt.Sprintf("No patrol started between %s and %s.", start.Format("01-02 15:04"), end.Format("15:04")),
			map[string]string{"window_start": start.Format(time.RFC3339), "window_end": end.Format(time.RFC3339)}, "")
	}
	return changed
}

func (s *Service) openSystemIssueLocked(patrollerID, key, code string, now time.Time, message string, params map[string]string, missionID string) {
	s.state.Issues = append(s.state.Issues, Issue{
		ID: s.nextID("is"), PatrollerID: patrollerID, Key: key, Kind: IssueMissed, Severity: SeverityWarning,
		Message: message, Code: code, Params: params, Status: IssueOpen,
		FirstSeenAt: now, LastSeenAt: now, ReportCount: 1, MissionID: missionID,
	})
}
