package stack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"docompose/internal/alerts"
	"docompose/internal/compose"
	"docompose/internal/store"

	"gopkg.in/yaml.v3"
)

var ErrNoEngine = errors.New("compose engine is not available")
var ErrNoRollback = errors.New("no successful revision to roll back to")

type DeploymentResult struct {
	Deployment store.Deployment `json:"deployment"`
	PS         any              `json:"ps,omitempty"`
}

type DeployOptions struct {
	Tags map[string]string
	Note string
}

func (s *Service) Deploy(ctx context.Context, stackID int64, triggerType, triggeredBy string) (*store.Deployment, error) {
	return s.DeployWithOptions(ctx, stackID, triggerType, triggeredBy, DeployOptions{})
}

func (s *Service) setStackStatus(ctx context.Context, stackID int64, status string) {
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = s.Store.SetStackStatus(fctx, stackID, status)
}

func (s *Service) finishDeployment(ctx context.Context, id int64, status, digests, errText string) {
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = s.Store.FinishDeployment(fctx, id, status, digests, errText)
}

func (s *Service) registerCancel(id int64, cancel context.CancelFunc) {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	if s.cancels == nil {
		s.cancels = map[int64]context.CancelFunc{}
	}
	s.cancels[id] = cancel
}

func (s *Service) unregisterCancel(id int64) {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	delete(s.cancels, id)
}

func (s *Service) CancelDeployment(ctx context.Context, id, deploymentID int64) error {
	dep, err := s.Store.GetDeployment(ctx, deploymentID)
	if err != nil {
		return err
	}
	if dep.StackID != id {
		return store.ErrNotFound
	}
	if err := s.Store.RequestDeploymentCancel(ctx, deploymentID); err != nil {
		return err
	}
	s.cancelMu.Lock()
	cancel := s.cancels[deploymentID]
	s.cancelMu.Unlock()
	if cancel == nil {
		return fmt.Errorf("%w: deployment is not running", ErrValidation)
	}
	cancel()
	return nil
}

