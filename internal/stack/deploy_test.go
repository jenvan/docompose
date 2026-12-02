package stack

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/docker/compose/v5/pkg/api"

	"docompose/internal/compose"
)

type fakeEngine struct {
	upErr    error
	upSpec   compose.Spec
	override string
}

func (f *fakeEngine) Up(ctx context.Context, spec compose.Spec) (compose.Result, error) {
	f.upSpec = spec
	if spec.OverrideFile != "" {
		raw, _ := os.ReadFile(spec.OverrideFile)
		f.override = string(raw)
	}
	if f.upErr != nil {
		return compose.Result{}, f.upErr
	}
	return compose.Result{Digests: map[string]string{"web": "nginx@sha256:abc"}}, nil
}
func (f *fakeEngine) Down(ctx context.Context, name string, volumes bool) error { return nil }
func (f *fakeEngine) Start(ctx context.Context, name string) error              { return nil }
func (f *fakeEngine) Stop(ctx context.Context, name string) error               { return nil }
func (f *fakeEngine) Ps(ctx context.Context, name string) ([]api.ContainerSummary, error) {
	return nil, nil
}
func (f *fakeEngine) ServiceAction(ctx context.Context, project, service, action string) error {
	return nil
}
func (f *fakeEngine) ScaleService(ctx context.Context, spec compose.Spec, service string, replicas int) error {
	return nil
}
func (f *fakeEngine) Exec(ctx context.Context, containerName, script string, env []string) (int, string, error) {
	return 0, "", nil
}
func (f *fakeEngine) ExecService(ctx context.Context, project, service, script string, env []string) (int, string, error) {
	return 0, "", nil
}

func TestDeployRecordsSuccessAndFailure(t *testing.T) {
	svc, st := newStackService(t)
	ctx := context.Background()
	d, err := svc.Create(ctx, "web", "services:\n  web:\n    image: nginx:alpine\n", "")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeEngine{}
	svc.Engine = fake
	dep, err := svc.Deploy(ctx, d.Stack.ID, "api", "ci")
	if err != nil {
		t.Fatal(err)
	}
	if dep.Status != "succeeded" || fake.upSpec.Name != "web" || fake.upSpec.Dir != d.Stack.Path {
		t.Fatalf("deployment = %+v spec=%+v", dep, fake.upSpec)
	}
	stack, _ := st.GetStack(ctx, d.Stack.ID)
	if stack.Status != "healthy" {
		t.Fatalf("status = %s", stack.Status)
	}
	revs, _ := st.ListRevisions(ctx, d.Stack.ID, 10)
	if len(revs) < 2 {
		t.Fatalf("expected pre-deploy revision, got %d", len(revs))
	}
	fake.upErr = context.DeadlineExceeded
	if _, err := svc.Deploy(ctx, d.Stack.ID, "api", "ci"); err == nil {
		t.Fatal("expected failure")
	}
	stack, _ = st.GetStack(ctx, d.Stack.ID)
	if stack.Status != "failed" {
		t.Fatalf("status after failure = %s", stack.Status)
	}
	deps, _ := st.ListDeployments(ctx, d.Stack.ID, 10)
	var failed, rolledBack bool
	for _, dep := range deps {
		if dep.Status == "failed" {
			failed = true
		}
		if dep.TriggerType == "auto_rollback" {
			rolledBack = true
		}
	}
	if !failed || !rolledBack {
		t.Fatalf("deployments = %+v", deps)
	}
}

