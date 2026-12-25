package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"

	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

const (
	argonMemory   = 64 * 1024
	argonTime     = 3
	argonThreads  = 2
	argonKeySize  = 32
	argonSaltSize = 16
)

type Session struct {
	ID        uuid.UUID
	User      domain.User
	Token     string
	CSRFToken string
	// csrfTokenRaw carries the CSRF token (derived from the session token) when
	// a request needs to re-issue it to the client (e.g. GET /me after a
	// reload). It is left empty on the login path, where the caller already
	// holds the token.
	csrfTokenRaw string
}

type Service struct {
	Store  *store.Store
	Config config.Config
}

func (s *Service) HashPassword(password string) (string, error) {
	minLength := s.Store.SystemSettingsValue().PasswordMinLength
	if minLength < 6 {
		minLength = 6
	}
	if len([]byte(password)) < minLength {
		return "", fmt.Errorf("password must be at least %d characters", minLength)
	}
	salt := make([]byte, argonSaltSize)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeySize)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonMemory, argonTime, argonThreads, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(hash)), nil
}

func (s *Service) VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return false
	}
	values := map[string]uint32{}
	for _, param := range params {
		pair := strings.SplitN(param, "=", 2)
		if len(pair) != 2 {
			return false
		}
		n, err := strconv.ParseUint(pair[1], 10, 32)
		if err != nil {
			return false
		}
		values[pair[0]] = uint32(n)
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	expected, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || values["m"] == 0 || values["t"] == 0 || values["p"] == 0 {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, values["t"], values["m"], uint8(values["p"]), uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func (s *Service) Bootstrap(ctx context.Context) error {
	var count int
	if err := s.Store.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	password, err := s.HashPassword(s.Config.BootstrapPassword)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	u := domain.User{ID: uuid.New(), Username: s.Config.BootstrapAdmin, DisplayName: "系统管理员", Role: domain.RoleAdmin, AccountType: "long", State: domain.AccountFirstLogin, Temporary: false, MustChangePassword: true, CreatedAt: now, UpdatedAt: now}
	return s.Store.CreateUser(ctx, u, password)
}

func (s *Service) Login(ctx context.Context, username, password, sourceIP, userAgent string) (Session, error) {
	u, encoded, err := s.Store.FindUserByUsername(ctx, strings.TrimSpace(username))
	if err != nil {
		return Session{}, errors.New("login failed")
	}
	now := time.Now().UTC()
	if u.ValidUntil != nil && !u.ValidUntil.After(now) {
		return Session{}, errors.New("login failed")
	}
	if u.State != domain.AccountActive && u.State != domain.AccountFirstLogin {
		return Session{}, errors.New("login failed")
	}
	var lockedUntil *time.Time
	var locked sql.NullTime
	if err := s.Store.DB.QueryRowContext(ctx, "SELECT failed_login_count, locked_until FROM users WHERE id = $1", u.ID).Scan(new(int), &locked); err == nil && locked.Valid && locked.Time.After(now) {
		return Session{}, errors.New("login temporarily locked")
	}
	if !s.VerifyPassword(encoded, password) {
		var failures int
		_ = s.Store.DB.QueryRowContext(ctx, "SELECT failed_login_count FROM users WHERE id = $1", u.ID).Scan(&failures)
		failures++
		settings := s.Store.SystemSettingsValue()
		if failures >= settings.LoginLimit {
			lockUntil := now.Add(settings.LoginLock())
			lockedUntil = &lockUntil
		}
		_ = s.Store.UpdateLoginFailure(ctx, u.ID, failures, lockedUntil)
		return Session{}, errors.New("login failed")
	}
	if err := s.Store.ClearLoginFailure(ctx, u.ID); err != nil {
		return Session{}, err
	}
	return s.createSession(ctx, u, sourceIP, userAgent)
}

// createSession mints a fresh session row and returns the populated Session.
// It is shared by Login and session rotation (password change) so both paths
// derive the CSRF token and expiry windows identically.
func (s *Service) createSession(ctx context.Context, u domain.User, sourceIP, userAgent string) (Session, error) {
	now := time.Now().UTC()
	token, err := config.NewToken(32)
	if err != nil {
		return Session{}, err
	}
	// The CSRF token is derived from the session token so it can be re-issued
	// after a page reload (the server recovers the session token from the
	// cookie on every request). The stored csrf_hash is kept for the existing
	// verification path but the live check uses the derived token.
	csrf := config.DeriveCSRFToken(s.Config.CSRFSecret, token)
	settings := s.Store.SystemSettingsValue()
	id := uuid.New()
	if err := s.Store.CreateSession(ctx, id, u.ID, token, csrf, now, now.Add(settings.SessionIdle()), now.Add(settings.SessionAbsolute()), sourceIP, userAgent); err != nil {
		return Session{}, err
	}
	return Session{ID: id, User: u, Token: token, CSRFToken: csrf}, nil
}

// RotateSession mints a brand-new session for an existing user without
// touching password or lockout state. The caller is responsible for revoking
// the old sessions first; this only creates the replacement so the client can
// keep working after a credential change.
func (s *Service) RotateSession(ctx context.Context, userID uuid.UUID, sourceIP, userAgent string) (Session, error) {
	u, err := s.Store.FindUser(ctx, userID)
	if err != nil {
		return Session{}, err
	}
	if u.State != domain.AccountActive && u.State != domain.AccountFirstLogin {
		return Session{}, errors.New("account is not active")
	}
	return s.createSession(ctx, u, sourceIP, userAgent)
}

// RawCSRFToken returns the CSRF token (derived from the session token) carried
// on this Session, for re-issue to the browser after a page reload. It falls
// back to CSRFToken so the login path (which sets CSRFToken) also works.
func (sess Session) RawCSRFToken() string {
	if sess.csrfTokenRaw != "" {
		return sess.csrfTokenRaw
	}
	return sess.CSRFToken
}

func (s *Service) FromRequest(ctx context.Context, token string) (Session, string, error) {
	if token == "" {
		return Session{}, "", errors.New("unauthenticated")
	}
	sessionID, userID, _, err := s.Store.FindSession(ctx, token, s.Store.SystemSettingsValue().SessionIdle())
	if err != nil {
		return Session{}, "", errors.New("unauthenticated")
	}
	u, err := s.Store.FindUser(ctx, userID)
	if err != nil {
		_ = s.Store.RevokeSession(ctx, sessionID)
		return Session{}, "", errors.New("unauthenticated")
	}
	if u.State != domain.AccountActive && u.State != domain.AccountFirstLogin {
		_ = s.Store.RevokeSession(ctx, sessionID)
		return Session{}, "", errors.New("unauthenticated")
	}
	// The CSRF token is derived from the session token, so it can be re-issued
	// after a page reload without being stored. The derived value is also what
	// withCSRF verifies against.
	csrf := config.DeriveCSRFToken(s.Config.CSRFSecret, token)
	return Session{ID: sessionID, User: u, Token: token, csrfTokenRaw: csrf}, csrf, nil
}

// RevalidateRequest verifies a live session without extending its idle window.
// It is intended for SSE connections that outlive the initial HTTP request.
func (s *Service) RevalidateRequest(ctx context.Context, token string) (Session, error) {
	sessionID, userID, _, _, err := s.Store.ValidateSession(ctx, token, s.Store.SystemSettingsValue().SessionIdle())
	if err != nil {
		return Session{}, errors.New("unauthenticated")
	}
	u, err := s.Store.FindUser(ctx, userID)
	if err != nil || (u.State != domain.AccountActive && u.State != domain.AccountFirstLogin) {
		_ = s.Store.RevokeSession(ctx, sessionID)
		return Session{}, errors.New("unauthenticated")
	}
	return Session{ID: sessionID, User: u, Token: token}, nil
}

// CSRFMatches reports whether the client-supplied value equals the CSRF token
// derived for this session. The token is derived (not stored), so the check
// recomputes it from the session token and compares in constant time.
func CSRFMatches(secret, sessionToken, value string) bool {
	if value == "" {
		return false
	}
	expected := config.DeriveCSRFToken(secret, sessionToken)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(value)) == 1
}

func SourceIP(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return remote
	}
	return host
}
