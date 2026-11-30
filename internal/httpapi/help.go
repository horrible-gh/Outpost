package httpapi

import (
	"errors"
	"net/http"
	"os"

	"github.com/horrible-gh/Outpost/internal/core"
)

type helpRoute struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Auth    string `json:"auth"`
	Summary string `json:"summary"`
	Body    string `json:"body,omitempty"`
}

func (s *Server) handleHelp(w http.ResponseWriter, r *http.Request, _ core.Actor, _ core.Token) {
	routes := make([]helpRoute, 0, len(s.routes))
	for _, rt := range s.routes {
		routes = append(routes, helpRoute{Method: rt.Method, Path: rt.Path, Auth: rt.Auth.String(), Summary: rt.Summary, Body: rt.Body})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":    "Outpost",
		"purpose": "Outpost keeps patrol playbooks and receives patrol journals written by AI patrollers. It does not run checks or call AI itself.",
		"roles": map[string]string{
			"admin":     "The operator, signed in to the web console. Approves playbook drafts, manages patrollers, tokens, directives and issues.",
			"patroller": "One server's AI patrol. Gets its mission and submits one journal per mission. Cannot read other patrollers' data.",
			"writer":    "An AI that maintains playbooks. Reads playbooks, journals and issues; proposes playbook versions.",
		},
		"patroller_workflow": []string{
			"First run only: POST /api/v1/enroll with the registration token issued in the web console; store the returned credential securely.",
			"GET /api/v1/missions/next with Authorization: Bearer <credential>.",
			"Follow guardrails. Handle directives, then open_issues and carry_next, then each playbook's instructions.",
			"Run only commands in allowed_commands; the patroller's own environment must enforce this list.",
			"POST /api/v1/journals before mission.deadline. A late journal is accepted and recorded as late.",
			"Renew the credential with POST /api/v1/credential/renew before it expires.",
		},
		"writer_workflow": []string{
			"GET /api/v1/playbooks and recent /api/v1/journals and /api/v1/issues to decide what to change.",
			"POST /api/v1/playbooks/{id}/drafts with the full new content (instructions, allowed_commands, patrollers), base_version set to the active version, and a reason.",
			"201 Created means it was applied; 202 Accepted means the administrator requires review and it waits for approval.",
		},
		"approval_rule": approvalRule(s.svc.Settings()),
		"guardrails":    core.Guardrails,
		"errors":        "Errors are JSON {\"error\": message}. 400 invalid input, 401 missing or bad credential, 403 forbidden, 404 not found, 409 conflict (state changed; re-read), 413 body too large, 429 too many attempts.",
		"routes":        routes,
	})
}

func approvalRule(st core.Settings) string {
	if st.WriterApply == core.WriterApplyReview {
		return "Review mode: a writer's change to allowed_commands or patrollers, and any new playbook from a writer, waits for administrator approval. Instruction-only changes apply immediately."
	}
	return "Direct mode: every writer submission, including allowed_commands and patrollers, applies immediately. Each version records its author and the previous version stays in the history."
}

func removeFile(path string) error {
	if path == "" {
		return nil
	}
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
