package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func (c *clock) set(h, m int) {
	c.t = time.Date(c.t.Year(), c.t.Month(), c.t.Day(), h, m, 0, 0, c.t.Location())
}

var admin = Actor{Kind: "admin", ID: "shin", Name: "shin"}
var writer = Actor{Kind: "writer", ID: "tok-9", Name: "playbook-ai"}

func newTestService(t *testing.T) (*Service, *clock) {
	t.Helper()
	c := &clock{t: time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC)}
	s, err := Open(Options{Dir: t.TempDir(), Now: c.now})
	if err != nil {
		t.Fatal(err)
	}
	return s, c
}

func ptr[T any](v T) *T { return &v }

func mustPatroller(t *testing.T, s *Service, id string, startMinute int) {
	t.Helper()
	if _, err := s.CreatePatroller(PatrollerInput{ID: id, WindowStart: ptr(startMinute), WindowMinutes: ptr(60)}); err != nil {
		t.Fatal(err)
	}
}

func basePlaybook(patrollers ...string) PlaybookInput {
	return PlaybookInput{Name: "Linux baseline", Instructions: "## Check\n- look", AllowedCommands: []string{"df -h", "ss -tunap"}, Patrollers: patrollers}
}

func TestAdminSetupLoginAndSession(t *testing.T) {
	s, c := newTestService(t)
	if !s.NeedsSetup() {
		t.Fatal("fresh state should need setup")
	}
	if err := s.SetupAdmin("shin", "short"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short password: %v", err)
	}
	if err := s.SetupAdmin("Shin", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetupAdmin("other", "correct horse battery"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second setup must fail: %v", err)
	}
	if _, _, err := s.Login("shin", "wrong password!!"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("wrong password: %v", err)
	}
	secret, _, err := s.Login("SHIN", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := s.Session(secret); !ok || a.Kind != "admin" {
		t.Fatal("session should be valid")
	}
	c.add(sessionLifetime + time.Minute)
	if _, ok := s.Session(secret); ok {
		t.Fatal("session should expire")
	}
}

func TestEnrollmentAndRenewal(t *testing.T) {
	s, c := newTestService(t)
	mustPatroller(t, s, "web-01", 180)
	reg, err := s.IssueEnrollmentToken("web-01")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.Authenticate(reg.Secret); ok {
		t.Fatal("registration token must not authenticate API calls")
	}
	cred, err := s.Enroll(reg.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enroll(reg.Secret); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("registration token must be single use")
	}
	actor, tok, ok := s.Authenticate(cred.Secret)
	if !ok || actor.Kind != TokenPatroller || actor.ID != "web-01" {
		t.Fatalf("credential should authenticate as web-01, got %+v %v", actor, ok)
	}
	renewed, err := s.RenewCredential(tok.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.Authenticate(cred.Secret); ok {
		t.Fatal("old credential must stop working after renewal")
	}
	if _, _, ok := s.Authenticate(renewed.Secret); !ok {
		t.Fatal("renewed credential should work")
	}
	if _, err := s.UpdatePatroller("web-01", PatrollerInput{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.Authenticate(renewed.Secret); ok {
		t.Fatal("disabled patroller must not authenticate")
	}
	reg2, _ := s.IssueEnrollmentToken("web-01")
	c.add(enrollmentLifetime + time.Minute)
	if _, err := s.Enroll(reg2.Secret); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("expired registration token must fail")
	}
}

func TestPlaybookApprovalGate(t *testing.T) {
	s, _ := newTestService(t)
	mustPatroller(t, s, "web-01", 180)
	mustPatroller(t, s, "db-01", 270)
	res, err := s.CreatePlaybook(admin, basePlaybook("web-01"))
	if err != nil || !res.Applied {
		t.Fatalf("admin playbook should apply: %v %+v", err, res)
	}
	id := res.PlaybookID

	// Text-only change by the writer applies immediately.
	in := basePlaybook("web-01")
	in.Instructions += "\n- more"
	in.AllowedCommands = []string{"ss -tunap", "df -h"} // same set, different order
	r2, err := s.SubmitVersion(writer, id, in)
	if err != nil || !r2.Applied || r2.Version.Version != 2 {
		t.Fatalf("text-only writer change should apply as v2: %v %+v", err, r2)
	}

	// Command change waits for approval.
	in.AllowedCommands = append(in.AllowedCommands, "lsof -i")
	r3, err := s.SubmitVersion(writer, id, in)
	if err != nil || r3.Applied || r3.Version.Status != VersionPending {
		t.Fatalf("command change should be pending: %v %+v", err, r3)
	}
	if got := r3.Version.ApprovalReasons; len(got) != 1 || got[0] != "allowed_commands_changed" {
		t.Fatalf("reasons = %v", got)
	}
	if s.PendingCount() != 1 {
		t.Fatal("one draft should be pending")
	}

	// A newer draft replaces the pending one.
	in.Patrollers = []string{"web-01", "db-01"}
	r4, err := s.SubmitVersion(writer, id, in)
	if err != nil || r4.Applied || len(r4.Version.ApprovalReasons) != 2 {
		t.Fatalf("assignment+command change should be pending with 2 reasons: %v %+v", err, r4)
	}
	pb, _ := s.Playbook(id)
	if pb.Versions[2].Status != VersionSuperseded {
		t.Fatalf("v3 should be superseded, got %s", pb.Versions[2].Status)
	}

	// Stale base version is refused.
	stale := in
	stale.BaseVersion = 1
	if _, err := s.SubmitVersion(writer, id, stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale base must conflict: %v", err)
	}

	v, err := s.DecideVersion(admin, id, 4, true, "ok")
	if err != nil || v.Status != VersionActive {
		t.Fatalf("approve: %v %+v", err, v)
	}
	pb, _ = s.Playbook(id)
	if a := pb.Active(); a.Version != 4 || pb.Versions[1].Status != VersionSuperseded {
		t.Fatalf("v4 should be active and v2 superseded: %+v", pb.Versions)
	}

	// Writer's new playbook always waits; rejection keeps nothing active.
	np, err := s.CreatePlaybook(writer, basePlaybook("db-01"))
	if err != nil || np.Applied {
		t.Fatalf("writer new playbook should be pending: %v %+v", err, np)
	}
	if _, err := s.DecideVersion(admin, np.PlaybookID, 1, false, "no"); err != nil {
		t.Fatal(err)
	}
	pb2, _ := s.Playbook(np.PlaybookID)
	if pb2.Active() != nil || pb2.Versions[0].Status != VersionRejected {
		t.Fatal("rejected playbook must not be active")
	}

	bad := basePlaybook("nobody")
	if _, err := s.CreatePlaybook(admin, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown patroller must be invalid: %v", err)
	}
}

func TestMissionJournalIssueFlow(t *testing.T) {
	s, c := newTestService(t)
	mustPatroller(t, s, "db-01", 270)
	mustPatroller(t, s, "web-01", 180)
	if _, err := s.CreatePlaybook(admin, basePlaybook("db-01")); err != nil {
		t.Fatal(err)
	}
	other := basePlaybook("db-01", "web-01")
	other.Name, other.AllowedCommands, other.DeadlineMinutes = "DB extra", []string{"df -h", "journalctl --since"}, 120
	if _, err := s.CreatePlaybook(admin, other); err != nil {
		t.Fatal(err)
	}
	dirAll, _ := s.CreateDirective(DirectiveInput{Title: "Check OpenSSH", Body: "version?", Expiry: ExpireOnce})
	dirWeb, _ := s.CreateDirective(DirectiveInput{Title: "web only", Body: "x", Target: "web-01"})

	c.set(4, 35)
	mv, err := s.NextMission("db-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(mv.Mission.Playbooks) != 2 || len(mv.AllowedCommands) != 3 {
		t.Fatalf("mission should merge 2 playbooks / 3 commands: %+v", mv)
	}
	if len(mv.Directives) != 1 || mv.Directives[0].ID != dirAll.ID {
		t.Fatalf("db-01 should get only the all-patroller directive: %+v", mv.Directives)
	}
	if want := c.t.Add(120 * time.Minute); !mv.Mission.Deadline.Equal(want) {
		t.Fatalf("deadline = %v want %v", mv.Mission.Deadline, want)
	}
	again, _ := s.NextMission("db-01")
	if !again.Reused || again.Mission.ID != mv.Mission.ID {
		t.Fatal("second call must return the same open mission")
	}

	if _, err := s.SubmitJournal("web-01", JournalInput{MissionID: mv.Mission.ID, Status: "normal", Title: "x", Markdown: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other patroller's mission must not be found: %v", err)
	}
	if _, err := s.SubmitJournal("db-01", JournalInput{MissionID: mv.Mission.ID, Status: "normal", Title: "x", Markdown: "x", DirectivesHandled: []string{dirWeb.ID}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("directive outside mission must be invalid: %v", err)
	}

	c.add(6 * time.Minute)
	j1, err := s.SubmitJournal("db-01", JournalInput{
		MissionID: mv.Mission.ID, Status: "warning", Title: "Login failures", Markdown: "# body",
		Findings: []Finding{
			{Key: "disk:/var", Severity: SeverityWarning, Message: "/var 88%"},
			{Key: "ssh:fail", Severity: SeverityWarning, Message: "41 failures"},
			{Severity: SeverityInfo, Message: "certs fine"},
		},
		DirectivesHandled: []string{dirAll.ID},
		Next:              []string{"check journald"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitJournal("db-01", JournalInput{MissionID: mv.Mission.ID, Status: "normal", Title: "x", Markdown: "x"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second journal for a mission must conflict: %v", err)
	}
	open := s.Issues(IssueFilter{PatrollerID: "db-01", Status: IssueOpen})
	if len(open) != 2 {
		t.Fatalf("info finding must not open an issue; open = %+v", open)
	}
	full, err := s.Journal(j1.ID)
	if err != nil || full.Markdown != "# body" {
		t.Fatalf("journal body round trip: %v %q", err, full.Markdown)
	}

	// Next day: repeated finding increments, resolution closes, carry-over present.
	c.add(24 * time.Hour)
	mv2, _ := s.NextMission("db-01")
	if len(mv2.OpenIssues) != 2 || len(mv2.Mission.CarryNext) != 1 || len(mv2.Directives) != 0 {
		t.Fatalf("day 2 mission: issues=%d carry=%v directives=%v", len(mv2.OpenIssues), mv2.Mission.CarryNext, mv2.Directives)
	}
	var sshID string
	for _, is := range open {
		if is.Key == "ssh:fail" {
			sshID = is.ID
		}
	}
	if _, err := s.SubmitJournal("db-01", JournalInput{
		MissionID: mv2.Mission.ID, Status: "warning", Title: "day2", Markdown: "b",
		Findings: []Finding{{Key: "DISK:/var", Severity: SeverityDanger, Message: "/var 93%"}},
		Resolved: []Resolution{{IssueID: sshID, Note: "fail2ban now blocks the range"}},
	}); err != nil {
		t.Fatal(err)
	}
	open = s.Issues(IssueFilter{PatrollerID: "db-01", Status: IssueOpen})
	if len(open) != 1 || open[0].ReportCount != 2 || open[0].Severity != SeverityDanger {
		t.Fatalf("disk issue should be reported twice and escalate: %+v", open)
	}

	// The all-patroller directive ends once web-01 also handles it.
	c.set(3, 10)
	c.add(24 * time.Hour)
	mw, _ := s.NextMission("web-01")
	if len(mw.Directives) != 2 {
		t.Fatalf("web-01 should get both directives: %+v", mw.Directives)
	}
	if _, err := s.SubmitJournal("web-01", JournalInput{MissionID: mw.Mission.ID, Status: "normal", Title: "ok", Markdown: "ok", DirectivesHandled: []string{dirAll.ID}}); err != nil {
		t.Fatal(err)
	}
	for _, d := range s.Directives() {
		if d.ID == dirAll.ID && d.EndedAt.IsZero() {
			t.Fatal("once-directive should end after every patroller handled it")
		}
		if d.ID == dirWeb.ID && !d.EndedAt.IsZero() {
			t.Fatal("manual directive must stay active")
		}
	}
}

func TestMissedMissionAndLateJournal(t *testing.T) {
	s, c := newTestService(t)
	mustPatroller(t, s, "batch-01", 300)
	c.set(5, 2)
	mv, _ := s.NextMission("batch-01")
	c.set(6, 30)
	if err := s.Sweep(); err != nil {
		t.Fatal(err)
	}
	m, _ := s.Mission(mv.Mission.ID)
	if m.Status != MissionMissed {
		t.Fatalf("mission should be missed, got %s", m.Status)
	}
	open := s.Issues(IssueFilter{Status: IssueOpen})
	if len(open) != 1 || open[0].Code != "missed_mission" {
		t.Fatalf("missed-mission issue expected: %+v", open)
	}
	if _, err := s.SubmitJournal("batch-01", JournalInput{MissionID: mv.Mission.ID, Status: "normal", Title: "late", Markdown: "late"}); err != nil {
		t.Fatal(err)
	}
	m, _ = s.Mission(mv.Mission.ID)
	if m.Status != MissionCompleted || !m.Late {
		t.Fatalf("late journal should complete the mission: %+v", m)
	}
	if n := len(s.Issues(IssueFilter{Status: IssueOpen})); n != 0 {
		t.Fatalf("missed issue should close on late journal, open=%d", n)
	}
}

func TestMissedWindow(t *testing.T) {
	s, c := newTestService(t) // created at 02:00
	mustPatroller(t, s, "web-01", 180)
	c.set(3, 30)
	_ = s.Sweep()
	if n := len(s.Issues(IssueFilter{})); n != 0 {
		t.Fatalf("window still running, no issue expected, got %d", n)
	}
	c.set(4, 15)
	_ = s.Sweep()
	open := s.Issues(IssueFilter{Status: IssueOpen})
	if len(open) != 1 || open[0].Code != "missed_window" {
		t.Fatalf("missed-window issue expected: %+v", open)
	}
	_ = s.Sweep()
	if n := len(s.Issues(IssueFilter{})); n != 1 {
		t.Fatalf("sweep must not duplicate issues, got %d", n)
	}
	if _, err := s.NextMission("web-01"); err != nil {
		t.Fatal(err)
	}
	if n := len(s.Issues(IssueFilter{Status: IssueOpen})); n != 0 {
		t.Fatalf("late start should close the missed-window issue, open=%d", n)
	}
}

func TestPersistenceAndRollback(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC)}
	dir := t.TempDir()
	s, _ := Open(Options{Dir: dir, Now: c.now})
	mustPatroller(t, s, "nas-01", 23*60)
	if _, err := s.CreatePatroller(PatrollerInput{ID: "nas-01"}); !errors.Is(err, ErrConflict) {
		t.Fatal("duplicate patroller must conflict")
	}
	// A failed mutation must not leave partial changes or burn sequence numbers.
	before := s.state.Sequence["pb"]
	if _, err := s.CreatePlaybook(admin, basePlaybook("ghost")); err == nil {
		t.Fatal("expected failure")
	}
	if s.state.Sequence["pb"] != before {
		t.Fatal("failed mutation changed the sequence")
	}
	s2, err := Open(Options{Dir: dir, Now: c.now})
	if err != nil {
		t.Fatal(err)
	}
	if ps := s2.Patrollers(); len(ps) != 1 || ps[0].ID != "nas-01" || ps[0].WindowStart != 23*60 {
		t.Fatalf("reloaded patrollers = %+v", ps)
	}
}

// TestWriterCommandAdditionWaitsForApproval reproduces the reported case: a
// writer adds five commands to v8 (21 -> 26). The draft must be pending with
// a commands reason and v8 must stay active. It also reopens the service from
// a state file that still carries the removed writer_apply=direct setting, so
// that leftover cannot switch the gate off.
func TestWriterCommandAdditionWaitsForApproval(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	mustPatroller(t, s, "web-01", 180)
	in := basePlaybook("web-01")
	in.AllowedCommands = nil
	for i := 0; i < 21; i++ {
		in.AllowedCommands = append(in.AllowedCommands, fmt.Sprintf("cmd-%02d", i))
	}
	res, err := s.CreatePlaybook(admin, in)
	if err != nil {
		t.Fatal(err)
	}
	id := res.PlaybookID
	for v := 2; v <= 8; v++ {
		in.Instructions = fmt.Sprintf("## Check v%d", v)
		if r, err := s.SubmitVersion(admin, id, in); err != nil || r.Version.Version != v {
			t.Fatalf("admin v%d: %v %+v", v, err, r)
		}
	}

	path := filepath.Join(dir, "outpost-state.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := strings.Replace(string(data), `"sequence"`, `"settings":{"writer_apply":"direct"},"sequence"`, 1)
	if legacy == string(data) {
		t.Fatal("could not inject legacy settings")
	}
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(Options{Dir: dir}); err != nil {
		t.Fatalf("reopen with legacy settings: %v", err)
	}

	in.BaseVersion = 8
	for i := 21; i < 26; i++ {
		in.AllowedCommands = append(in.AllowedCommands, fmt.Sprintf("cmd-%02d", i))
	}
	r, err := s.SubmitVersion(writer, id, in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Applied || r.Version.Version != 9 || r.Version.Status != VersionPending || r.Version.BaseVersion != 8 {
		t.Fatalf("v9 should be pending against v8: %+v", r)
	}
	if got := r.Version.ApprovalReasons; len(got) != 1 || got[0] != "allowed_commands_changed" {
		t.Fatalf("reasons = %v", got)
	}
	pb, _ := s.Playbook(id)
	if a := pb.Active(); a == nil || a.Version != 8 || len(a.AllowedCommands) != 21 {
		t.Fatalf("v8 must stay active with 21 commands: %+v", a)
	}

	// [] and null are the same (empty) set, but clearing a non-empty list is a
	// change and still waits.
	if !sameSet(nil, []string{}) || sameSet(nil, []string{"df -h"}) || sameSet([]string{"a", "b"}, []string{"a"}) {
		t.Fatal("sameSet must treat only equal sets as equal")
	}
	cleared := in
	cleared.AllowedCommands = []string{}
	cleared.BaseVersion = 8
	if r, err := s.SubmitVersion(writer, id, cleared); err != nil || r.Applied {
		t.Fatalf("clearing commands must wait: %v %+v", err, r)
	}
}
