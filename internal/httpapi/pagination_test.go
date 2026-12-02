package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/horrible-gh/Outpost/internal/core"
)

func pagingHarness(t *testing.T) (*harness, *core.Service) {
	t.Helper()
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	state := core.State{SchemaVersion: 1, Sequence: map[string]int64{"tok": 500, "pb": 500}}
	for i := 0; i < 45; i++ {
		id := fmt.Sprintf("p-%02d", i)
		state.Patrollers = append(state.Patrollers, core.Patroller{ID: id, CreatedAt: now, Enabled: false})
		state.Journals = append(state.Journals, core.JournalMeta{ID: fmt.Sprintf("j-%d", i), PatrollerID: id, SubmittedAt: now,
			Status: "normal", Title: "journal title", File: fmt.Sprintf("j-%d.md", i), Findings: []core.Finding{{Message: "private detail"}}})
		state.Issues = append(state.Issues, core.Issue{ID: fmt.Sprintf("is-%d", i), PatrollerID: id, Status: core.IssueOpen, LastSeenAt: now, JournalIDs: []string{"j-1"}})
		state.Directives = append(state.Directives, core.Directive{ID: fmt.Sprintf("dir-%d", i), CreatedAt: now, Title: "directive", Expiry: core.ExpireManual})
		state.Tokens = append(state.Tokens, core.Token{ID: fmt.Sprintf("tok-%d", i), CreatedAt: now, Kind: core.TokenWriter, Hash: "private hash", ExpiresAt: now.Add(time.Hour)})
		pb := core.Playbook{ID: fmt.Sprintf("pb-%d", i), CreatedAt: now}
		for v := 1; v <= 45; v++ {
			status := core.VersionSuperseded
			if v == 44 {
				status = core.VersionActive
			}
			if v == 45 {
				status = core.VersionPending
			}
			pb.Versions = append(pb.Versions, core.PlaybookVersion{Version: v, Status: status, Name: "daily patrol", Instructions: "large private instruction", CreatedAt: now, Patrollers: []string{id}})
		}
		state.Playbooks = append(state.Playbooks, pb)
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "outpost-state.json"), encoded, 0600); err != nil {
		t.Fatal(err)
	}
	svc, err := core.Open(core.Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "journals", "j-0.md"), []byte("# Full journal body\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetupAdmin("reader", "paging test password"); err != nil {
		t.Fatal(err)
	}
	secret, _, err := svc.Login("reader", "paging test password")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, srv: httptest.NewServer(New(Config{Service: svc})), cookie: &http.Cookie{Name: sessionCookie, Value: secret}}
	t.Cleanup(h.srv.Close)
	return h, svc
}

func TestPagedHTTPCollectionsHaveReachableLastPages(t *testing.T) {
	h, _ := pagingHarness(t)
	for _, tc := range []struct{ path, key string }{
		{"/api/v1/journals", "journals"}, {"/api/v1/issues", "issues"}, {"/api/admin/directives", "directives"},
		{"/api/admin/tokens", "tokens"}, {"/api/admin/patrollers", "patrollers"}, {"/api/v1/playbooks", "playbooks"},
		{"/api/v1/playbooks/pb-0/versions", "versions"}, {"/api/admin/overview", "roster"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			code, body := h.do("GET", tc.path+"?page=2&limit=20&summary=1", "", nil, true)
			if code != 200 || body["total"] != float64(45) || body["page"] != float64(2) || body["limit"] != float64(20) || body["has_more"] != true {
				t.Fatalf("page response: %d %+v", code, body)
			}
			rows, ok := body[tc.key].([]any)
			if !ok || len(rows) != 20 {
				t.Fatalf("page rows: %+v", body[tc.key])
			}
			code, body = h.do("GET", tc.path+"?page=999999999&limit=20&summary=1", "", nil, true)
			if code != 200 || body["page"] != float64(3) || body["has_more"] != false || len(body[tc.key].([]any)) != 5 {
				t.Fatalf("last page: %d %+v", code, body)
			}
			code, body = h.do("GET", tc.path+"?page=1&limit=10000", "", nil, true)
			if code != 200 || body["limit"] != float64(200) {
				t.Fatalf("unbounded limit accepted: %d %+v", code, body)
			}
		})
	}
}

