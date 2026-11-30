package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"docompose/internal/secret"
	"docompose/internal/store"
)

const SessionCookie = "docompose_session"

var ErrUnauthorized = errors.New("unauthorized")
var ErrForbidden = errors.New("forbidden")
var ErrInvalidCredentials = errors.New("invalid credentials")
var ErrRateLimited = errors.New("too many login attempts")
var ErrTOTPRequired = errors.New("totp required")
var ErrInvalidTOTP = errors.New("invalid totp code")

type User struct {
	ID         int64    `json:"id"`
	Username   string   `json:"username"`
	Role       string   `json:"role"`
	CSRF       string   `json:"csrf_token,omitempty"`
	StackScope []string `json:"stack_scope,omitempty"`
	SessionID  int64    `json:"-"`
	TokenID    int64    `json:"-"`
	ViaToken   bool     `json:"-"`
}

type Service struct {
	Store        *store.Store
	SecureCookie bool
	SessionTTL   time.Duration
	SecretKey    [32]byte
	loginMu      sync.Mutex
	loginFails   map[string]loginFail
}

type loginFail struct {
	count int
	until time.Time
}

const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 2
	argonKeyLen  = 32
)

func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", errors.New("password must be at least 8 characters")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash)), nil
}

func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "argon2id" || parts[1] != "v=19" {
		return false
	}
	var memory uint32
	var timeCost uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[2], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, timeCost, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func NewToken(bytesLen int) (string, error) {
	b := make([]byte, bytesLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func TokenPrefix(token string) string {
	if len(token) <= 10 {
		return token
	}
	return token[:10]
}

func (s *Service) Login(w http.ResponseWriter, r *http.Request, username, password string) (*User, error) {
	return s.LoginWithTOTP(w, r, username, password, "")
}

func (s *Service) LoginWithTOTP(w http.ResponseWriter, r *http.Request, username, password, totpCode string) (*User, error) {
	if s.blocked(clientIP(r)) {
		return nil, ErrRateLimited
	}
	u, err := s.Store.GetAdminByUsername(r.Context(), username)
	if err != nil || !VerifyPassword(u.PasswordHash, password) {
		s.recordFailure(clientIP(r))
		return nil, ErrInvalidCredentials
	}
	if u.TOTPEnabled {
		if strings.TrimSpace(totpCode) == "" {
			return nil, ErrTOTPRequired
		}
		plain, err := secret.Decrypt(s.SecretKey, u.TOTPSecretEnc)
		if err != nil {
			return nil, ErrInvalidTOTP
		}
		if !VerifyTOTP(plain, totpCode) {
			s.recordFailure(clientIP(r))
			return nil, ErrInvalidTOTP
		}
	}
	s.clearFailures(clientIP(r))
	token, err := NewToken(32)
	if err != nil {
		return nil, err
	}
	csrf, err := NewToken(32)
	if err != nil {
		return nil, err
	}
	expires := time.Now().Add(s.SessionTTL)
	sessionID, err := s.Store.CreateSession(r.Context(), u.ID, HashToken(token), csrf, clientIP(r), r.UserAgent(), expires)
	if err != nil {
		return nil, err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookie(r),
		SameSite: http.SameSiteStrictMode,
		Expires:  expires,
		MaxAge:   int(s.SessionTTL.Seconds()),
	})
	_ = s.Store.TouchAdminLogin(r.Context(), u.ID)
	return &User{ID: u.ID, Username: u.Username, Role: "admin", CSRF: csrf, SessionID: sessionID}, nil
}

func (s *Service) BeginTOTP(ctx context.Context, userID int64, password string) (string, string, error) {
	u, err := s.Store.GetAdminByID(ctx, userID)
	if err != nil || !VerifyPassword(u.PasswordHash, password) {
		return "", "", ErrInvalidCredentials
	}
	plain, err := GenerateTOTPSecret()
	if err != nil {
		return "", "", err
	}
	enc, err := secret.Encrypt(s.SecretKey, plain)
	if err != nil {
		return "", "", err
	}
	if err := s.Store.SetAdminTOTP(ctx, userID, enc, false); err != nil {
		return "", "", err
	}
	return plain, TOTPURI(plain, u.Username), nil
}

func (s *Service) EnableTOTP(ctx context.Context, userID, keepSessionID int64, code string) error {
	u, err := s.Store.GetAdminByID(ctx, userID)
	if err != nil || u.TOTPSecretEnc == "" {
		return ErrInvalidTOTP
	}
	plain, err := secret.Decrypt(s.SecretKey, u.TOTPSecretEnc)
	if err != nil || !VerifyTOTP(plain, code) {
		return ErrInvalidTOTP
	}
	if err := s.Store.SetAdminTOTP(ctx, userID, u.TOTPSecretEnc, true); err != nil {
		return err
	}
	return s.Store.RevokeOtherSessions(ctx, userID, keepSessionID)
}

func (s *Service) VerifySensitiveAction(ctx context.Context, userID int64, password, code string) error {
	u, err := s.Store.GetAdminByID(ctx, userID)
	if err != nil || !VerifyPassword(u.PasswordHash, password) {
		return ErrInvalidCredentials
	}
	if !u.TOTPEnabled {
		return ErrTOTPRequired
	}
	plain, err := secret.Decrypt(s.SecretKey, u.TOTPSecretEnc)
	if err != nil || !VerifyTOTP(plain, code) {
		return ErrInvalidTOTP
	}
	return nil
}

func (s *Service) DisableTOTP(ctx context.Context, userID int64, password, code string) error {
	u, err := s.Store.GetAdminByID(ctx, userID)
	if err != nil || !VerifyPassword(u.PasswordHash, password) {
		return ErrInvalidCredentials
	}
	if u.TOTPEnabled {
		plain, err := secret.Decrypt(s.SecretKey, u.TOTPSecretEnc)
		if err != nil || !VerifyTOTP(plain, code) {
			return ErrInvalidTOTP
		}
	}
	return s.Store.ClearAdminTOTP(ctx, userID)
}

func (s *Service) Logout(w http.ResponseWriter, r *http.Request, user *User) {
	if user != nil && user.SessionID > 0 {
		_ = s.Store.RevokeSession(r.Context(), user.SessionID)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookie(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

func (s *Service) Authenticate(r *http.Request) (*User, error) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(h), "bearer ") {
		token := strings.TrimSpace(h[7:])
		if token == "" {
			return nil, ErrUnauthorized
		}
		t, err := s.Store.FindAPITokenByHash(r.Context(), HashToken(token))
		if err != nil {
			return nil, ErrUnauthorized
		}
		var scope []string
		_ = json.Unmarshal([]byte(t.StackScope), &scope)
		return &User{ID: 0, Username: t.Name, Role: t.Role, StackScope: scope, TokenID: t.ID, ViaToken: true}, nil
	}
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return nil, ErrUnauthorized
	}
	sess, err := s.Store.GetSessionByTokenHash(r.Context(), HashToken(c.Value))
	if err != nil {
		return nil, ErrUnauthorized
	}
	_ = s.Store.TouchSession(r.Context(), sess.ID)
	return &User{ID: sess.UserID, Username: sess.Username, Role: "admin", CSRF: sess.CSRFSecret, SessionID: sess.ID}, nil
}

func (s *Service) CheckCSRF(r *http.Request, user *User) error {
	if user == nil {
		return ErrUnauthorized
	}
	if user.ViaToken {
		return nil
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return nil
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host != r.Host {
			return ErrForbidden
		}
	}
	got := r.Header.Get("X-CSRF-Token")
	if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(user.CSRF)) != 1 {
		return ErrForbidden
	}
	return nil
}

