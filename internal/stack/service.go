package stack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"docompose/internal/alerts"
	"docompose/internal/caddy"
	"docompose/internal/compose"
	"docompose/internal/store"
)

var ErrValidation = errors.New("validation")
var ErrConflict = errors.New("conflict")

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

type Service struct {
	Store         *store.Store
	Root          string
	RevisionsRoot string
	Engine        compose.Engine
	Caddy         *caddy.Manager
	Alerts        *alerts.Dispatcher
	Sem           chan struct{}
	Logger        *slog.Logger
	lockMu        sync.Mutex
	locks         map[int64]*sync.Mutex
	cancelMu      sync.Mutex
	cancels       map[int64]context.CancelFunc
}

type Detail struct {
	Stack   store.Stack `json:"stack"`
	Compose string      `json:"compose"`
	Env     string      `json:"env"`
}

type ServiceView struct {
	Name       string                `json:"name"`
	Image      string                `json:"image"`
	State      string                `json:"state"`
	Health     string                `json:"health,omitempty"`
	Replicas   int                   `json:"replicas"`
	Ports      []compose.ServicePort `json:"ports"`
	Expose     []int                 `json:"expose,omitempty"`
	Containers []ContainerView       `json:"containers"`
}

type ContainerView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Health string `json:"health,omitempty"`
}

func (s *Service) List(ctx context.Context) ([]store.Stack, error) {
	return s.Store.ListStacks(ctx)
}

func (s *Service) Get(ctx context.Context, id int64) (*Detail, error) {
	st, err := s.Store.GetStack(ctx, id)
	if err != nil {
		return nil, err
	}
	compose, _ := os.ReadFile(filepath.Join(st.Path, "compose.yaml"))
	env, _ := os.ReadFile(filepath.Join(st.Path, ".env"))
	return &Detail{Stack: *st, Compose: string(compose), Env: string(env)}, nil
}

func (s *Service) Dirty(ctx context.Context, st *store.Stack) bool {
	composeBytes, err := os.ReadFile(filepath.Join(st.Path, "compose.yaml"))
	if err != nil {
		return false
	}
	envBytes, err := os.ReadFile(filepath.Join(st.Path, ".env"))
	if err != nil {
		envBytes = nil
	}
	deps, err := s.Store.ListDeployments(ctx, st.ID, 100)
	if err != nil {
		return false
	}
	for _, dep := range deps {
		if (dep.Status != "succeeded" && dep.Status != "rolled_back") || dep.RevisionID == nil {
			continue
		}
		rev, err := s.Store.GetRevision(ctx, *dep.RevisionID)
		if err != nil {
			continue
		}
		return checksum(string(composeBytes)) != rev.ComposeChecksum || checksum(string(envBytes)) != rev.EnvChecksum
	}
	return false
}

func (s *Service) Create(ctx context.Context, name, compose, env string) (*Detail, error) {
	name = strings.TrimSpace(name)
	if !nameRe.MatchString(name) {
		return nil, fmt.Errorf("%w: stack name must match %s", ErrValidation, nameRe.String())
	}
	if compose == "" {
		compose = DefaultCompose(name)
	}
	dir := filepath.Join(s.Root, name)
	if _, err := os.Stat(dir); err == nil {
		return nil, fmt.Errorf("%w: stack directory already exists", ErrConflict)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(dir, "compose.yaml"), []byte(compose)); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(dir, ".env"), []byte(env)); err != nil {
		return nil, err
	}
	st, err := s.Store.CreateStack(ctx, name, dir, true)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if _, err := s.snapshot(ctx, st.ID, compose, env, "initial"); err != nil {
		_ = s.Store.DeleteStack(ctx, st.ID)
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return s.Get(ctx, st.ID)
}

func (s *Service) Update(ctx context.Context, id int64, compose, env *string, autoRollback *bool, deployTimeout *int) (*Detail, error) {
	st, err := s.Store.GetStack(ctx, id)
	if err != nil {
		return nil, err
	}
	cur, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	newCompose := cur.Compose
	newEnv := cur.Env
	if compose != nil {
		newCompose = *compose
	}
	if env != nil {
		newEnv = *env
	}
	if strings.TrimSpace(newCompose) == "" {
		return nil, fmt.Errorf("%w: compose.yaml must not be empty", ErrValidation)
	}
	if err := writeFileAtomic(filepath.Join(st.Path, "compose.yaml"), []byte(newCompose)); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(st.Path, ".env"), []byte(newEnv)); err != nil {
		return nil, err
	}
	if autoRollback != nil {
		if err := s.Store.SetStackAutoRollback(ctx, id, *autoRollback); err != nil {
			return nil, err
		}
	}
	if deployTimeout != nil {
		if *deployTimeout < 10 || *deployTimeout > 86400 {
			return nil, fmt.Errorf("%w: deploy timeout must be between 10 and 86400 seconds", ErrValidation)
		}
		if err := s.Store.SetStackDeployTimeout(ctx, id, *deployTimeout); err != nil {
			return nil, err
		}
	}
	if _, err := s.snapshot(ctx, id, newCompose, newEnv, "manual_edit"); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

