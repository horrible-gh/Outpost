package core

import (
	"fmt"
	"strings"
)

const (
	maxInstructionsBytes = 64 * 1024
	maxAllowedCommands   = 100
	maxCommandLength     = 200
	defaultDeadline      = 60
)

// PlaybookInput is a complete playbook version. Every submission carries the
// full content, so a version can be applied without merging.
type PlaybookInput struct {
	Name            string   `json:"name"`
	Instructions    string   `json:"instructions"`
	AllowedCommands []string `json:"allowed_commands"`
	Patrollers      []string `json:"patrollers"`
	DeadlineMinutes int      `json:"deadline_minutes"`
	Reason          string   `json:"reason"`
	BaseVersion     int      `json:"base_version"`
}

// Approval rule. By default (WriterApplyDirect) every writer submission applies
// immediately. With WriterApplyReview, a writer's change to allowed commands
// or to the patrollers a playbook applies to, and any new playbook from a
// writer, waits for the administrator, because those fields decide what each
// patroller is permitted to run. The administrator's own edits always apply.
func approvalReasons(active *PlaybookVersion, next PlaybookVersion) []string {
	if active == nil {
		return []string{"new_playbook"}
	}
	var reasons []string
	if !sameSet(active.AllowedCommands, next.AllowedCommands) {
		reasons = append(reasons, "allowed_commands_changed")
	}
	if !sameSet(active.Patrollers, next.Patrollers) {
		reasons = append(reasons, "patrollers_changed")
	}
	return reasons
}

func (s *Service) buildVersionLocked(in PlaybookInput) (PlaybookVersion, error) {
	v := PlaybookVersion{
		Name:            clip(in.Name, 80),
		Instructions:    strings.TrimSpace(strings.ReplaceAll(in.Instructions, "\r\n", "\n")),
		AllowedCommands: cleanList(in.AllowedCommands),
		Patrollers:      cleanList(in.Patrollers),
		DeadlineMinutes: in.DeadlineMinutes,
		Reason:          clip(in.Reason, 4000),
		BaseVersion:     in.BaseVersion,
	}
	if v.Name == "" {
		return v, invalid("playbook name is required")
	}
	if v.Instructions == "" {
		return v, invalid("instructions are required")
	}
	if len(v.Instructions) > maxInstructionsBytes {
		return v, invalid("instructions exceed %d bytes", maxInstructionsBytes)
	}
	if len(v.AllowedCommands) > maxAllowedCommands {
		return v, invalid("at most %d allowed commands", maxAllowedCommands)
	}
	for _, c := range v.AllowedCommands {
		if len(c) > maxCommandLength || strings.ContainsAny(c, "\n\r") {
			return v, invalid("allowed command %q is too long or spans lines", clip(c, 40))
		}
	}
	for _, id := range v.Patrollers {
		if s.patrollerLocked(id) == nil {
			return v, invalid("unknown patroller %q", id)
		}
	}
	if v.DeadlineMinutes == 0 {
		v.DeadlineMinutes = defaultDeadline
	}
	if v.DeadlineMinutes < 15 || v.DeadlineMinutes > 24*60 {
		return v, invalid("deadline_minutes must be between 15 and 1440")
	}
	return v, nil
}

// SubmitResult tells the caller whether the version was applied or is waiting.
type SubmitResult struct {
	PlaybookID string          `json:"playbook_id"`
	Version    PlaybookVersion `json:"version"`
	Applied    bool            `json:"applied"`
}

// CreatePlaybook adds a playbook. A writer's new playbook always waits for approval.
func (s *Service) CreatePlaybook(actor Actor, in PlaybookInput) (SubmitResult, error) {
	var out SubmitResult
	err := s.mutate(func() error {
		v, err := s.buildVersionLocked(in)
		if err != nil {
			return err
		}
		pb := Playbook{ID: s.nextID("pb"), CreatedAt: s.now()}
		v.Version, v.Author, v.CreatedAt, v.BaseVersion = 1, actor, s.now(), 0
		if actor.Kind == "admin" || !s.state.Settings.writerNeedsReview() {
			v.Status = VersionActive
		} else {
			v.Status = VersionPending
			v.ApprovalReasons = approvalReasons(nil, v)
		}
		pb.Versions = append(pb.Versions, v)
		s.state.Playbooks = append(s.state.Playbooks, pb)
		out = SubmitResult{PlaybookID: pb.ID, Version: v, Applied: v.Status == VersionActive}
		return nil
	})
	return out, err
}