func (s *Service) DeployWithOptions(ctx context.Context, stackID int64, triggerType, triggeredBy string, opts DeployOptions) (*store.Deployment, error) {
	if s.Engine == nil {
		return nil, ErrNoEngine
	}
	lock := s.stackLock(stackID)
	lock.Lock()
	defer lock.Unlock()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()

	st, err := s.Store.GetStack(ctx, stackID)
	if err != nil {
		return nil, err
	}
	detail, err := s.Get(ctx, stackID)
	if err != nil {
		return nil, err
	}
	if err := s.Store.SetStackStatus(ctx, stackID, "deploying"); err != nil {
		return nil, err
	}
	composeContent := detail.Compose
	if len(opts.Tags) > 0 {
		composeContent, err = applyComposeTags(composeContent, opts.Tags)
		if err != nil {
			s.setStackStatus(ctx, stackID, "failed")
			return nil, err
		}
		if composeContent != detail.Compose {
			if err := writeFileAtomic(filepath.Join(st.Path, "compose.yaml"), []byte(composeContent)); err != nil {
				s.setStackStatus(ctx, stackID, "failed")
				return nil, err
			}
		}
	}
	rev, err := s.snapshot(ctx, stackID, composeContent, detail.Env, "pre_deploy")
	if err != nil {
		s.setStackStatus(ctx, stackID, "failed")
		return nil, err
	}
	dep, err := s.Store.CreateDeployment(ctx, stackID, &rev.ID, nil, triggerType, triggeredBy, "running", opts.Note)
	if err != nil {
		s.setStackStatus(ctx, stackID, "failed")
		return nil, err
	}
	_ = s.Store.SetDeploymentStage(ctx, dep.ID, "准备部署")
	deployCtx, cancelDeploy := context.WithCancel(ctx)
	defer cancelDeploy()
	s.registerCancel(dep.ID, cancelDeploy)
	defer s.unregisterCancel(dep.ID)
	_ = s.Store.SetDeploymentStage(ctx, dep.ID, "拉取镜像并启动")
	timeout := time.Duration(st.DeployTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	upCtx, cancel := context.WithTimeout(deployCtx, timeout)
	defer cancel()
	result, err := s.Engine.Up(upCtx, compose.Spec{
		Name: st.Name, Dir: st.Path, ComposeFile: st.Path + "/compose.yaml", EnvFile: st.Path + "/.env",
	})
	if err != nil && errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("deploy timed out after %s: %w", timeout, err)
	}
	if err != nil {
		current, _ := s.Store.GetDeployment(ctx, dep.ID)
		cancelled := errors.Is(err, context.Canceled)
		if current != nil && current.CancelRequested {
			cancelled = true
		}
		if cancelled {
			err = errors.New("deployment cancelled by user")
		}
		s.finishDeployment(ctx, dep.ID, "failed", "{}", err.Error())
		s.setStackStatus(ctx, stackID, "failed")
		s.emit(ctx, alerts.EventDeployFailed, fmt.Sprintf("%d:%d", st.ID, dep.ID), map[string]any{"stack": st.Name, "deployment_id": dep.ID, "error": err.Error()})
		if triggerType != "manual" && st.AutoRollback && !cancelled {
			if target, err := s.previousSuccessfulDeployment(ctx, st.ID, dep.ID); err == nil {
				_, _ = s.rollbackToDeployment(ctx, st, target, "auto_rollback", "system")
			}
		}
		return nil, err
	}
	_ = s.Store.SetDeploymentStage(ctx, dep.ID, "等待服务健康")
	digests, _ := json.Marshal(result.Digests)
	s.finishDeployment(ctx, dep.ID, "succeeded", string(digests), "")
	_ = s.Store.SetDeploymentStage(ctx, dep.ID, "完成")
	s.setStackStatus(ctx, stackID, "healthy")
	if s.Caddy != nil {
		if err := s.Caddy.Push(ctx); err != nil {
			s.emit(ctx, alerts.EventCaddyPushFailed, "global", map[string]any{"stack": st.Name, "error": err.Error()})
		}
	}
	s.emit(ctx, alerts.EventDeploySucceeded, fmt.Sprintf("%d:%d", st.ID, dep.ID), map[string]any{"stack": st.Name, "deployment_id": dep.ID})
	return s.Store.GetDeployment(ctx, dep.ID)
}

func (s *Service) Rollback(ctx context.Context, stackID, deploymentID int64, triggeredBy string) (*store.Deployment, error) {
	if s.Engine == nil {
		return nil, ErrNoEngine
	}
	lock := s.stackLock(stackID)
	lock.Lock()
	defer lock.Unlock()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()
	st, err := s.Store.GetStack(ctx, stackID)
	if err != nil {
		return nil, err
	}
	target, err := s.Store.GetDeployment(ctx, deploymentID)
	if err != nil || target.StackID != stackID {
		return nil, ErrNoRollback
	}
	if target.Status != "succeeded" && target.Status != "rolled_back" {
		return nil, ErrNoRollback
	}
	if target.RevisionID == nil {
		return nil, ErrNoRollback
	}
	return s.rollbackToDeployment(ctx, st, target, "manual_rollback", triggeredBy)
}

