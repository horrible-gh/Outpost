package core

import "time"

type DirectiveInput struct {
	Title  string    `json:"title"`
	Body   string    `json:"body"`
	Target string    `json:"target"`
	Expiry string    `json:"expiry"`
	Until  time.Time `json:"until"`
}

func (s *Service) CreateDirective(in DirectiveInput) (Directive, error) {
	d := Directive{Title: clip(in.Title, 120), Body: clip(in.Body, 8000), Target: in.Target, Expiry: in.Expiry, Until: in.Until}
	if d.Title == "" || d.Body == "" {
		return d, invalid("directive title and body are required")
	}
	switch d.Expiry {
	case "":
		d.Expiry = ExpireOnce
	case ExpireOnce, ExpireManual:
		d.Until = time.Time{}
	case ExpireUntil:
		if d.Until.IsZero() {
			return d, invalid("until is required when expiry is %q", ExpireUntil)
		}
	default:
		return d, invalid("expiry must be once, until or manual")
	}
	err := s.mutate(func() error {
		if d.Target != "" && s.patrollerLocked(d.Target) == nil {
			return invalid("unknown patroller %q", d.Target)
		}
		now := s.now()
		if d.Expiry == ExpireUntil && !d.Until.After(now) {
			return invalid("until must be in the future")
		}
		d.ID, d.CreatedAt = s.nextID("dir"), now
		s.state.Directives = append(s.state.Directives, d)
		return nil
	})
	return d, err
}

func (s *Service) EndDirective(id string) error {
	return s.mutate(func() error {
		d := s.directiveLocked(id)
		if d == nil {
			return notFound("directive " + id)
		}
		if d.EndedAt.IsZero() {
			d.EndedAt = s.now()
		}
		return nil
	})
}

func (s *Service) Directives() []Directive {
	var out []Directive
	s.view(func() {
		s.expireDirectivesLocked(s.now())
		out = append(out, s.state.Directives...)
	})
	return out
}

func (s *Service) directiveLocked(id string) *Directive {
	for i := range s.state.Directives {
		if s.state.Directives[i].ID == id {
			return &s.state.Directives[i]
		}
	}
	return nil
}

func (d *Directive) handledBy(patrollerID string) bool {
	for _, h := range d.Handled {
		if h.PatrollerID == patrollerID {
			return true
		}
	}
	return false
}

// appliesTo reports whether the directive should be part of a mission for p.
func (d *Directive) appliesTo(patrollerID string, now time.Time) bool {
	if !d.EndedAt.IsZero() {
		return false
	}
	if d.Target != "" && d.Target != patrollerID {
		return false
	}
	switch d.Expiry {
	case ExpireUntil:
		return now.Before(d.Until)
	case ExpireOnce:
		return !d.handledBy(patrollerID)
	default:
		return true
	}
}

// expireDirectivesLocked ends directives whose period passed or whose
// one-time targets have all reported handling them.
func (s *Service) expireDirectivesLocked(now time.Time) bool {
	changed := false
	for i := range s.state.Directives {
		d := &s.state.Directives[i]
		if !d.EndedAt.IsZero() {
			continue
		}
		switch d.Expiry {
		case ExpireUntil:
			if !now.Before(d.Until) {
				d.EndedAt, changed = d.Until, true
			}
		case ExpireOnce:
			done := true
			if d.Target != "" {
				done = d.handledBy(d.Target)
			} else {
				for _, p := range s.state.Patrollers {
					if p.Enabled && !d.handledBy(p.ID) {
						done = false
					}
				}
			}
			if done && len(d.Handled) > 0 {
				d.EndedAt, changed = now, true
			}
		}
	}
	return changed
}
