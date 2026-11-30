package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/horrible-gh/Outpost/internal/core"
)

type harness struct {
	t      *testing.T
	srv    *httptest.Server
	cookie *http.Cookie
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	svc, err := core.Open(core.Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	setup := filepath.Join(dir, "setup-token")
	if _, err := EnsureSetupToken(svc, setup); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, srv: httptest.NewServer(New(Config{Service: svc, SetupTokenPath: setup}))}
	t.Cleanup(h.srv.Close)

	token, _ := os.ReadFile(setup)
	if code, body := h.do("POST", "/api/admin/setup", "", map[string]string{"setup_token": "wrong", "login": "shin", "password": "correct horse battery"}, false); code != 401 {
		t.Fatalf("wrong setup token: %d %s", code, body)
	}
	if code, body := h.do("POST", "/api/admin/setup", "", map[string]string{"setup_token": strings.TrimSpace(string(token)), "login": "shin", "password": "correct horse battery"}, false); code != 201 {
		t.Fatalf("setup: %d %s", code, body)
	}
	if _, err := os.Stat(setup); !os.IsNotExist(err) {
		t.Fatal("setup token file should be removed after setup")
	}
	req, _ := http.NewRequest("POST", h.srv.URL+"/api/admin/login", strings.NewReader(`{"login":"shin","password":"correct horse battery"}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("login: %v %v", err, res.StatusCode)
	}
	for _, c := range res.Cookies() {
		if c.Name == sessionCookie {
			h.cookie = c
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Fatal("session cookie must be HttpOnly and SameSite=Strict")
			}
		}
	}
	return h
}

// do sends a request. admin attaches the session cookie and the same-origin header.
func (h *harness) do(method, path, bearerToken string, body any, admin bool) (int, map[string]any) {
	h.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	if admin {
		req.AddCookie(h.cookie)
		req.Header.Set(csrfHeader, "1")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestCSRFAndAuthBoundaries(t *testing.T) {
	h := newHarness(t)
	// Cookie without the same-origin header is refused for writes.
	req, _ := http.NewRequest("POST", h.srv.URL+"/api/admin/patrollers", strings.NewReader(`{"id":"web-01"}`))
	req.Header.Set("Content-Type", "text/plain")
	req.AddCookie(h.cookie)
	res, _ := http.DefaultClient.Do(req)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site style request must be refused, got %d", res.StatusCode)
	}
	// Foreign Origin is refused even with the header.
	req, _ = http.NewRequest("POST", h.srv.URL+"/api/admin/patrollers", strings.NewReader(`{"id":"web-01"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(csrfHeader, "1")
	req.Header.Set("Origin", "https://evil.example")
	req.AddCookie(h.cookie)
	res, _ = http.DefaultClient.Do(req)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign origin must be refused, got %d", res.StatusCode)
	}
	if code, _ := h.do("GET", "/api/admin/overview", "", nil, false); code != 401 {
		t.Fatalf("overview without session: %d", code)
	}
	if code, _ := h.do("GET", "/api/v1/journals", "", nil, false); code != 401 {
		t.Fatalf("journals without auth: %d", code)
	}
	if code, body := h.do("POST", "/api/admin/patrollers", "", map[string]any{"id": "web-01", "bogus": 1}, true); code != 400 {
		t.Fatalf("unknown fields must be rejected: %d %v", code, body)
	}
	if code, _ := h.do("GET", "/api/help", "", nil, false); code != 200 {
		t.Fatal("help must be public")
	}
}

func TestPatrollerAndWriterFlow(t *testing.T) {
	h := newHarness(t)
	if code, body := h.do("POST", "/api/admin/patrollers", "", map[string]any{"id": "db-01", "window_start_minute": 270, "window_minutes": 60}, true); code != 201 {
		t.Fatalf("create patroller: %d %v", code, body)
	}
	_, reg := h.do("POST", "/api/admin/patrollers/db-01/registration", "", nil, true)
	regSecret, _ := reg["secret"].(string)
	if regSecret == "" {
		t.Fatalf("registration secret missing: %v", reg)
	}
	code, enrolled := h.do("POST", "/api/v1/enroll", "", map[string]string{"registration_token": regSecret}, false)
	cred, _ := enrolled["credential"].(string)
	if code != 201 || cred == "" {
		t.Fatalf("enroll: %d %v", code, enrolled)
	}

	code, pb := h.do("POST", "/api/admin/playbooks", "", map[string]any{"name": "Linux", "instructions": "check", "allowed_commands": []string{"df -h"}, "patrollers": []string{"db-01"}}, true)
	if code != 201 {
		t.Fatalf("create playbook: %d %v", code, pb)
	}
	pbID := pb["playbook_id"].(string)

	// Review mode: text change applies (201), command change waits (202).
	if code, body := h.do("PATCH", "/api/admin/settings", "", map[string]string{"writer_apply": "review"}, true); code != 200 {
		t.Fatalf("settings: %d %v", code, body)
	}
	_, wt := h.do("POST", "/api/admin/tokens", "", map[string]any{"name": "playbook-ai"}, true)
	writer := wt["secret"].(string)
	if code, _ := h.do("GET", "/api/v1/missions/next", writer, nil, false); code != 401 {
		t.Fatal("writer token must not get missions")
	}
	if code, body := h.do("POST", "/api/v1/playbooks/"+pbID+"/drafts", writer, map[string]any{"name": "Linux", "instructions": "check more", "allowed_commands": []string{"df -h"}, "patrollers": []string{"db-01"}, "base_version": 1}, false); code != 201 {
		t.Fatalf("text-only draft: %d %v", code, body)
	}
	if code, body := h.do("POST", "/api/v1/playbooks/"+pbID+"/drafts", writer, map[string]any{"name": "Linux", "instructions": "check more", "allowed_commands": []string{"df -h", "lsof -i"}, "patrollers": []string{"db-01"}, "base_version": 2, "reason": "need lsof"}, false); code != 202 {
		t.Fatalf("command draft should wait: %d %v", code, body)
	}
	if code, body := h.do("POST", "/api/admin/playbooks/"+pbID+"/versions/3/approve", "", map[string]string{"note": "ok"}, true); code != 200 {
		t.Fatalf("approve: %d %v", code, body)
	}

	// Patroller: mission → journal.
	code, mv := h.do("GET", "/api/v1/missions/next", cred, nil, false)
	if code != 200 {
		t.Fatalf("mission: %d %v", code, mv)
	}
	cmds := mv["allowed_commands"].([]any)
	if len(cmds) != 2 {
		t.Fatalf("approved commands should be in the mission: %v", cmds)
	}
	missionID := mv["mission"].(map[string]any)["id"].(string)
	code, j := h.do("POST", "/api/v1/journals", cred, map[string]any{
		"mission_id": missionID, "status": "warning", "title": "disk", "markdown": "# body",
		"findings": []map[string]string{{"key": "disk:/var", "severity": "warning", "message": "/var 88%"}},
	}, false)
	if code != 201 {
		t.Fatalf("journal: %d %v", code, j)
	}
	_, issues := h.do("GET", "/api/v1/issues?status=open", writer, nil, false)
	if n := len(issues["issues"].([]any)); n != 1 {
		t.Fatalf("one open issue expected, got %d", n)
	}
	_, ov := h.do("GET", "/api/admin/overview", "", nil, true)
	roster := ov["roster"].([]any)
	if st := roster[0].(map[string]any)["state"]; st != "findings" {
		t.Fatalf("roster state = %v", st)
	}

	// Revoked writer stops working.
	tokID := wt["token"].(map[string]any)["id"].(string)
	h.do("DELETE", "/api/admin/tokens/"+tokID, "", nil, true)
	if code, _ := h.do("GET", "/api/v1/playbooks", writer, nil, false); code != 401 {
		t.Fatal("revoked writer token must fail")
	}
}

func TestLoginRateLimit(t *testing.T) {
	h := newHarness(t)
	for i := 0; i < loginMaxFails; i++ {
		h.do("POST", "/api/admin/login", "", map[string]string{"login": "shin", "password": "nope nope nope"}, false)
	}
	if code, _ := h.do("POST", "/api/admin/login", "", map[string]string{"login": "shin", "password": "correct horse battery"}, false); code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after repeated failures, got %d", code)
	}
}

// A writer's new playbook has no active version to build on, so base_version
// is 0. It must still be present in responses: the console compares it with the
// active version to decide whether the draft can be approved.
func TestNewPlaybookDraftKeepsBaseVersionZero(t *testing.T) {
	h := newHarness(t)
	if code, body := h.do("POST", "/api/admin/patrollers", "", map[string]any{"id": "web-01"}, true); code != 201 {
		t.Fatalf("create patroller: %d %v", code, body)
	}
	h.do("PATCH", "/api/admin/settings", "", map[string]string{"writer_apply": "review"}, true)
	_, wt := h.do("POST", "/api/admin/tokens", "", map[string]any{"name": "playbook-ai"}, true)
	writer := wt["secret"].(string)
	code, res := h.do("POST", "/api/v1/playbooks", writer, map[string]any{"name": "New", "instructions": "check", "allowed_commands": []string{"df -h"}, "patrollers": []string{"web-01"}}, false)
	if code != 201 || res["applied"] != false {
		t.Fatalf("writer new playbook should be stored as pending: %d %v", code, res)
	}
	pbID := res["playbook_id"].(string)

	_, pb := h.do("GET", "/api/v1/playbooks/"+pbID, "", nil, true)
	v1 := pb["versions"].([]any)[0].(map[string]any)
	if base, ok := v1["base_version"]; !ok || base != float64(0) {
		t.Fatalf("base_version must be serialized as 0, got %v (present=%v)", base, ok)
	}
	if code, body := h.do("POST", "/api/admin/playbooks/"+pbID+"/versions/1/approve", "", map[string]string{"note": "ok"}, true); code != 200 {
		t.Fatalf("approve new playbook: %d %v", code, body)
	}
}

func TestWriterRegistersCommandsDirectly(t *testing.T) {
	h := newHarness(t)
	h.do("POST", "/api/admin/patrollers", "", map[string]any{"id": "web-01"}, true)
	_, st := h.do("GET", "/api/admin/settings", "", nil, true)
	if st["writer_apply"] != "direct" {
		t.Fatalf("default writer_apply = %v", st["writer_apply"])
	}
	_, wt := h.do("POST", "/api/admin/tokens", "", map[string]any{"name": "playbook-ai"}, true)
	writer := wt["secret"].(string)
	code, res := h.do("POST", "/api/v1/playbooks", writer, map[string]any{"name": "Win", "instructions": "check", "allowed_commands": []string{"Get-Service"}, "patrollers": []string{"web-01"}}, false)
	if code != 201 || res["applied"] != true {
		t.Fatalf("writer playbook should apply directly: %d %v", code, res)
	}
	pbID := res["playbook_id"].(string)
	code, res = h.do("POST", "/api/v1/playbooks/"+pbID+"/drafts", writer, map[string]any{"name": "Win", "instructions": "check", "allowed_commands": []string{"Get-Service", "Where-Object -Property", "Group-Object -Property"}, "patrollers": []string{"web-01"}, "base_version": 1, "reason": "aggregate output"}, false)
	if code != 201 || res["applied"] != true {
		t.Fatalf("writer command change should apply directly: %d %v", code, res)
	}
	if code, _ := h.do("PATCH", "/api/admin/settings", writer, map[string]string{"writer_apply": "direct"}, false); code != 401 {
		t.Fatal("writer must not change settings")
	}
}