func (s *Service) rollbackToDeployment(ctx context.Context, st *store.Stack, target *store.Deployment, triggerType, triggeredBy string) (*store.Deployment, error) {
	rev, err := s.Store.GetRevision(ctx, *target.RevisionID)
	if err != nil {
		return nil, ErrNoRollback
	}
	composeBytes, err := os.ReadFile(filepath.Join(rev.SnapshotRef, "compose.yaml"))
	if err != nil {
		return nil, err
	}
	envBytes, err := os.ReadFile(filepath.Join(rev.SnapshotRef, ".env"))
	if err != nil {
		return nil, err
	}
	cur, err := s.Get(ctx, st.ID)
	if err != nil {
		return nil, err
	}
	if _, err := s.snapshot(ctx, st.ID, cur.Compose, cur.Env, "pre_"+triggerType); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(st.Path, "compose.yaml"), composeBytes); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(st.Path, ".env"), envBytes); err != nil {
		return nil, err
	}
	override, err := s.writeRollbackOverride(st, target.ImageDigests)
	if err != nil {
		return nil, err
	}
	if override != "" {
		defer func() { _ = os.Remove(override) }()
	}
	s.setStackStatus(ctx, st.ID, "rolling_back")
	rollbackOf := target.ID
	dep, err := s.Store.CreateDeployment(ctx, st.ID, &rev.ID, &rollbackOf, triggerType, triggeredBy, "running", "")
	if err != nil {
		return nil, err
	}
	upCtx := ctx
	timeout := time.Duration(st.DeployTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	upCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := s.Engine.Up(upCtx, compose.Spec{
		Name: st.Name, Dir: st.Path, ComposeFile: filepath.Join(st.Path, "compose.yaml"), EnvFile: filepath.Join(st.Path, ".env"), OverrideFile: override,
	})
	if err != nil && errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("rollback timed out after %s: %w", timeout, err)
	}
	if err != nil {
		s.finishDeployment(ctx, dep.ID, "rollback_failed", "{}", err.Error())
		s.setStackStatus(ctx, st.ID, "failed")
		s.emit(ctx, alerts.EventRollbackFailed, fmt.Sprintf("%d:%d", st.ID, dep.ID), map[string]any{"stack": st.Name, "deployment_id": dep.ID, "error": err.Error()})
		return nil, err
	}
	digests, _ := json.Marshal(result.Digests)
	s.finishDeployment(ctx, dep.ID, "rolled_back", string(digests), "")
	s.setStackStatus(ctx, st.ID, "healthy")
	if s.Caddy != nil {
		if err := s.Caddy.Push(ctx); err != nil {
			s.emit(ctx, alerts.EventCaddyPushFailed, "global", map[string]any{"stack": st.Name, "error": err.Error()})
		}
	}
	s.emit(ctx, alerts.EventRollbackSucceeded, fmt.Sprintf("%d:%d", st.ID, dep.ID), map[string]any{"stack": st.Name, "deployment_id": dep.ID, "revision_id": rev.ID})
	return s.Store.GetDeployment(ctx, dep.ID)
}

