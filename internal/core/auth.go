package core

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"
)

const (
	passwordIterations = 210_000
	minPasswordLength  = 12
	sessionLifetime    = 12 * time.Hour
	enrollmentLifetime = 24 * time.Hour
	patrollerLifetime  = 180 * 24 * time.Hour
	defaultWriterLife  = 180 * 24 * time.Hour
	maxWriterLife      = 730 * 24 * time.Hour
	usageFlushInterval = 10 * time.Minute
)

// NewSecret returns a random URL-safe secret with the given prefix.
func NewSecret(prefix string) string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b[:])
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func hashPassword(password, salt string, iterations int) (string, error) {
	key, err := pbkdf2.Key(sha256.New, password, []byte(salt), iterations, 32)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(key), nil
}

// ---------- administrator ----------

func (s *Service) NeedsSetup() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Admin == nil
}

// SetupAdmin creates the single administrator. It only works while none exists.
func (s *Service) SetupAdmin(login, password string) error {
	login = strings.TrimSpace(login)
	if !validID(strings.ToLower(login)) {
		return invalid("login must be 1-48 characters of a-z, 0-9, '-', '_' or '.'")
	}
	if len([]rune(password)) < minPasswordLength {
		return invalid("password must be at least %d characters", minPasswordLength)
	}
	salt := NewSecret("")
	hash, err := hashPassword(password, salt, passwordIterations)
	if err != nil {
		return err
	}
	return s.mutate(func() error {
		if s.state.Admin != nil {
			return conflict("administrator already exists")
		}
		s.state.Admin = &AdminAccount{Login: strings.ToLower(login), PasswordHash: hash, Salt: salt, Iterations: passwordIterations, UpdatedAt: s.now()}
		return nil
	})
}

// Login verifies the administrator password and returns a new session secret.
func (s *Service) Login(login, password string) (string, time.Time, error) {
	s.mu.Lock()
	admin := s.state.Admin
	s.mu.Unlock()
	if admin == nil {
		return "", time.Time{}, ErrUnauthorized
	}
	hash, err := hashPassword(password, admin.Salt, admin.Iterations)
	if err != nil {
		return "", time.Time{}, err
	}
	loginOK := subtle.ConstantTimeCompare([]byte(strings.ToLower(strings.TrimSpace(login))), []byte(admin.Login)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(hash), []byte(admin.PasswordHash)) == 1
	if !loginOK || !passOK {
		return "", time.Time{}, ErrUnauthorized
	}
	secret := NewSecret("os_")
	now := s.now()
	expires := now.Add(sessionLifetime)
	err = s.mutate(func() error {
		kept := s.state.Sessions[:0]
		for _, sess := range s.state.Sessions {
			if now.Before(sess.ExpiresAt) {
				kept = append(kept, sess)
			}
		}
		s.state.Sessions = append(kept, Session{TokenHash: hashSecret(secret), CreatedAt: now, ExpiresAt: expires})
		return nil
	})
	return secret, expires, err
}

// ChangePassword replaces the administrator password and ends every session.
func (s *Service) ChangePassword(current, next string) error {
	if len([]rune(next)) < minPasswordLength {
		return invalid("password must be at least %d characters", minPasswordLength)
	}
	s.mu.Lock()
	admin := s.state.Admin
	s.mu.Unlock()
	if admin == nil {
		return ErrUnauthorized
	}
	hash, err := hashPassword(current, admin.Salt, admin.Iterations)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(hash), []byte(admin.PasswordHash)) != 1 {
		return ErrUnauthorized
	}
	salt := NewSecret("")
	newHash, err := hashPassword(next, salt, passwordIterations)
	if err != nil {
		return err
	}
	return s.mutate(func() error {
		s.state.Admin.Salt, s.state.Admin.PasswordHash = salt, newHash
		s.state.Admin.Iterations = passwordIterations
		s.state.Admin.UpdatedAt = s.now()
		s.state.Sessions = nil
		return nil
	})
}

// Session validates a session secret.
func (s *Service) Session(secret string) (Actor, bool) {
	if secret == "" {
		return Actor{}, false
	}
	h := hashSecret(secret)
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sess := range s.state.Sessions {
		if subtle.ConstantTimeCompare([]byte(sess.TokenHash), []byte(h)) == 1 && now.Before(sess.ExpiresAt) && s.state.Admin != nil {
			return Actor{Kind: "admin", ID: s.state.Admin.Login, Name: s.state.Admin.Login}, true
		}
	}
	return Actor{}, false
}

func (s *Service) Logout(secret string) error {
	h := hashSecret(secret)
	return s.mutate(func() error {
		kept := s.state.Sessions[:0]
		for _, sess := range s.state.Sessions {
			if sess.TokenHash != h {
				kept = append(kept, sess)
			}
		}
		s.state.Sessions = kept
		return nil
	})
}

// ---------- API tokens ----------

// Authenticate resolves a bearer token to an actor. Enrollment tokens are not
// accepted here; they can only be exchanged through Enroll.
func (s *Service) Authenticate(secret string) (Actor, Token, bool) {
	if secret == "" {
		return Actor{}, Token{}, false
	}
	h := hashSecret(secret)
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Tokens {
		t := &s.state.Tokens[i]
		if subtle.ConstantTimeCompare([]byte(t.Hash), []byte(h)) != 1 {
			continue
		}
		if !t.Active(now) || t.Kind == TokenEnrollment {
			return Actor{}, Token{}, false
		}
		actor := Actor{Kind: t.Kind, ID: t.ID, Name: t.Name}
		if t.Kind == TokenPatroller {
			p := s.patrollerLocked(t.PatrollerID)
			if p == nil || !p.Enabled {
				return Actor{}, Token{}, false
			}
			actor.ID = p.ID
			actor.Name = p.ID
			p.LastSeenAt = now
		}
		t.LastUsedAt = now
		s.dirtyUsage = true
		if now.Sub(s.lastUsageAt) > usageFlushInterval {
			s.lastUsageAt = now
			_ = s.saveLocked()
		}
		return actor, *t, true
	}
	return Actor{}, Token{}, false
}