func TestPagedHTTPProjectionFiltersAndCompatibility(t *testing.T) {
	h, _ := pagingHarness(t)
	code, body := h.do("GET", "/api/v1/journals?page=1&summary=1&patroller=p-00&status=normal", "", nil, true)
	if code != 200 || body["total"] != float64(1) {
		t.Fatalf("filtered count: %d %+v", code, body)
	}
	j := body["journals"].([]any)[0].(map[string]any)
	for _, field := range []string{"markdown", "file", "findings", "resolved", "next", "summary"} {
		if _, exists := j[field]; exists {
			t.Fatalf("summary includes %s: %+v", field, j)
		}
	}
	if j["findings_count"] != float64(1) {
		t.Fatalf("missing summary count: %+v", j)
	}
	code, detail := h.do("GET", "/api/v1/journals/j-0", "", nil, true)
	if code != 200 || detail["markdown"] != "# Full journal body" || detail["html"] == "" || detail["findings"] == nil {
		t.Fatalf("detail no longer includes journal: %d %+v", code, detail)
	}
	code, body = h.do("GET", "/api/v1/journals?limit=1&before=j-44", "", nil, true)
	if code != 200 || body["journals"].([]any)[0].(map[string]any)["id"] != "j-43" {
		t.Fatalf("legacy cursor: %d %+v", code, body)
	}
	future := url.QueryEscape(time.Now().Add(time.Hour).Format(time.RFC3339))
	code, body = h.do("GET", "/api/v1/journals?page=2&summary=1&from="+future, "", nil, true)
	if code != 200 || body["total"] != float64(0) || body["page"] != float64(1) || len(body["journals"].([]any)) != 0 {
		t.Fatalf("date filter/reset: %d %+v", code, body)
	}
	code, body = h.do("GET", "/api/v1/issues?page=1&summary=1&patroller=p-00&status=closed", "", nil, true)
	if code != 200 || body["total"] != float64(0) || body["counts"].(map[string]any)["open"] != float64(1) {
		t.Fatalf("issue scoped counts: %d %+v", code, body)
	}
	code, body = h.do("GET", "/api/v1/playbooks?page=1&summary=1&group=pending", "", nil, true)
	if code != 200 || body["counts"].(map[string]any)["active"] != float64(45) {
		t.Fatalf("playbook counts: %d %+v", code, body)
	}
	pb := body["playbooks"].([]any)[0].(map[string]any)
	if _, exists := pb["versions"]; exists {
		t.Fatal("summary returned full version history")
	}
	code, body = h.do("GET", "/api/v1/playbooks/pb-0?view=current", "", nil, true)
	if code != 200 || len(body["versions"].([]any)) != 1 || body["versions"].([]any)[0].(map[string]any)["version"] != float64(44) || body["version_count"] != float64(45) {
		t.Fatalf("current playbook: %d %+v", code, body)
	}
	code, body = h.do("GET", "/api/v1/playbooks/pb-0/versions?page=3", "", nil, true)
	if code != 200 || len(body["versions"].([]any)) != 5 {
		t.Fatalf("history page: %d %+v", code, body)
	}
	for _, row := range body["versions"].([]any) {
		if _, exists := row.(map[string]any)["instructions"]; exists {
			t.Fatal("history page contains instructions")
		}
	}
	code, body = h.do("GET", "/api/v1/playbooks/pb-0/versions/1", "", nil, true)
	if code != 200 || body["instructions"] != "large private instruction" {
		t.Fatalf("version detail: %d %+v", code, body)
	}
	code, body = h.do("GET", "/api/v1/playbooks/pb-0", "", nil, true)
	if code != 200 || len(body["versions"].([]any)) != 45 {
		t.Fatalf("legacy detail: %d %+v", code, body)
	}
	code, body = h.do("GET", "/api/admin/overview?counts_only=1", "", nil, true)
	if code != 200 || len(body["roster"].([]any)) != 0 || body["journal_count"] != float64(45) {
		t.Fatalf("counts-only: %d %+v", code, body)
	}
	code, body = h.do("GET", "/api/admin/overview?page=2&summary=1", "", nil, true)
	if code != 200 || body["roster_counts"].(map[string]any)["disabled"] != float64(45) {
		t.Fatalf("global roster counts: %d %+v", code, body)
	}
	code, body = h.do("GET", "/api/admin/tokens?page=1&kind=writer&status=active", "", nil, true)
	if code != 200 || body["total"] != float64(45) {
		t.Fatalf("token filter: %d %+v", code, body)
	}
	encoded, _ := json.Marshal(body)
	if strings.Contains(string(encoded), "private hash") {
		t.Fatal("token hashes leaked")
	}
}

func TestPagedHTTPValidationAndAuthorization(t *testing.T) {
	h, svc := pagingHarness(t)
	for _, path := range []string{
		"/api/v1/journals?page=0", "/api/v1/journals?page=-1", "/api/v1/journals?page=x", "/api/v1/journals?page=1&limit=0",
		"/api/v1/journals?page=999999999999999999999999999", "/api/v1/journals?page=1&before=j-1", "/api/v1/journals?page=1&from=invalid",
		"/api/v1/journals?page=1&from=2026-12-02T00:00:00Z&until=2026-12-01T00:00:00Z", "/api/v1/journals?page=1&status=bad",
		"/api/v1/issues?page=1&status=bad", "/api/admin/directives?page=1&status=bad", "/api/admin/tokens?page=1&kind=bad",
		"/api/admin/tokens?page=1&status=bad", "/api/v1/playbooks?page=1&group=bad", "/api/v1/playbooks/pb-0/versions?page=-1",
		"/api/v1/playbooks/pb-0/versions/0",
	} {
		if code, body := h.do("GET", path, "", nil, true); code != 400 {
			t.Fatalf("invalid %s accepted: %d %+v", path, code, body)
		}
	}
	for _, path := range []string{"/api/v1/playbooks/missing/versions?page=1", "/api/v1/playbooks/pb-0/versions/999"} {
		if code, body := h.do("GET", path, "", nil, true); code != 404 {
			t.Fatalf("missing %s: %d %+v", path, code, body)
		}
	}
	writer, err := svc.IssueWriterToken("writer", 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/playbooks?page=1", "/api/v1/playbooks/pb-0?view=current", "/api/v1/playbooks/pb-0/versions?page=1", "/api/v1/playbooks/pb-0/versions/1"} {
		if code, body := h.do("GET", path, "", nil, false); code != 401 {
			t.Fatalf("anonymous reader %s: %d %+v", path, code, body)
		}
		if code, body := h.do("GET", path, writer.Secret, nil, false); code != 200 {
			t.Fatalf("writer reader %s: %d %+v", path, code, body)
		}
	}
	for _, path := range []string{"/api/admin/tokens?page=1", "/api/admin/directives?page=1", "/api/admin/overview?counts_only=1"} {
		if code, body := h.do("GET", path, writer.Secret, nil, false); code != 401 && code != 403 {
			t.Fatalf("writer accessed admin %s: %d %+v", path, code, body)
		}
	}
}
