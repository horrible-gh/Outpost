package core

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestJournalPagesReachHistoryAndFilterBeforePaging(t *testing.T) {
	s, c := newTestService(t)
	for i := 1; i <= 237; i++ {
		status := "normal"
		if i%3 == 0 {
			status = "warning"
		}
		s.state.Journals = append(s.state.Journals, JournalMeta{ID: fmt.Sprintf("j-%d", i), PatrollerID: fmt.Sprintf("p-%d", i%2),
			Status: status, SubmittedAt: c.now().Add(time.Duration(i/3) * time.Hour), Title: "journal", File: "private.md",
			Findings: []Finding{{Message: "evidence"}}, Next: []string{"follow up"}})
	}
	seen := map[string]bool{}
	for page := 1; ; page++ {
		result := s.JournalsPage(JournalPageFilter{PageRequest: PageRequest{Page: page, Limit: 20}})
		if result.Total != 237 || len(result.Items) > 20 || result.PageInfo.Page != page {
			t.Fatalf("page metadata: %+v", result.PageInfo)
		}
		for _, j := range result.Items {
			if seen[j.ID] {
				t.Fatalf("duplicate %s across pages, including equal timestamps", j.ID)
			}
			seen[j.ID] = true
		}
		if !result.HasMore {
			break
		}
	}
	if len(seen) != 237 {
		t.Fatalf("only %d history entries reachable", len(seen))
	}
	from, until := c.now().Add(10*time.Hour), c.now().Add(20*time.Hour)
	result := s.JournalsPage(JournalPageFilter{PageRequest: PageRequest{Page: 999, Limit: 3}, PatrollerID: "p-0", Status: "warning", From: from, Until: until})
	if result.Total != 5 || result.PageInfo.Page != 2 || len(result.Items) != 2 || result.HasMore {
		t.Fatalf("filtered/clamped result: %+v, %d rows", result.PageInfo, len(result.Items))
	}
	for _, j := range result.Items {
		if j.PatrollerID != "p-0" || j.Status != "warning" || j.SubmittedAt.Before(from) || !j.SubmittedAt.Before(until) {
			t.Fatalf("filter leaked row: %+v", j)
		}
	}
	empty := s.JournalsPage(JournalPageFilter{PageRequest: PageRequest{Page: 999, Limit: 20}, Status: "danger"})
	if empty.Total != 0 || empty.PageInfo.Page != 1 || empty.Items == nil || empty.HasMore {
		t.Fatalf("empty page: %+v", empty)
	}
	capped := s.JournalsPage(JournalPageFilter{PageRequest: PageRequest{Page: 1, Limit: 1000}})
	if capped.Limit != 200 || len(capped.Items) != 200 || !capped.HasMore {
		t.Fatalf("limit not capped: %+v", capped.PageInfo)
	}
	meta := capped.Items[0]
	encoded, _ := json.Marshal(SummarizeJournal(meta))
	if strings.Contains(string(encoded), "private.md") || strings.Contains(string(encoded), "evidence") || strings.Contains(string(encoded), "follow up") {
		t.Fatalf("journal list leaked detail: %s", encoded)
	}
	if SummarizeJournal(meta).FindingsCount != 1 {
		t.Fatal("summary findings count missing")
	}
	legacy := s.Journals(JournalFilter{Limit: 1, Before: "j-237"})
	if len(legacy) != 1 || legacy[0].ID != "j-236" {
		t.Fatalf("legacy cursor changed: %+v", legacy)
	}
}

func TestIssuePagesSortBeforeLimitAndKeepScopedCounts(t *testing.T) {
	s, c := newTestService(t)
	for i := 0; i < 530; i++ {
		status := IssueOpen
		if i%3 == 0 {
			status = IssueClosed
		}
		s.state.Issues = append(s.state.Issues, Issue{ID: fmt.Sprintf("is-%d", i), PatrollerID: fmt.Sprintf("p-%d", i%2), Status: status,
			LastSeenAt: c.now(), JournalIDs: []string{"j-1"}, Params: map[string]string{"key": "value"}})
	}
	// A recurring issue created long ago must stay visible when it is reported now.
	s.state.Issues[1].LastSeenAt = c.now().Add(time.Hour)
	first := s.IssuesPage(PageRequest{Page: 1, Limit: 20}, IssueFilter{Status: IssueOpen}, true)
	if first.Items[0].ID != "is-1" || first.Total != 353 || first.Counts[IssueClosed] != 177 || first.Counts[IssueOpen] != 353 {
		t.Fatalf("sorted page/counts: %+v, first=%s", first.PageInfo, first.Items[0].ID)
	}
	if first.Items[0].JournalIDs != nil {
		t.Fatal("summary should omit issue journal ids")
	}
	first.Items[0].Params["key"] = "modified"
	if s.state.Issues[1].Params["key"] != "value" || len(s.state.Issues[1].JournalIDs) != 1 {
		t.Fatal("response mutated persistent state")
	}
	legacy := s.Issues(IssueFilter{Status: IssueOpen, Limit: 1})
	if len(legacy) != 1 || legacy[0].ID != "is-1" {
		t.Fatalf("legacy newest recurring issue lost: %+v", legacy)
	}
	filtered := s.IssuesPage(PageRequest{Page: 1, Limit: 200}, IssueFilter{PatrollerID: "p-0", Status: IssueClosed}, false)
	if filtered.Total != 89 || filtered.Counts[IssueOpen]+filtered.Counts[IssueClosed] != 265 {
		t.Fatalf("patroller counts must ignore status but respect patroller: %+v", filtered)
	}
	seen := map[string]bool{}
	for page := 1; ; page++ {
		result := s.IssuesPage(PageRequest{Page: page, Limit: 20}, IssueFilter{}, true)
		for _, is := range result.Items {
			if seen[is.ID] {
				t.Fatalf("duplicate issue %s", is.ID)
			}
			seen[is.ID] = true
		}
		if !result.HasMore {
			break
		}
	}
	if len(seen) != 530 || len(s.state.Issues) != 530 {
		t.Fatal("issue history was truncated")
	}
}

