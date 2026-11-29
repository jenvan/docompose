package auth

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"docompose/internal/secret"
	"docompose/internal/store"
)

func TestTOTPCodeAndURI(t *testing.T) {
	secretValue, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	code, err := totpCode(secretValue, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 6 || !VerifyTOTP(secretValue, code) {
		t.Fatalf("code=%q verify failed", code)
	}
	if VerifyTOTP(secretValue, "000000") && code != "000000" {
		t.Fatal("wrong code accepted")
	}
	uri := TOTPURI(secretValue, "admin")
	if uri == "" || !stringsContains(uri, "otpauth://totp/") || !stringsContains(uri, secretValue) {
		t.Fatalf("uri=%q", uri)
	}
}

func stringsContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestLoginRequiresTOTPWhenEnabled(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hash, _ := HashPassword("admin-pass-123")
	u, err := st.CreateAdmin(context.Background(), "admin", hash)
	if err != nil {
		t.Fatal(err)
	}
	secretValue, _ := GenerateTOTPSecret()
	enc, _ := secret.Encrypt([32]byte{1}, secretValue)
	if err := st.SetAdminTOTP(context.Background(), u.ID, enc, true); err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, SessionTTL: time.Hour, SecretKey: [32]byte{1}}
	req := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	if _, err := svc.LoginWithTOTP(httptest.NewRecorder(), req, "admin", "admin-pass-123", ""); err != ErrTOTPRequired {
		t.Fatalf("without totp err=%v", err)
	}
	code, _ := totpCode(secretValue, time.Now())
	if _, err := svc.LoginWithTOTP(httptest.NewRecorder(), req, "admin", "admin-pass-123", code); err != nil {
		t.Fatalf("with totp err=%v", err)
	}
}
