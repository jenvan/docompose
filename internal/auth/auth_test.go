package auth

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"docompose/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(hash, "correct horse battery staple") {
		t.Fatal("valid password rejected")
	}
	if VerifyPassword(hash, "wrong password") {
		t.Fatal("invalid password accepted")
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("short password accepted")
	}
}

func TestLoginSessionAndCSRF(t *testing.T) {
	st := newStore(t)
	hash, _ := HashPassword("admin-pass-123")
	if _, err := st.CreateAdmin(context.Background(), "admin", hash); err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, SessionTTL: time.Hour}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	user, err := svc.Login(rec, req, "admin", "admin-pass-123")
	if err != nil {
		t.Fatal(err)
	}
	if user.CSRF == "" {
		t.Fatal("missing csrf")
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("missing cookie")
	}
	req2 := httptest.NewRequest("GET", "/api/v1/auth/session", nil)
	req2.AddCookie(cookies[0])
	authed, err := svc.Authenticate(req2)
	if err != nil {
		t.Fatal(err)
	}
	if authed.Username != "admin" || authed.SessionID == 0 {
		t.Fatalf("unexpected user: %+v", authed)
	}
	req3 := httptest.NewRequest("POST", "/api/v1/sites", nil)
	req3.AddCookie(cookies[0])
	if err := svc.CheckCSRF(req3, authed); err == nil {
		t.Fatal("csrf check passed without header")
	}
	req3.Header.Set("X-CSRF-Token", authed.CSRF)
	if err := svc.CheckCSRF(req3, authed); err != nil {
		t.Fatal(err)
	}
}