func TestTokenDirectiveAndPatrollerPages(t *testing.T) {
	s, c := newTestService(t)
	for i := 0; i < 45; i++ {
		p := Patroller{ID: fmt.Sprintf("p-%02d", i), CreatedAt: c.now()}
		s.state.Patrollers = append(s.state.Patrollers, p)
		tok := Token{ID: fmt.Sprintf("tok-%d", i), Name: "credential", Kind: TokenPatroller, PatrollerID: p.ID, Hash: "never expose",
			CreatedAt: c.now(), ExpiresAt: c.now().Add(time.Hour)}
		if i%3 == 0 {
			tok.RevokedAt = c.now()
		} else if i%3 == 1 {
			tok.ExpiresAt = c.now().Add(-time.Hour)
		}
		s.state.Tokens = append(s.state.Tokens, tok)
		d := Directive{ID: fmt.Sprintf("dir-%d", i), Title: "directive", CreatedAt: c.now(), Expiry: ExpireManual, Target: p.ID}
		if i%2 == 0 {
			d.EndedAt = c.now()
		}
		s.state.Directives = append(s.state.Directives, d)
	}
	for _, status := range []string{"active", "expired", "revoked"} {
		result := s.TokensPage(PageRequest{Page: 2, Limit: 10}, TokenPatroller, status)
		if result.Total != 15 || len(result.Items) != 5 || result.HasMore {
			t.Fatalf("token status %s: %+v", status, result.PageInfo)
		}
		for _, tok := range result.Items {
			if tok.Hash != "" {
				t.Fatal("token hash exposed")
			}
		}
	}
	for status, total := range map[string]int{"active": 22, "ended": 23} {
		result := s.DirectivesPage(PageRequest{Page: 99, Limit: 20}, status, "")
		if result.Total != total || result.PageInfo.Page != 2 || len(result.Items) != total-20 {
			t.Fatalf("directive status %s: %+v", status, result.PageInfo)
		}
	}
	s.state.Playbooks = []Playbook{{ID: "pb-1", Versions: []PlaybookVersion{{Version: 1, Status: VersionActive, Name: "baseline", Patrollers: []string{"p-02"}, Instructions: "not in list"}}}}
	pats := s.PatrollersPage(PageRequest{Page: 1, Limit: 20})
	if pats.Total != 45 || len(pats.Items) != 20 || pats.Items[0].ID != "p-00" || !pats.HasMore {
		t.Fatalf("patroller page: %+v", pats.PageInfo)
	}
	p := pats.Items[2]
	if p.CredentialExpiresAt == nil || len(p.Playbooks) != 1 || p.Playbooks[0].Name != "baseline" {
		t.Fatalf("patroller metadata incomplete: %+v", p)
	}
	if pats.Items[0].CredentialExpiresAt != nil || pats.Items[1].CredentialExpiresAt != nil {
		t.Fatal("expired/revoked credential presented as active")
	}
	if len(s.state.Tokens) != 45 || len(s.state.Directives) != 45 {
		t.Fatal("paging must preserve stored histories")
	}
}