func (s *Service) Delete(ctx context.Context, id int64, deleteFiles bool) error {
	st, err := s.Store.GetStack(ctx, id)
	if err != nil {
		return err
	}
	sites, err := s.Store.ListSites(ctx)
	if err != nil {
		return err
	}
	for _, site := range sites {
		if site.StackID != nil && *site.StackID == id {
			return fmt.Errorf("%w: stack is used by site %q", ErrConflict, site.Name)
		}
	}
	if err := s.Store.DeleteStack(ctx, id); err != nil {
		return err
	}
	if deleteFiles {
		if err := os.RemoveAll(st.Path); err != nil {
			return err
		}
		_ = os.RemoveAll(filepath.Join(s.RevisionsRoot, fmt.Sprintf("%d", id)))
	}
	return nil
}

func (s *Service) Scan(ctx context.Context) ([]store.Stack, error) {
	entries, err := os.ReadDir(s.Root)
	if err != nil {
		return nil, err
	}
	adopted := []store.Stack{}
	for _, entry := range entries {
		if !entry.IsDir() || !nameRe.MatchString(entry.Name()) {
			continue
		}
		dir := filepath.Join(s.Root, entry.Name())
		if _, err := os.Stat(filepath.Join(dir, "compose.yaml")); err != nil {
			continue
		}
		if _, err := s.Store.GetStackByName(ctx, entry.Name()); err == nil {
			continue
		}
		compose, _ := os.ReadFile(filepath.Join(dir, "compose.yaml"))
		env, _ := os.ReadFile(filepath.Join(dir, ".env"))
		st, err := s.Store.CreateStackWithSource(ctx, entry.Name(), dir, "adopted", true)
		if err != nil {
			continue
		}
		if _, err := s.snapshot(ctx, st.ID, string(compose), string(env), "adopt"); err != nil {
			_ = s.Store.DeleteStack(ctx, st.ID)
			continue
		}
		adopted = append(adopted, *st)
	}
	return adopted, nil
}

func (s *Service) Reorder(ctx context.Context, ids []int64) error {
	return s.Store.ReorderStacks(ctx, ids)
}

func (s *Service) snapshot(ctx context.Context, stackID int64, compose, env, reason string) (*store.StackRevision, error) {
	csum := checksum(compose)
	esum := checksum(env)
	if latest, err := s.Store.ListRevisions(ctx, stackID, 1); err == nil && len(latest) == 1 && latest[0].Reason != "initial" && latest[0].Reason != "adopt" && latest[0].ComposeChecksum == csum && latest[0].EnvChecksum == esum {
		return &latest[0], nil
	}
	ref := filepath.Join(s.RevisionsRoot, fmt.Sprintf("%d", stackID), time.Now().UTC().Format("20060102T150405.000000000"))
	if err := os.MkdirAll(ref, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(ref, "compose.yaml"), []byte(compose), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(ref, ".env"), []byte(env), 0o600); err != nil {
		return nil, err
	}
	return s.Store.CreateRevision(ctx, stackID, csum, esum, ref, reason)
}

func checksum(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func DefaultCompose(name string) string {
	return fmt.Sprintf("services:\n  %s:\n    image: nginx:alpine\n    restart: unless-stopped\n    ports:\n      - \"8080\"\n", name)
}

func MaskEnv(env string) string {
	var out []string
	for _, line := range strings.Split(env, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") || !strings.Contains(trim, "=") {
			out = append(out, line)
			continue
		}
		k, _, _ := strings.Cut(line, "=")
		out = append(out, k+"=******")
	}
	return strings.Join(out, "\n")
}

func (s *Service) ServiceAction(ctx context.Context, id int64, service, action string) (*Detail, error) {
	st, err := s.Store.GetStack(ctx, id)
	if err != nil {
		return nil, err
	}
	services, err := compose.Catalog(filepath.Join(st.Path, "compose.yaml"))
	if err != nil {
		return nil, err
	}
	found := false
	for _, svc := range services {
		if svc.Name == service {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("%w: service not found", ErrValidation)
	}
	if action != "restart" && action != "start" && action != "stop" {
		return nil, fmt.Errorf("%w: invalid service action", ErrValidation)
	}
	actionCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := s.Engine.ServiceAction(actionCtx, st.Name, service, action); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

func (s *Service) ScaleService(ctx context.Context, id int64, service string, replicas int) (*Detail, error) {
	st, err := s.Store.GetStack(ctx, id)
	if err != nil {
		return nil, err
	}
	services, err := compose.Catalog(filepath.Join(st.Path, "compose.yaml"))
	if err != nil {
		return nil, err
	}
	found := false
	for _, svc := range services {
		if svc.Name == service {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("%w: service not found", ErrValidation)
	}
	if replicas < 0 || replicas > 100 {
		return nil, fmt.Errorf("%w: replicas must be between 0 and 100", ErrValidation)
	}
	raw, err := os.ReadFile(filepath.Join(st.Path, "compose.yaml"))
	if err != nil {
		return nil, err
	}
	next, err := applyComposeReplicas(string(raw), service, replicas)
	if err != nil {
		return nil, err
	}
	env, _ := os.ReadFile(filepath.Join(st.Path, ".env"))
	if err := writeFileAtomic(filepath.Join(st.Path, "compose.yaml"), []byte(next)); err != nil {
		return nil, err
	}
	if _, err := s.snapshot(ctx, id, next, string(env), "scale"); err != nil {
		return nil, err
	}
	scaleCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	if err := s.Engine.ScaleService(scaleCtx, compose.Spec{Name: st.Name, Dir: st.Path, ComposeFile: st.Path + "/compose.yaml", EnvFile: st.Path + "/.env"}, service, replicas); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}