func TestDeployWithImageOverride(t *testing.T) {
	svc, _ := newStackService(t)
	ctx := context.Background()
	d, err := svc.Create(ctx, "web", "services:\n  web:\n    image: nginx:alpine\n", "")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeEngine{}
	svc.Engine = fake
	dep, err := svc.DeployWithOptions(ctx, d.Stack.ID, "api", "ci", DeployOptions{Tags: map[string]string{"web": "sha-123"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(d.Stack.Path, "compose.yaml"))
	if dep.Status != "succeeded" || !strings.Contains(string(raw), "nginx:sha-123") {
		t.Fatalf("deployment = %+v compose=%q", dep, string(raw))
	}
	if _, err := svc.DeployWithOptions(ctx, d.Stack.ID, "api", "ci", DeployOptions{Tags: map[string]string{"": "bad"}}); err == nil {
		t.Fatal("expected invalid tag override")
	}
}

func TestDeployTagsDeriveRepositoryPerService(t *testing.T) {
	svc, _ := newStackService(t)
	d, err := svc.Create(context.Background(), "web", "services:\n  web:\n    image: ghcr.io/acme/app:old-web\n  worker:\n    image: ghcr.io/acme/app:old-worker\n", "")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeEngine{}
	svc.Engine = fake
	if _, err := svc.DeployWithOptions(context.Background(), d.Stack.ID, "api", "ci", DeployOptions{Tags: map[string]string{"web": "sha-web", "worker": "sha-worker"}}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(d.Stack.Path, "compose.yaml"))
	if !strings.Contains(string(raw), "ghcr.io/acme/app:sha-web") || !strings.Contains(string(raw), "ghcr.io/acme/app:sha-worker") || strings.Contains(string(raw), "old-web") || strings.Contains(string(raw), "old-worker") {
		t.Fatalf("compose = %q", string(raw))
	}
}

func TestDeployNoEngine(t *testing.T) {
	svc, _ := newStackService(t)
	d, err := svc.Create(context.Background(), "web", "services:\n  web:\n    image: nginx:alpine\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Deploy(context.Background(), d.Stack.ID, "manual", "admin"); err != ErrNoEngine {
		t.Fatalf("err = %v", err)
	}
}

func TestRollbackUsesSelectedDeploymentAndDigestOverride(t *testing.T) {
	svc, st := newStackService(t)
	ctx := context.Background()
	d, err := svc.Create(ctx, "web", "services:\n  web:\n    image: nginx:alpine\n", "")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeEngine{}
	svc.Engine = fake
	first, err := svc.Deploy(ctx, d.Stack.ID, "api", "ci")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Deploy(ctx, d.Stack.ID, "api", "ci"); err != nil {
		t.Fatal(err)
	}
	rolled, err := svc.Rollback(ctx, d.Stack.ID, first.ID, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if rolled.Status != "rolled_back" || rolled.RollbackOf == nil || *rolled.RollbackOf != first.ID {
		t.Fatalf("rollback = %+v", rolled)
	}
	if !strings.Contains(fake.override, "nginx@sha256:abc") || !strings.Contains(fake.override, "web:") {
		t.Fatalf("override = %q", fake.override)
	}
	stack, _ := st.GetStack(ctx, d.Stack.ID)
	if stack.Status != "healthy" {
		t.Fatalf("status = %s", stack.Status)
	}
}

func TestDirtyComparesLatestSuccessfulDeployment(t *testing.T) {
	svc, st := newStackService(t)
	ctx := context.Background()
	d, err := svc.Create(ctx, "web", "services:\n  web:\n    image: nginx:alpine\n", "")
	if err != nil {
		t.Fatal(err)
	}
	svc.Engine = &fakeEngine{}
	if _, err := svc.Deploy(ctx, d.Stack.ID, "manual", "admin"); err != nil {
		t.Fatal(err)
	}
	stack, _ := st.GetStack(ctx, d.Stack.ID)
	if svc.Dirty(ctx, stack) {
		t.Fatal("should be clean after deploy")
	}
	next := "services:\n  web:\n    image: nginx:alpine\n    environment:\n      A: b\n"
	if _, err := svc.Update(ctx, d.Stack.ID, &next, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	stack, _ = st.GetStack(ctx, d.Stack.ID)
	if !svc.Dirty(ctx, stack) {
		t.Fatal("should be dirty after manual edit")
	}
	if _, err := svc.Deploy(ctx, d.Stack.ID, "manual", "admin"); err != nil {
		t.Fatal(err)
	}
	stack, _ = st.GetStack(ctx, d.Stack.ID)
	if svc.Dirty(ctx, stack) {
		t.Fatal("should be clean after redeploy")
	}
}
