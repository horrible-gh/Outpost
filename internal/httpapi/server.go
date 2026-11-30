// Package httpapi exposes Outpost over HTTP: a session-protected admin API
// for the web console, and bearer-token APIs for patrollers and playbook
// writers. /api/help describes every route so AI callers can discover the
// contract from the running server.
package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/horrible-gh/Outpost/internal/core"
)

const (
	sessionCookie  = "outpost_session"
	csrfHeader     = "X-Outpost-Request"
	maxBodyDefault = 64 * 1024
	maxBodyJournal = 640 * 1024
)

type Config struct {
	Service        *core.Service
	SetupTokenPath string // file holding the one-time admin setup token; empty disables web setup
	UI             http.Handler
	SecureCookies  bool // set when served over HTTPS
}

type Server struct {
	svc     *core.Service
	cfg     Config
	routes  []route
	mux     *http.ServeMux
	limiter *loginLimiter
}

type authKind int

const (
	authNone authKind = iota
	authAdmin
	authPatroller
	authWriter
	authReader // admin session or writer token
)

func (a authKind) String() string {
	switch a {
	case authAdmin:
		return "admin session (web console)"
	case authPatroller:
		return "Bearer patroller credential"
	case authWriter:
		return "Bearer playbook-writer token"
	case authReader:
		return "admin session or Bearer playbook-writer token"
	default:
		return "none"
	}
}

type route struct {
	Method  string
	Path    string
	Auth    authKind
	Summary string
	Body    string
	MaxBody int64
	handler func(w http.ResponseWriter, r *http.Request, actor core.Actor, tok core.Token)
}

func New(cfg Config) *Server {
	s := &Server{svc: cfg.Service, cfg: cfg, mux: http.NewServeMux(), limiter: newLoginLimiter()}
	s.routes = s.routeTable()
	for _, rt := range s.routes {
		rt := rt
		s.mux.HandleFunc(rt.Method+" "+rt.Path, func(w http.ResponseWriter, r *http.Request) { s.serveRoute(rt, w, r) })
	}
	if cfg.UI != nil {
		s.mux.Handle("GET /", cfg.UI)
	}
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) serveRoute(rt route, w http.ResponseWriter, r *http.Request) {
	limit := rt.MaxBody
	if limit == 0 {
		limit = maxBodyDefault
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
	}

	var actor core.Actor
	var tok core.Token
	switch rt.Auth {
	case authNone:
	case authAdmin:
		a, ok := s.adminFromRequest(w, r)
		if !ok {
			return
		}
		actor = a
	case authPatroller, authWriter:
		a, t, ok := s.svc.Authenticate(bearer(r))
		want := core.TokenPatroller
		if rt.Auth == authWriter {
			want = core.TokenWriter
		}
		if !ok || t.Kind != want {
			writeError(w, http.StatusUnauthorized, "a valid "+rt.Auth.String()+" is required")
			return
		}
		actor, tok = a, t
	case authReader:
		if b := bearer(r); b != "" {
			a, t, ok := s.svc.Authenticate(b)
			if !ok || t.Kind != core.TokenWriter {
				writeError(w, http.StatusUnauthorized, "a valid playbook-writer token is required")
				return
			}
			actor, tok = a, t
		} else {
			a, ok := s.adminFromRequest(w, r)
			if !ok {
				return
			}
			actor = a
		}
	}
	rt.handler(w, r, actor, tok)
}

// adminFromRequest validates the session cookie and, for state-changing
// requests, a same-origin check. Browsers cannot attach the custom header to a
// cross-site request without a CORS preflight, which Outpost never grants.
func (s *Server) adminFromRequest(w http.ResponseWriter, r *http.Request) (core.Actor, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "sign in first")
		return core.Actor{}, false
	}
	actor, ok := s.svc.Session(c.Value)
	if !ok {
		writeError(w, http.StatusUnauthorized, "session expired; sign in again")
		return core.Actor{}, false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !sameOrigin(r) {
			writeError(w, http.StatusForbidden, "cross-site request refused")
			return core.Actor{}, false
		}
	}
	return actor, true
}

func sameOrigin(r *http.Request) bool {
	if r.Header.Get(csrfHeader) != "1" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// ---------- JSON helpers ----------

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	ct := r.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return false
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("body exceeds %d bytes", tooBig.Limit))
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, core.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, core.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, core.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, core.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, core.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	default:
		slog.Error("request failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

// ---------- login rate limiting ----------

type loginLimiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
}

const (
	loginWindow   = 10 * time.Minute
	loginMaxFails = 5
)

func newLoginLimiter() *loginLimiter { return &loginLimiter{failures: map[string][]time.Time{}} }

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (l *loginLimiter) blocked(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	recent := l.failures[ip][:0]
	for _, t := range l.failures[ip] {
		if now.Sub(t) < loginWindow {
			recent = append(recent, t)
		}
	}
	l.failures[ip] = recent
	return len(recent) >= loginMaxFails
}

func (l *loginLimiter) fail(ip string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures[ip] = append(l.failures[ip], now)
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, ip)
}

// ---------- setup token ----------

// EnsureSetupToken writes a one-time setup token while no administrator exists.
func EnsureSetupToken(svc *core.Service, path string) (bool, error) {
	if !svc.NeedsSetup() {
		_ = os.Remove(path)
		return false, nil
	}
	if data, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(data))) > 20 {
		return true, nil
	}
	return true, os.WriteFile(path, []byte(core.NewSecret("ops_")+"\n"), 0o600)
}

func (s *Server) checkSetupToken(given string) bool {
	if s.cfg.SetupTokenPath == "" {
		return false
	}
	data, err := os.ReadFile(s.cfg.SetupTokenPath)
	if err != nil {
		return false
	}
	want := strings.TrimSpace(string(data))
	return want != "" && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(given)), []byte(want)) == 1
}
