package core

import (
	"strings"
	"time"
)

type PatrollerInput struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	WindowStart   *int   `json:"window_start_minute"`
	WindowMinutes *int   `json:"window_minutes"`
	Enabled       *bool  `json:"enabled"`
}

func validateWindow(start, minutes int) error {
	if start < 0 || start >= 24*60 {
		return invalid("window_start_minute must be between 0 and 1439")
	}
	if minutes < 10 || minutes > 24*60 {
		return invalid("window_minutes must be between 10 and 1440")
	}
	return nil
}

func (s *Service) CreatePatroller(in PatrollerInput) (Patroller, error) {
	id := strings.ToLower(strings.TrimSpace(in.ID))
	if !validID(id) {
		return Patroller{}, invalid("patroller id must be 1-48 characters of a-z, 0-9, '-', '_' or '.'")
	}
	p := Patroller{ID: id, Label: clip(in.Label, 64), WindowStart: 3 * 60, WindowMinutes: 60, Enabled: true}
	if in.WindowStart != nil {
		p.WindowStart = *in.WindowStart
	}
	if in.WindowMinutes != nil {
		p.WindowMinutes = *in.WindowMinutes
	}
	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}
	if err := validateWindow(p.WindowStart, p.WindowMinutes); err != nil {
		return Patroller{}, err
	}
	err := s.mutate(func() error {
		if s.patrollerLocked(id) != nil {
			return conflict("patroller %s already exists", id)
		}
		p.CreatedAt = s.now()
		s.state.Patrollers = append(s.state.Patrollers, p)
		return nil
	})
	return p, err
}

func (s *Service) UpdatePatroller(id string, in PatrollerInput) (Patroller, error) {
	var out Patroller
	err := s.mutate(func() error {
		p := s.patrollerLocked(id)
		if p == nil {
			return notFound("patroller " + id)
		}
		if in.Label != "" {
			p.Label = clip(in.Label, 64)
		}
		start, minutes := p.WindowStart, p.WindowMinutes
		if in.WindowStart != nil {
			start = *in.WindowStart
		}
		if in.WindowMinutes != nil {
			minutes = *in.WindowMinutes
		}
		if err := validateWindow(start, minutes); err != nil {
			return err
		}
		p.WindowStart, p.WindowMinutes = start, minutes
		if in.Enabled != nil {
			p.Enabled = *in.Enabled
		}
		out = *p
		return nil
	})
	return out, err
}

// DeletePatroller removes a patroller and revokes its credentials. Its
// journals and issues are kept as history.
func (s *Service) DeletePatroller(id string) error {
	return s.mutate(func() error {
		idx := -1
		for i := range s.state.Patrollers {
			if s.state.Patrollers[i].ID == id {
				idx = i
			}
		}
		if idx < 0 {
			return notFound("patroller " + id)
		}
		s.state.Patrollers = append(s.state.Patrollers[:idx], s.state.Patrollers[idx+1:]...)
		now := s.now()
		for i := range s.state.Tokens {
			if s.state.Tokens[i].PatrollerID == id && s.state.Tokens[i].RevokedAt.IsZero() {
				s.state.Tokens[i].RevokedAt = now
			}
		}
		return nil
	})
}

func (s *Service) Patrollers() []Patroller {
	var out []Patroller
	s.view(func() { out = append(out, s.state.Patrollers...) })
	return out
}

func (s *Service) patrollerLocked(id string) *Patroller {
	for i := range s.state.Patrollers {
		if s.state.Patrollers[i].ID == id {
			return &s.state.Patrollers[i]
		}
	}
	return nil
}

// windowAround returns the patrol window that contains t or most recently
// started before t, in t's location.
func windowAround(p Patroller, t time.Time) (time.Time, time.Time) {
	midnight := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	start := midnight.Add(time.Duration(p.WindowStart) * time.Minute)
	if start.After(t) {
		start = start.AddDate(0, 0, -1)
	}
	return start, start.Add(time.Duration(p.WindowMinutes) * time.Minute)
}