func TestPlaybookPagesUseMetadataAndFetchOneVersion(t *testing.T) {
	s, c := newTestService(t)
	for i := 1; i <= 25; i++ {
		pb := Playbook{ID: fmt.Sprintf("pb-%d", i), CreatedAt: c.now()}
		for v := 1; v <= 45; v++ {
			status := VersionSuperseded
			if v == 44 {
				status = VersionActive
			} else if v == 45 {
				status = VersionPending
			}
			pb.Versions = append(pb.Versions, PlaybookVersion{Version: v, Status: status, Name: fmt.Sprintf("book %d", i),
				Instructions: "full instruction content", AllowedCommands: []string{"safe"}, Patrollers: []string{"p-1"}, CreatedAt: c.now(), Reason: "change"})
		}
		s.state.Playbooks = append(s.state.Playbooks, pb)
	}
	s.state.Playbooks = append(s.state.Playbooks, Playbook{ID: "pb-inactive", Versions: []PlaybookVersion{{Version: 1, Status: VersionRejected, Name: "inactive"}}})
	for _, group := range []string{"active", "pending"} {
		page := s.PlaybooksPage(PageRequest{Page: 2, Limit: 20}, group)
		if page.Total != 25 || len(page.Items) != 5 || page.Counts["pending"] != 25 || page.Counts["active"] != 25 || page.Counts["inactive"] != 1 {
			t.Fatalf("group %s: %+v", group, page)
		}
		encoded, _ := json.Marshal(page.Items)
		if strings.Contains(string(encoded), "instructions") || strings.Contains(string(encoded), "allowed_commands") {
			t.Fatalf("list leaks historical bodies: %s", encoded)
		}
	}
	current, err := s.CurrentPlaybook("pb-1")
	if err != nil || current.VersionCount != 45 || len(current.Versions) != 1 || current.Versions[0].Version != 44 {
		t.Fatalf("current: %+v, %v", current, err)
	}
	current.Versions[0].AllowedCommands[0] = "changed"
	if s.state.Playbooks[0].Versions[43].AllowedCommands[0] != "safe" {
		t.Fatal("current response aliases state")
	}
	history, err := s.PlaybookVersionsPage("pb-1", PageRequest{Page: 2, Limit: 20})
	if err != nil || history.Total != 45 || len(history.Items) != 20 || history.Items[0].Version != 25 || history.Items[19].Version != 6 {
		t.Fatalf("history: %+v, %v", history, err)
	}
	encoded, _ := json.Marshal(history.Items)
	if strings.Contains(string(encoded), "instructions") || strings.Contains(string(encoded), "allowed_commands") || strings.Contains(string(encoded), "patrollers") {
		t.Fatalf("history not metadata-only: %s", encoded)
	}
	version, err := s.PlaybookVersion("pb-1", 1)
	if err != nil || version.Instructions != "full instruction content" {
		t.Fatalf("old version must remain readable: %+v %v", version, err)
	}
	if _, err := s.PlaybookVersion("pb-1", 99); err == nil {
		t.Fatal("missing version should fail")
	}
	if _, err := s.PlaybookVersionsPage("missing", PageRequest{}); err == nil {
		t.Fatal("missing playbook should fail")
	}
	current, err = s.CurrentPlaybook("pb-inactive")
	if err != nil || current.Versions[0].Status != VersionRejected {
		t.Fatalf("inactive book fallback: %+v %v", current, err)
	}
	if len(s.Playbooks()[0].Versions) != 45 {
		t.Fatal("legacy playbook API must retain all versions")
	}
}

func TestOverviewPageKeepsGlobalCountsAndOmitsSnapshots(t *testing.T) {
	s, c := newTestService(t)
	for i := 0; i < 31; i++ {
		id := fmt.Sprintf("p-%02d", i)
		s.state.Patrollers = append(s.state.Patrollers, Patroller{ID: id, CreatedAt: c.now(), Enabled: true, WindowStart: 180, WindowMinutes: 60})
		s.state.Missions = append(s.state.Missions, Mission{ID: "m-" + id, PatrollerID: id, IssuedAt: c.now(), Status: MissionCompleted,
			JournalID: "j-" + id, Playbooks: []MissionPlaybook{{Instructions: "large snapshot"}}, CarryNext: []string{"future"}})
		s.state.Journals = append(s.state.Journals, JournalMeta{ID: "j-" + id, Status: "normal", Findings: []Finding{{Message: "evidence"}}})
	}
	page, err := s.OverviewPage(PageRequest{Page: 2, Limit: 20}, true)
	if err != nil || page.Total != 31 || len(page.Roster) != 11 || page.RosterCounts["done"] != 31 || page.JournalCount != 31 {
		t.Fatalf("overview: %+v %v", page, err)
	}
	for _, row := range page.Roster {
		if len(row.Mission.Playbooks) != 0 || len(row.Mission.CarryNext) != 0 || len(row.Journal.Findings) != 0 || row.FindingsCount != 1 {
			t.Fatalf("overview leaked detail: %+v", row)
		}
	}
	counts, err := s.OverviewCounts()
	if err != nil || counts.JournalCount != 31 || len(counts.Roster) != 0 {
		t.Fatalf("badge query built roster: %+v %v", counts, err)
	}
	if !reflect.DeepEqual(s.state.Missions[0].Playbooks, []MissionPlaybook{{Instructions: "large snapshot"}}) || len(s.state.Journals[0].Findings) != 1 {
		t.Fatal("summary changed the stored mission/journal")
	}
}
