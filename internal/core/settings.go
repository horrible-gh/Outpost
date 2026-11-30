package core

func (s *Service) Settings() Settings {
	var out Settings
	s.view(func() { out = s.state.Settings })
	if out.WriterApply == "" {
		out.WriterApply = WriterApplyDirect
	}
	return out
}

func (s *Service) UpdateSettings(in Settings) (Settings, error) {
	switch in.WriterApply {
	case WriterApplyDirect, WriterApplyReview:
	default:
		return Settings{}, invalid("writer_apply must be %q or %q", WriterApplyDirect, WriterApplyReview)
	}
	err := s.mutate(func() error {
		s.state.Settings = in
		return nil
	})
	return in, err
}