func applyComposeReplicas(content, service string, replicas int) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return "", fmt.Errorf("parse compose: %w", err)
	}
	if len(doc.Content) == 0 {
		return "", fmt.Errorf("%w: empty compose", ErrValidation)
	}
	root := doc.Content[0]
	var services *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "services" {
			services = root.Content[i+1]
			break
		}
	}
	if services == nil || services.Kind != yaml.MappingNode {
		return "", fmt.Errorf("%w: compose has no services", ErrValidation)
	}
	var node *yaml.Node
	for i := 0; i+1 < len(services.Content); i += 2 {
		if services.Content[i].Value == service {
			node = services.Content[i+1]
			break
		}
	}
	if node == nil || node.Kind != yaml.MappingNode {
		return "", fmt.Errorf("%w: service %q not found", ErrValidation, service)
	}
	var deploy *yaml.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == "deploy" {
			deploy = node.Content[i+1]
			break
		}
	}
	if deploy == nil {
		deploy = &yaml.Node{Kind: yaml.MappingNode}
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "deploy"}, deploy)
	}
	if deploy.Kind != yaml.MappingNode {
		return "", fmt.Errorf("%w: service %q deploy is not a map", ErrValidation, service)
	}
	found := false
	for i := 0; i+1 < len(deploy.Content); i += 2 {
		if deploy.Content[i].Value == "replicas" {
			deploy.Content[i+1].Kind = yaml.ScalarNode
			deploy.Content[i+1].Tag = "!!int"
			deploy.Content[i+1].Value = fmt.Sprintf("%d", replicas)
			found = true
			break
		}
	}
	if !found {
		deploy.Content = append(deploy.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "replicas"}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprintf("%d", replicas)})
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func applyComposeTags(content string, tags map[string]string) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return "", fmt.Errorf("parse compose: %w", err)
	}
	if len(doc.Content) == 0 {
		return "", fmt.Errorf("%w: empty compose", ErrValidation)
	}
	root := doc.Content[0]
	var services *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "services" {
			services = root.Content[i+1]
			break
		}
	}
	if services == nil || services.Kind != yaml.MappingNode {
		return "", fmt.Errorf("%w: compose has no services", ErrValidation)
	}
	index := map[string]*yaml.Node{}
	for i := 0; i+1 < len(services.Content); i += 2 {
		index[services.Content[i].Value] = services.Content[i+1]
	}
	for service, tag := range tags {
		service = strings.TrimSpace(service)
		tag = strings.TrimSpace(tag)
		if service == "" || tag == "" {
			return "", fmt.Errorf("%w: service and tag must not be empty", ErrValidation)
		}
		if strings.ContainsAny(tag, " \t\r\n") || strings.Contains(tag, "/") {
			return "", fmt.Errorf("%w: invalid tag for service %q", ErrValidation, service)
		}
		node := index[service]
		if node == nil || node.Kind != yaml.MappingNode {
			return "", fmt.Errorf("%w: service %q not found", ErrValidation, service)
		}
		var imageNode *yaml.Node
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == "image" {
				imageNode = node.Content[i+1]
				break
			}
		}
		if imageNode == nil {
			return "", fmt.Errorf("%w: service %q has no image", ErrValidation, service)
		}
		ref := repositoryOf(imageNode.Value)
		if strings.HasPrefix(tag, "@") {
			ref += tag
		} else if strings.HasPrefix(tag, "sha256:") {
			ref += "@" + tag
		} else {
			ref += ":" + tag
		}
		imageNode.Value = ref
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func repositoryOf(image string) string {
	if i := strings.Index(image, "@"); i >= 0 {
		return image[:i]
	}
	slash := strings.LastIndex(image, "/")
	if colon := strings.LastIndex(image, ":"); colon > slash {
		return image[:colon]
	}
	return image
}

func (s *Service) writeRollbackOverride(st *store.Stack, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" || raw == "{}" {
		return "", nil
	}
	var digests map[string]string
	if err := json.Unmarshal([]byte(raw), &digests); err != nil {
		return "", nil
	}
	lines := []string{"services:"}
	count := 0
	for service, digest := range digests {
		digest = strings.TrimSpace(digest)
		if service == "" || !strings.Contains(digest, "@sha256:") {
			continue
		}
		lines = append(lines, fmt.Sprintf("  %s:\n    image: %q", service, digest))
		count++
	}
	if count == 0 {
		return "", nil
	}
	path := filepath.Join(st.Path, ".rollback-"+time.Now().UTC().Format("20060102T150405.000000000")+".yaml")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func (s *Service) previousSuccessfulDeployment(ctx context.Context, stackID, excludeID int64) (*store.Deployment, error) {
	deps, err := s.Store.ListDeployments(ctx, stackID, 100)
	if err != nil {
		return nil, err
	}
	for i := range deps {
		d := deps[i]
		if d.ID == excludeID {
			continue
		}
		if d.Status != "succeeded" && d.Status != "rolled_back" {
			continue
		}
		if d.RevisionID == nil {
			continue
		}
		return &d, nil
	}
	return nil, ErrNoRollback
}

func (s *Service) Down(ctx context.Context, stackID int64) error {
	if s.Engine == nil {
		return ErrNoEngine
	}
	lock := s.stackLock(stackID)
	lock.Lock()
	defer lock.Unlock()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	st, err := s.Store.GetStack(ctx, stackID)
	if err != nil {
		return err
	}
	if err := s.Engine.Down(ctx, st.Name, false); err != nil {
		return err
	}
	return s.Store.SetStackStatus(ctx, stackID, "stopped")
}