func (s *Service) RequireAdmin(user *User) error {
	if user == nil {
		return ErrUnauthorized
	}
	if user.Role != "admin" {
		return ErrForbidden
	}
	return nil
}

func (s *Service) ChangePassword(r *http.Request, user *User, oldPassword, newPassword string) error {
	if user == nil || user.SessionID == 0 {
		return ErrForbidden
	}
	u, err := s.Store.GetAdminByID(r.Context(), user.ID)
	if err != nil || !VerifyPassword(u.PasswordHash, oldPassword) {
		return ErrInvalidCredentials
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}
	if err := s.Store.UpdateAdminPassword(r.Context(), user.ID, hash); err != nil {
		return err
	}
	_ = s.Store.RevokeOtherSessions(r.Context(), user.ID, user.SessionID)
	return nil
}

func (s *Service) blocked(ip string) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	f, ok := s.loginFails[ip]
	if !ok {
		return false
	}
	if time.Now().After(f.until) {
		delete(s.loginFails, ip)
		return false
	}
	return f.count >= 10
}

func (s *Service) recordFailure(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if s.loginFails == nil {
		s.loginFails = map[string]loginFail{}
	}
	f := s.loginFails[ip]
	if time.Now().After(f.until) {
		f = loginFail{}
	}
	f.count++
	f.until = time.Now().Add(5 * time.Minute)
	s.loginFails[ip] = f
}

func (s *Service) clearFailures(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	delete(s.loginFails, ip)
}

func (s *Service) secureCookie(r *http.Request) bool {
	if !s.SecureCookie {
		return false
	}
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		return strings.TrimSpace(strings.Split(v, ",")[0])
	}
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		return host[:i]
	}
	return host
}