// SubmitVersion adds a new version to an existing playbook.
func (s *Service) SubmitVersion(actor Actor, playbookID string, in PlaybookInput) (SubmitResult, error) {
	var out SubmitResult
	err := s.mutate(func() error {
		pb := s.playbookLocked(playbookID)
		if pb == nil {
			return notFound("playbook " + playbookID)
		}
		v, err := s.buildVersionLocked(in)
		if err != nil {
			return err
		}
		active := pb.Active()
		activeVersion := 0
		if active != nil {
			activeVersion = active.Version
		}
		if v.BaseVersion == 0 {
			v.BaseVersion = activeVersion
		}
		if v.BaseVersion != activeVersion {
			return conflict("draft is based on v%d but v%d is active; read the playbook again", v.BaseVersion, activeVersion)
		}
		v.Version = pb.Versions[len(pb.Versions)-1].Version + 1
		v.Author, v.CreatedAt = actor, s.now()
		var reasons []string
		if s.state.Settings.writerNeedsReview() {
			reasons = approvalReasons(active, v)
		}
		now := s.now()
		// A newer submission replaces any draft still waiting.
		for i := range pb.Versions {
			if pb.Versions[i].Status == VersionPending {
				pb.Versions[i].Status = VersionSuperseded
				pb.Versions[i].DecidedAt = now
				pb.Versions[i].DecidedBy = &SystemActor
				pb.Versions[i].DecisionNote = fmt.Sprintf("replaced by v%d", v.Version)
			}
		}
		if actor.Kind == "admin" || len(reasons) == 0 {
			if active != nil {
				active.Status = VersionSuperseded
			}
			v.Status = VersionActive
		} else {
			v.Status = VersionPending
			v.ApprovalReasons = reasons
		}
		pb.Versions = append(pb.Versions, v)
		out = SubmitResult{PlaybookID: pb.ID, Version: v, Applied: v.Status == VersionActive}
		return nil
	})
	return out, err
}

// DecideVersion approves or rejects a pending version.
func (s *Service) DecideVersion(admin Actor, playbookID string, version int, approve bool, note string) (PlaybookVersion, error) {
	var out PlaybookVersion
	err := s.mutate(func() error {
		pb := s.playbookLocked(playbookID)
		if pb == nil {
			return notFound("playbook " + playbookID)
		}
		var target *PlaybookVersion
		for i := range pb.Versions {
			if pb.Versions[i].Version == version {
				target = &pb.Versions[i]
			}
		}
		if target == nil {
			return notFound(fmt.Sprintf("playbook %s v%d", playbookID, version))
		}
		if target.Status != VersionPending {
			return conflict("v%d is %s, not pending", version, target.Status)
		}
		active := pb.Active()
		now := s.now()
		if approve {
			activeVersion := 0
			if active != nil {
				activeVersion = active.Version
			}
			if target.BaseVersion != activeVersion {
				return conflict("draft was written against v%d but v%d is active now", target.BaseVersion, activeVersion)
			}
			for _, id := range target.Patrollers {
				if s.patrollerLocked(id) == nil {
					return conflict("patroller %s no longer exists", id)
				}
			}
			if active != nil {
				active.Status = VersionSuperseded
			}
			target.Status = VersionActive
		} else {
			target.Status = VersionRejected
		}
		a := admin
		target.DecidedAt, target.DecidedBy, target.DecisionNote = now, &a, clip(note, 2000)
		out = *target
		return nil
	})
	return out, err
}

func (s *Service) DeletePlaybook(id string) error {
	return s.mutate(func() error {
		for i := range s.state.Playbooks {
			if s.state.Playbooks[i].ID == id {
				s.state.Playbooks = append(s.state.Playbooks[:i], s.state.Playbooks[i+1:]...)
				return nil
			}
		}
		return notFound("playbook " + id)
	})
}

func (s *Service) Playbooks() []Playbook {
	var out []Playbook
	s.view(func() {
		for _, pb := range s.state.Playbooks {
			cp := pb
			cp.Versions = append([]PlaybookVersion(nil), pb.Versions...)
			out = append(out, cp)
		}
	})
	return out
}

func (s *Service) Playbook(id string) (Playbook, error) {
	var out Playbook
	var ok bool
	s.view(func() {
		if pb := s.playbookLocked(id); pb != nil {
			out = *pb
			out.Versions = append([]PlaybookVersion(nil), pb.Versions...)
			ok = true
		}
	})
	if !ok {
		return Playbook{}, notFound("playbook " + id)
	}
	return out, nil
}

// PendingCount is the number of versions waiting for approval.
func (s *Service) PendingCount() int {
	n := 0
	s.view(func() {
		for _, pb := range s.state.Playbooks {
			for _, v := range pb.Versions {
				if v.Status == VersionPending {
					n++
				}
			}
		}
	})
	return n
}

func (s *Service) playbookLocked(id string) *Playbook {
	for i := range s.state.Playbooks {
		if s.state.Playbooks[i].ID == id {
			return &s.state.Playbooks[i]
		}
	}
	return nil
}
