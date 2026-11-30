package stack

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docompose/internal/store"
)

func newStackService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	root := filepath.Join(dir, "stacks")
	rev := filepath.Join(dir, "revisions")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return &Service{Store: st, Root: root, RevisionsRoot: rev}, st
}

func TestCreateUpdateAndSnapshot(t *testing.T) {
	svc, st := newStackService(t)
	ctx := context.Background()
	d, err := svc.Create(ctx, "web", "services:\n  web:\n    image: nginx:alpine\n", "A=1\n")
	if err != nil {
		t.Fatal(err)
	}
	composePath := filepath.Join(d.Stack.Path, "compose.yaml")
	envPath := filepath.Join(d.Stack.Path, ".env")
	for _, p := range []string{composePath, envPath} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %o", p, info.Mode().Perm())
		}
	}
	if !strings.Contains(d.Compose, "nginx:alpine") {
		t.Fatalf("compose = %q", d.Compose)
	}
	if masked := MaskEnv("A=secret\n# comment\nB=x"); strings.Contains(masked, "secret") || strings.Contains(masked, "B=x") {
		t.Fatalf("mask failed: %q", masked)
	}
	env := "A=2\n"
	if _, err := svc.Update(ctx, d.Stack.ID, nil, &env, nil, nil); err != nil {
		t.Fatal(err)
	}
	revs, err := st.ListRevisions(ctx, d.Stack.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 2 {
		t.Fatalf("expected 2 revisions, got %d", len(revs))
	}
	if err := svc.Delete(ctx, d.Stack.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(d.Stack.Path); !os.IsNotExist(err) {
		t.Fatalf("stack dir still exists: %v", err)
	}
}

func TestScanAdoptsExistingDirectory(t *testing.T) {
	svc, st := newStackService(t)
	ctx := context.Background()
	dir := filepath.Join(svc.Root, "existing")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("services:\n  web:\n    image: nginx:alpine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	adopted, err := svc.Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(adopted) != 1 || adopted[0].Name != "existing" || adopted[0].Source != "adopted" {
		t.Fatalf("adopted = %+v", adopted)
	}
	revs, _ := st.ListRevisions(ctx, adopted[0].ID, 10)
	if len(revs) != 1 || revs[0].Reason != "adopt" {
		t.Fatalf("revisions = %+v", revs)
	}
	again, err := svc.Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 0 {
		t.Fatalf("second scan = %+v", again)
	}
}