// IssuedToken is returned once, when a token is created.
type IssuedToken struct {
	Token  Token  `json:"token"`
	Secret string `json:"secret"`
}

// IssueEnrollmentToken creates a one-time registration token for a patroller.
func (s *Service) IssueEnrollmentToken(patrollerID string) (IssuedToken, error) {
	secret := NewSecret("ope_")
	var out IssuedToken
	err := s.mutate(func() error {
		if s.patrollerLocked(patrollerID) == nil {
			return notFound("patroller " + patrollerID)
		}
		now := s.now()
		// Only the newest registration token for a patroller stays usable.
		for i := range s.state.Tokens {
			t := &s.state.Tokens[i]
			if t.Kind == TokenEnrollment && t.PatrollerID == patrollerID && t.RevokedAt.IsZero() {
				t.RevokedAt = now
			}
		}
		t := Token{ID: s.nextID("tok"), Name: patrollerID + " registration", Kind: TokenEnrollment, PatrollerID: patrollerID, Hash: hashSecret(secret), CreatedAt: now, ExpiresAt: now.Add(enrollmentLifetime)}
		s.state.Tokens = append(s.state.Tokens, t)
		out = IssuedToken{Token: t, Secret: secret}
		return nil
	})
	return out, err
}

// Enroll exchanges a registration token for a patroller credential.
func (s *Service) Enroll(registration string) (IssuedToken, error) {
	h := hashSecret(registration)
	secret := NewSecret("opp_")
	var out IssuedToken
	err := s.mutate(func() error {
		now := s.now()
		for i := range s.state.Tokens {
			t := &s.state.Tokens[i]
			if t.Kind != TokenEnrollment || subtle.ConstantTimeCompare([]byte(t.Hash), []byte(h)) != 1 {
				continue
			}
			if !t.Active(now) {
				return ErrUnauthorized
			}
			t.RevokedAt = now // single use
			t.LastUsedAt = now
			p := s.patrollerLocked(t.PatrollerID)
			if p == nil {
				return ErrUnauthorized
			}
			cred := Token{ID: s.nextID("tok"), Name: p.ID, Kind: TokenPatroller, PatrollerID: p.ID, Hash: hashSecret(secret), CreatedAt: now, ExpiresAt: now.Add(patrollerLifetime)}
			s.state.Tokens = append(s.state.Tokens, cred)
			out = IssuedToken{Token: cred, Secret: secret}
			return nil
		}
		return ErrUnauthorized
	})
	return out, err
}

// RenewCredential replaces a patroller credential with a fresh one.
func (s *Service) RenewCredential(tokenID string) (IssuedToken, error) {
	secret := NewSecret("opp_")
	var out IssuedToken
	err := s.mutate(func() error {
		now := s.now()
		old := s.tokenLocked(tokenID)
		if old == nil || old.Kind != TokenPatroller || !old.Active(now) {
			return ErrUnauthorized
		}
		old.RevokedAt = now
		cred := Token{ID: s.nextID("tok"), Name: old.Name, Kind: TokenPatroller, PatrollerID: old.PatrollerID, Hash: hashSecret(secret), CreatedAt: now, ExpiresAt: now.Add(patrollerLifetime)}
		s.state.Tokens = append(s.state.Tokens, cred)
		out = IssuedToken{Token: cred, Secret: secret}
		return nil
	})
	return out, err
}

// IssueWriterToken creates a playbook-writer API token.
func (s *Service) IssueWriterToken(name string, lifetime time.Duration) (IssuedToken, error) {
	name = clip(name, 64)
	if name == "" {
		return IssuedToken{}, invalid("token name is required")
	}
	if lifetime <= 0 {
		lifetime = defaultWriterLife
	}
	if lifetime > maxWriterLife {
		return IssuedToken{}, invalid("token lifetime is limited to %d days", int(maxWriterLife.Hours()/24))
	}
	secret := NewSecret("opw_")
	var out IssuedToken
	err := s.mutate(func() error {
		now := s.now()
		t := Token{ID: s.nextID("tok"), Name: name, Kind: TokenWriter, Hash: hashSecret(secret), CreatedAt: now, ExpiresAt: now.Add(lifetime)}
		s.state.Tokens = append(s.state.Tokens, t)
		out = IssuedToken{Token: t, Secret: secret}
		return nil
	})
	return out, err
}

func (s *Service) RevokeToken(id string) error {
	return s.mutate(func() error {
		t := s.tokenLocked(id)
		if t == nil {
			return notFound("token " + id)
		}
		if t.RevokedAt.IsZero() {
			t.RevokedAt = s.now()
		}
		return nil
	})
}

// Tokens lists tokens without their hashes, newest first.
func (s *Service) Tokens() []Token {
	var out []Token
	s.view(func() {
		for _, t := range s.state.Tokens {
			t.Hash = ""
			out = append(out, t)
		}
	})
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (s *Service) tokenLocked(id string) *Token {
	for i := range s.state.Tokens {
		if s.state.Tokens[i].ID == id {
			return &s.state.Tokens[i]
		}
	}
	return nil
}