func (s *Service) Start(ctx context.Context, stackID int64) error {
	if s.Engine == nil {
		return ErrNoEngine
	}
	lock := s.stackLock(stackID)
	lock.Lock()
	defer lock.Unlock()
	st, err := s.Store.GetStack(ctx, stackID)
	if err != nil {
		return err
	}
	if err := s.Engine.Start(ctx, st.Name); err != nil {
		return err
	}
	if s.Caddy != nil {
		_ = s.Caddy.Push(ctx)
	}
	return s.Store.SetStackStatus(ctx, stackID, "healthy")
}

func (s *Service) Stop(ctx context.Context, stackID int64) error {
	if s.Engine == nil {
		return ErrNoEngine
	}
	lock := s.stackLock(stackID)
	lock.Lock()
	defer lock.Unlock()
	st, err := s.Store.GetStack(ctx, stackID)
	if err != nil {
		return err
	}
	if err := s.Engine.Stop(ctx, st.Name); err != nil {
		return err
	}
	return s.Store.SetStackStatus(ctx, stackID, "stopped")
}

func (s *Service) Services(ctx context.Context, stackID int64) (any, error) {
	if s.Engine == nil {
		return nil, ErrNoEngine
	}
	st, err := s.Store.GetStack(ctx, stackID)
	if err != nil {
		return nil, err
	}
	return s.Engine.Ps(ctx, st.Name)
}

func (s *Service) Catalog(ctx context.Context, stackID int64) ([]ServiceView, error) {
	st, err := s.Store.GetStack(ctx, stackID)
	if err != nil {
		return nil, err
	}
	infos, err := compose.Catalog(filepath.Join(st.Path, "compose.yaml"))
	if err != nil {
		return nil, fmt.Errorf("read compose services: %w", err)
	}
	views := make([]ServiceView, 0, len(infos))
	index := map[string]*ServiceView{}
	for _, info := range infos {
		v := ServiceView{Name: info.Name, Image: info.Image, DeclaredImage: info.Image, State: "not_deployed", Ports: info.Ports, Expose: info.Expose, Containers: []ContainerView{}}
		views = append(views, v)
		index[info.Name] = &views[len(views)-1]
	}
	if s.Engine != nil {
		ps, psErr := s.Engine.Ps(ctx, st.Name)
		if psErr == nil {
			for _, c := range ps {
				v, ok := index[c.Service]
				if !ok {
					continue
				}
				cv := ContainerView{ID: c.ID, Name: c.Name, State: c.State, Health: c.Health}
				v.Containers = append(v.Containers, cv)
				v.Replicas++
				if c.State == "running" {
					v.State = "running"
				} else if v.State == "not_deployed" {
					v.State = c.State
				}
				if c.Health != "" {
					v.Health = c.Health
				}
				if c.Image != "" {
					v.Image = c.Image
				}
				for _, p := range c.Publishers {
					found := false
					for _, existing := range v.Ports {
						if existing.Target == p.TargetPort {
							found = true
							break
						}
					}
					if !found {
						v.Ports = append(v.Ports, compose.ServicePort{Target: p.TargetPort, Published: p.PublishedPort, Protocol: p.Protocol})
					}
				}
			}
		}
	}
	return views, nil
}

func (s *Service) stackLock(id int64) *sync.Mutex {
	s.lockMu.Lock()
	defer s.lockMu.Unlock()
	if s.locks == nil {
		s.locks = map[int64]*sync.Mutex{}
	}
	l, ok := s.locks[id]
	if !ok {
		l = &sync.Mutex{}
		s.locks[id] = l
	}
	return l
}

func (s *Service) acquire(ctx context.Context) error {
	if s.Sem == nil {
		return nil
	}
	select {
	case s.Sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) release() {
	if s.Sem != nil {
		<-s.Sem
	}
}

func (s *Service) emit(ctx context.Context, typ, key string, data map[string]any) {
	if s.Alerts == nil {
		return
	}
	_ = s.Alerts.Emit(ctx, alerts.Event{Type: typ, DedupeKey: key, Data: data})
}

var _ = fmt.Sprintf
