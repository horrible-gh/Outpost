// Package core holds Outpost's domain model: patrollers, credentials,
// playbooks, missions, journals, issues and directives. All state lives in
// one JSON document guarded by a single mutex; journal bodies are stored as
// Markdown files next to it. The expected scale is a handful of patrollers
// reporting once a day, which keeps this comfortably within a Raspberry Pi
// Zero 2 W's budget.
package core

import "time"

// Actor identifies who performed an action.
type Actor struct {
	Kind string `json:"kind"` // admin, writer, patroller, system
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

var SystemActor = Actor{Kind: "system", Name: "outpost"}

type AdminAccount struct {
	Login        string    `json:"login"`
	PasswordHash string    `json:"password_hash"`
	Salt         string    `json:"salt"`
	Iterations   int       `json:"iterations"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type Session struct {
	TokenHash string    `json:"token_hash"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Patroller is one server whose AI patrol reports to Outpost. Outpost does not
// schedule patrols; the expected window is used only to detect missed ones.
type Patroller struct {
	ID            string    `json:"id"`
	Label         string    `json:"label,omitempty"`
	WindowStart   int       `json:"window_start_minute"` // minutes after local midnight
	WindowMinutes int       `json:"window_minutes"`
	Enabled       bool      `json:"enabled"`
	CreatedAt     time.Time `json:"created_at"`
	LastSeenAt    time.Time `json:"last_seen_at,omitempty"`
}

const (
	TokenEnrollment = "enrollment"
	TokenPatroller  = "patroller"
	TokenWriter     = "writer"
)

type Token struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`
	PatrollerID string    `json:"patroller_id,omitempty"`
	Hash        string    `json:"hash"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	LastUsedAt  time.Time `json:"last_used_at,omitempty"`
	RevokedAt   time.Time `json:"revoked_at,omitempty"`
}

func (t Token) Active(now time.Time) bool {
	return t.RevokedAt.IsZero() && now.Before(t.ExpiresAt)
}

const (
	VersionActive     = "active"
	VersionPending    = "pending"
	VersionRejected   = "rejected"
	VersionSuperseded = "superseded"
)

type PlaybookVersion struct {
	Version         int       `json:"version"`
	Status          string    `json:"status"`
	Name            string    `json:"name"`
	Instructions    string    `json:"instructions"`
	AllowedCommands []string  `json:"allowed_commands"`
	Patrollers      []string  `json:"patrollers"`
	DeadlineMinutes int       `json:"deadline_minutes"`
	Reason          string    `json:"reason,omitempty"`
	BaseVersion     int       `json:"base_version"` // active version the draft was written against; 0 = none was active
	Author          Actor     `json:"author"`
	CreatedAt       time.Time `json:"created_at"`
	ApprovalReasons []string  `json:"approval_reasons,omitempty"`
	DecidedAt       time.Time `json:"decided_at,omitempty"`
	DecidedBy       *Actor    `json:"decided_by,omitempty"`
	DecisionNote    string    `json:"decision_note,omitempty"`
}

type Playbook struct {
	ID        string            `json:"id"`
	CreatedAt time.Time         `json:"created_at"`
	Versions  []PlaybookVersion `json:"versions"`
}

// Active returns the currently applied version, if any.
func (p *Playbook) Active() *PlaybookVersion {
	for i := range p.Versions {
		if p.Versions[i].Status == VersionActive {
			return &p.Versions[i]
		}
	}
	return nil
}

const (
	MissionOpen      = "open"
	MissionCompleted = "completed"
	MissionMissed    = "missed"
)

type MissionPlaybook struct {
	PlaybookID      string   `json:"playbook_id"`
	Name            string   `json:"name"`
	Version         int      `json:"version"`
	Instructions    string   `json:"instructions"`
	AllowedCommands []string `json:"allowed_commands"`
}

type Mission struct {
	ID           string            `json:"id"`
	PatrollerID  string            `json:"patroller_id"`
	IssuedAt     time.Time         `json:"issued_at"`
	Deadline     time.Time         `json:"deadline"`
	Status       string            `json:"status"`
	JournalID    string            `json:"journal_id,omitempty"`
	CompletedAt  time.Time         `json:"completed_at,omitempty"`
	Late         bool              `json:"late,omitempty"`
	Playbooks    []MissionPlaybook `json:"playbooks"`
	DirectiveIDs []string          `json:"directive_ids"`
	IssueIDs     []string          `json:"issue_ids"`
	CarryNext    []string          `json:"carry_next"`
}

const (
	IssueOpen   = "open"
	IssueClosed = "closed"

	IssueFinding = "finding"
	IssueMissed  = "missed"

	SeverityInfo    = "info"
	SeverityWarning = "warning"
	SeverityDanger  = "danger"
)

type Issue struct {
	ID          string `json:"id"`
	PatrollerID string `json:"patroller_id"`
	Key         string `json:"key"`
	Kind        string `json:"kind"`
	Severity    string `json:"severity"`
	Message     string `json:"message"`
	// Code and Params describe system-generated issues so the UI can show
	// them in the reader's language. Findings written by patrollers have no code.
	Code        string            `json:"code,omitempty"`
	Params      map[string]string `json:"params,omitempty"`
	Status      string            `json:"status"`
	FirstSeenAt time.Time         `json:"first_seen_at"`
	LastSeenAt  time.Time         `json:"last_seen_at"`
	ReportCount int               `json:"report_count"`
	JournalIDs  []string          `json:"journal_ids,omitempty"`
	MissionID   string            `json:"mission_id,omitempty"`
	ClosedAt    time.Time         `json:"closed_at,omitempty"`
	ClosedBy    *Actor            `json:"closed_by,omitempty"`
	CloseNote   string            `json:"close_note,omitempty"`
}

const (
	ExpireOnce   = "once"
	ExpireUntil  = "until"
	ExpireManual = "manual"
)

type DirectiveHandling struct {
	PatrollerID string    `json:"patroller_id"`
	JournalID   string    `json:"journal_id"`
	At          time.Time `json:"at"`
}

type Directive struct {
	ID        string              `json:"id"`
	Title     string              `json:"title"`
	Body      string              `json:"body"`
	Target    string              `json:"target,omitempty"` // empty = all patrollers
	Expiry    string              `json:"expiry"`
	Until     time.Time           `json:"until,omitempty"`
	CreatedAt time.Time           `json:"created_at"`
	EndedAt   time.Time           `json:"ended_at,omitempty"`
	Handled   []DirectiveHandling `json:"handled,omitempty"`
}

type Finding struct {
	Key      string `json:"key,omitempty"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

type Resolution struct {
	IssueID string `json:"issue_id"`
	Note    string `json:"note"`
}

// JournalMeta is the indexed part of a journal; the Markdown body lives in a file.
type JournalMeta struct {
	ID                string       `json:"id"`
	MissionID         string       `json:"mission_id"`
	PatrollerID       string       `json:"patroller_id"`
	SubmittedAt       time.Time    `json:"submitted_at"`
	Status            string       `json:"status"`
	Title             string       `json:"title"`
	Summary           string       `json:"summary,omitempty"`
	Findings          []Finding    `json:"findings,omitempty"`
	Resolved          []Resolution `json:"resolved,omitempty"`
	DirectivesHandled []string     `json:"directives_handled,omitempty"`
	Next              []string     `json:"next,omitempty"`
	Playbooks         []string     `json:"playbooks,omitempty"` // "id@vN"
	DurationSeconds   int          `json:"duration_seconds,omitempty"`
	File              string       `json:"file"`
}

type State struct {
	SchemaVersion int              `json:"schema_version"`
	Admin         *AdminAccount    `json:"admin,omitempty"`
	Sessions      []Session        `json:"sessions"`
	Patrollers    []Patroller      `json:"patrollers"`
	Tokens        []Token          `json:"tokens"`
	Playbooks     []Playbook       `json:"playbooks"`
	Missions      []Mission        `json:"missions"`
	Issues        []Issue          `json:"issues"`
	Directives    []Directive      `json:"directives"`
	Journals      []JournalMeta    `json:"journals"`
	Settings      Settings         `json:"settings"`
	Sequence      map[string]int64 `json:"sequence"`
}

const (
	// WriterApplyDirect applies every playbook-writer submission immediately.
	WriterApplyDirect = "direct"
	// WriterApplyReview holds writer changes to allowed commands or patrollers,
	// and new playbooks, until the administrator approves them.
	WriterApplyReview = "review"
)

type Settings struct {
	// WriterApply is empty in states written before the setting existed;
	// that means WriterApplyDirect.
	WriterApply string `json:"writer_apply,omitempty"`
}

func (s Settings) writerNeedsReview() bool { return s.WriterApply == WriterApplyReview }

const schemaVersion = 1
