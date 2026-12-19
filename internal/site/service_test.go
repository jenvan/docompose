package site

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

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

func TestCreateSiteAndConflicts(t *testing.T) {
	st := newStore(t)
	svc := &Service{Store: st, PanelHost: "admin.example.com"}
	s, err := svc.Create(context.Background(), Input{
		Name: "main", UpstreamType: "service", Upstream: "app1:8080", Enabled: true,
		Primary: "app1.example.com", Aliases: []string{"www.app1.example.com", "app1.example.net"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Domains) != 3 {
		t.Fatalf("unexpected domains: %+v", s.Domains)
	}
	if _, err := svc.Create(context.Background(), Input{Name: "dup-alias", UpstreamType: "service", Upstream: "app:8080", Enabled: true, Primary: "x.example.com", Aliases: []string{"www.x.example.com", "www.x.example.com"}}); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected duplicate alias rejection, got %v", err)
	}
	if _, err := svc.Create(context.Background(), Input{Name: "dup", UpstreamType: "service", Upstream: "app:8080", Enabled: true, Primary: "app1.example.com"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected domain conflict, got %v", err)
	}
	if _, err := svc.Create(context.Background(), Input{Name: "wild", UpstreamType: "service", Upstream: "app:8080", Enabled: true, Primary: "*.example.com"}); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected wildcard rejection, got %v", err)
	}
	if _, err := svc.Create(context.Background(), Input{Name: "bad-upstream", UpstreamType: "service", Upstream: "http://app:8080", Enabled: true, Primary: "bad.example.com"}); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected upstream rejection, got %v", err)
	}
	if _, err := svc.Create(context.Background(), Input{Name: "panel", UpstreamType: "service", Upstream: "app:8080", Enabled: true, Primary: "admin.example.com"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected panel conflict, got %v", err)
	}
}

func TestUpdateAndReorder(t *testing.T) {
	st := newStore(t)
	svc := &Service{Store: st}
	a, err := svc.Create(context.Background(), Input{Name: "a", UpstreamType: "service", Upstream: "a:80", Enabled: true, Primary: "a.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.Create(context.Background(), Input{Name: "b", UpstreamType: "host", Upstream: "127.0.0.1:8081", Enabled: true, Primary: "b.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Reorder(context.Background(), []int64{b.ID, a.ID}); err != nil {
		t.Fatal(err)
	}
	sites, err := svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 2 || sites[0].ID != b.ID {
		t.Fatalf("unexpected order: %+v", sites)
	}
	updated, err := svc.Update(context.Background(), a.ID, Input{Name: "a", UpstreamType: "service", Upstream: "a:80", Enabled: false, Primary: "a.example.com", Aliases: []string{"www.a.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Enabled || len(updated.Domains) != 2 {
		t.Fatalf("unexpected update: %+v", updated)
	}
}

func TestStructuredStackUpstreamAndOptions(t *testing.T) {
	root := t.TempDir()
	stackDir := filepath.Join(root, "app")
	if err := os.MkdirAll(stackDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stackDir, "compose.yaml"), []byte("services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"8080:80\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := newStore(t)
	stack, err := st.CreateStack(context.Background(), "app", stackDir, true)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Store: st, StacksRoot: root}
	created, err := svc.Create(context.Background(), Input{
		Name: "app-site", UpstreamType: "service", StackID: &stack.ID, ServiceName: "web", ServicePort: 80,
		Primary: "app.example.com", Enabled: true,
		Options: store.SiteOptions{TLSMode: "internal", Streaming: true, Compression: "gzip"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Upstream != "web:80" || created.UpstreamType != "service" || created.OptionsData.TLSMode != "internal" {
		t.Fatalf("site = %+v", created)
	}
	if _, err := svc.Create(context.Background(), Input{
		Name: "bad-service", UpstreamType: "service", StackID: &stack.ID, ServiceName: "missing", ServicePort: 80,
		Primary: "bad.example.com", Enabled: true, Options: store.DefaultSiteOptions(),
	}); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected missing service rejection, got %v", err)
	}
	if _, err := svc.Create(context.Background(), Input{
		Name: "bad-port", UpstreamType: "service", StackID: &stack.ID, ServiceName: "web", ServicePort: 81,
		Primary: "bad2.example.com", Enabled: true, Options: store.DefaultSiteOptions(),
	}); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected undeclared port rejection, got %v", err)
	}
}

func TestWildcardSiteValidation(t *testing.T) {
	st := newStore(t)
	svc := &Service{Store: st}
	w, err := svc.Create(context.Background(), Input{Name: "wild", Kind: "wildcard", UpstreamType: "service", Upstream: "app:8080", Primary: "*.example.com", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if w.Kind != "wildcard" || len(w.Domains) != 1 || w.Domains[0].Domain != "*.example.com" {
		t.Fatalf("site = %+v", w)
	}
	if _, err := svc.Create(context.Background(), Input{Name: "wild2", Kind: "wildcard", UpstreamType: "service", Upstream: "other:8080", Primary: "*.example.com", Enabled: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected duplicate root conflict, got %v", err)
	}
	if _, err := svc.Create(context.Background(), Input{Name: "exact", Kind: "exact", UpstreamType: "service", Upstream: "other:8080", Primary: "www.example.com", Enabled: true}); err != nil {
		t.Fatalf("exact should coexist with wildcard: %v", err)
	}
	if _, err := svc.Create(context.Background(), Input{Name: "wild-alias", Kind: "wildcard", UpstreamType: "service", Upstream: "app:8080", Primary: "*.foo.com", Aliases: []string{"x.foo.com"}, Enabled: true}); !errors.Is(err, ErrValidation) {
		t.Fatalf("wildcard aliases should be rejected, got %v", err)
	}
	withRoot, err := svc.Create(context.Background(), Input{Name: "wild-root", Kind: "wildcard", UpstreamType: "service", Upstream: "app:8080", Primary: "*.bar.com", Aliases: []string{"bar.com"}, Enabled: true})
	if err != nil {
		t.Fatalf("wildcard include root should be accepted: %v", err)
	}
	if len(withRoot.Domains) != 2 {
		t.Fatalf("expected wildcard and root domains, got %+v", withRoot.Domains)
	}
	if _, err := svc.Create(context.Background(), Input{Name: "exact-root", Kind: "exact", UpstreamType: "service", Upstream: "app:8080", Primary: "bar.com", Enabled: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("exact root should conflict with wildcard root, got %v", err)
	}
}
