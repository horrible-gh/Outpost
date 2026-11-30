package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors returned to API callers. The HTTP layer maps them to status codes.
var (
	ErrNotFound     = errors.New("not found")
	ErrInvalid      = errors.New("invalid request")
	ErrConflict     = errors.New("conflict")
	ErrUnauthorized = errors.New("unauthorized")
	ErrForbidden    = errors.New("forbidden")
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func conflict(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, args...))
}

func notFound(what string) error { return fmt.Errorf("%w: %s", ErrNotFound, what) }

// Options configures a Service.
type Options struct {
	Dir string           // data directory
	Now func() time.Time // clock; defaults to time.Now
}

// Service is the single owner of Outpost state.
type Service struct {
	mu          sync.Mutex
	dir         string
	statePath   string
	journalDir  string
	now         func() time.Time
	state       State
	dirtyUsage  bool // token last-used timestamps changed but not yet flushed
	lastUsageAt time.Time
}

// Open loads (or initializes) the state stored in opts.Dir.
func Open(opts Options) (*Service, error) {
	if opts.Dir == "" {
		return nil, errors.New("data directory is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Service{
		dir:        opts.Dir,
		statePath:  filepath.Join(opts.Dir, "outpost-state.json"),
		journalDir: filepath.Join(opts.Dir, "journals"),
		now:        opts.Now,
	}
	if err := os.MkdirAll(s.journalDir, 0o700); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(s.statePath)
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.state = State{SchemaVersion: schemaVersion}
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, &s.state); err != nil {
			return nil, fmt.Errorf("state file %s is unreadable: %w", s.statePath, err)
		}
		if s.state.SchemaVersion > schemaVersion {
			return nil, fmt.Errorf("state file schema %d is newer than this build (%d)", s.state.SchemaVersion, schemaVersion)
		}
	}
	if s.state.Sequence == nil {
		s.state.Sequence = map[string]int64{}
	}
	return s, nil
}

func (s *Service) Dir() string { return s.dir }

// saveLocked writes the state atomically. Callers hold s.mu.
func (s *Service) saveLocked() error {
	s.state.SchemaVersion = schemaVersion
	data, err := json.MarshalIndent(&s.state, "", " ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(s.statePath, append(data, '\n')); err != nil {
		return err
	}
	s.dirtyUsage = false
	return nil
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// mutate runs fn under the lock and persists the state when fn succeeds.
// On failure the in-memory state is restored, so a rejected request never
// leaves partial changes behind.
func (s *Service) mutate(fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	backup, err := json.Marshal(&s.state)
	if err != nil {
		return err
	}
	if err := fn(); err != nil {
		var restored State
		if json.Unmarshal(backup, &restored) == nil {
			s.state = restored
		}
		return err
	}
	return s.saveLocked()
}

func (s *Service) view(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
}

func (s *Service) nextID(prefix string) string {
	s.state.Sequence[prefix]++
	return fmt.Sprintf("%s-%d", prefix, s.state.Sequence[prefix])
}

// FlushUsage persists pending token last-used timestamps. Usage updates are
// batched so routine authenticated reads do not rewrite the state file (and
// wear the SD card) on every request.
func (s *Service) FlushUsage() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirtyUsage {
		return nil
	}
	return s.saveLocked()
}

// ---------- small helpers ----------

func cleanList(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func sameSet(a, b []string) bool {
	a, b = cleanList(a), cleanList(b)
	if len(a) != len(b) {
		return false
	}
	sa := append([]string(nil), a...)
	sb := append([]string(nil), b...)
	sort.Strings(sa)
	sort.Strings(sb)
	for i := range sa {
		if sa[i] != sb[i] {
			return false
		}
	}
	return true
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func validID(id string) bool {
	if id == "" || len(id) > 48 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
