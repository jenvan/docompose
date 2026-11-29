package certjob

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"docompose/internal/store"
)

func TestCertificateJobSecretsAndCRUD(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := &Service{Store: st, Key: [32]byte{1, 2, 3}}
	j, err := svc.Create(context.Background(), Input{
		Name: "wild-example", RootDomain: "example.com", Provider: "alidns", Email: "ops@example.com",
		Enabled: true, RenewBeforeDays: 30,
		Credentials: Credentials{AccessKeyID: "id", AccessKeySecret: "secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if j.Pattern != "*.example.com" || !strings.HasPrefix(j.CredentialsEnc, "") || strings.Contains(j.CredentialsEnc, "secret") {
		t.Fatalf("job = %+v", j)
	}
	if _, err := svc.Create(context.Background(), Input{Name: "dup", RootDomain: "example.com", Provider: "alidns", Enabled: true, Credentials: Credentials{AccessKeyID: "x", AccessKeySecret: "y"}}); err == nil {
		t.Fatal("expected duplicate root rejection")
	}
	j2, err := svc.Update(context.Background(), j.ID, Input{
		Name: j.Name, RootDomain: j.RootDomain, Provider: j.Provider, Email: j.Email, Enabled: false, RenewBeforeDays: 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	if j2.Enabled || j2.CredentialsEnc == "" {
		t.Fatalf("update = %+v", j2)
	}
	if err := svc.Store.DeleteCertificateJob(context.Background(), j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Store.GetCertificateJob(context.Background(), j.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("get deleted = %v", err)
	}
}
