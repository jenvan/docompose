package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"docompose/internal/auth"

	"docompose/internal/stack"
	"docompose/internal/store"

	"github.com/pmezard/go-difflib/difflib"
)

type stackView struct {
	store.Stack
	Compose         string `json:"compose,omitempty"`
	Env             string `json:"env,omitempty"`
	EnvMasked       bool   `json:"env_masked,omitempty"`
	EngineAvailable bool   `json:"engine_available"`
}

func (s *Server) handleListStacks(w http.ResponseWriter, r *http.Request) {
	stacks, err := s.Stacks.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_stacks_failed", err.Error())
		return
	}
	u := userFrom(r)
	filtered := make([]store.Stack, 0, len(stacks))
	for _, st := range stacks {
		if s.allowedStack(u, st.Name) {
			if services, err := s.Stacks.Catalog(r.Context(), st.ID); err == nil {
				st.ServiceCount = len(services)
				seen := map[string]struct{}{}
				for _, svc := range services {
					if svc.Image == "" {
						continue
					}
					if _, ok := seen[svc.Image]; ok {
						continue
					}
					seen[svc.Image] = struct{}{}
					st.Images = append(st.Images, svc.Image)
				}
			}
			st.Dirty = s.Stacks.Dirty(r.Context(), &st)
			filtered = append(filtered, st)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"stacks": filtered})
}

func (s *Server) handleGetStack(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	detail, err := s.Stacks.Get(r.Context(), id)
	if err != nil {
		writeStackError(w, err)
		return
	}
	reveal := r.URL.Query().Get("reveal_env") == "1" || r.URL.Query().Get("reveal_env") == "true"
	if reveal {
		if _, ok := s.requireAdmin(w, r); !ok {
			return
		}
	}
	env := detail.Env
	if !reveal {
		env = stack.MaskEnv(env)
	}
	detail.Stack.Dirty = s.Stacks.Dirty(r.Context(), &detail.Stack)
	writeJSON(w, http.StatusOK, map[string]any{"stack": stackView{Stack: detail.Stack, Compose: detail.Compose, Env: env, EnvMasked: !reveal, EngineAvailable: s.Stacks.Engine != nil}})
}

func (s *Server) handleScanStacks(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	stacks, err := s.Stacks.Scan(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "scan_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"adopted": stacks})
}

func (s *Server) handleCreateStack(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var in struct {
		Name         string `json:"name"`
		Compose      string `json:"compose"`
		Env          string `json:"env"`
		AutoRollback *bool  `json:"auto_rollback"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	detail, err := s.Stacks.Create(r.Context(), in.Name, in.Compose, in.Env)
	if err != nil {
		writeStackError(w, err)
		return
	}
	if in.AutoRollback != nil {
		_ = s.Store.SetStackAutoRollback(r.Context(), detail.Stack.ID, *in.AutoRollback)
		detail, _ = s.Stacks.Get(r.Context(), detail.Stack.ID)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"stack": stackView{Stack: detail.Stack, Compose: detail.Compose, Env: stack.MaskEnv(detail.Env), EnvMasked: true}})
}

func (s *Server) handleUpdateStack(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	var in struct {
		Compose              *string `json:"compose"`
		Env                  *string `json:"env"`
		AutoRollback         *bool   `json:"auto_rollback"`
		DeployTimeoutSeconds *int    `json:"deploy_timeout_seconds"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	detail, err := s.Stacks.Update(r.Context(), id, in.Compose, in.Env, in.AutoRollback, in.DeployTimeoutSeconds)
	if err != nil {
		writeStackError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stack": stackView{Stack: detail.Stack, Compose: detail.Compose, Env: stack.MaskEnv(detail.Env), EnvMasked: true}})
}

func (s *Server) handleDeleteStack(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	deleteFiles := r.URL.Query().Get("delete_files") == "true" || r.URL.Query().Get("delete_files") == "1"
	hooks, err := s.Store.ListHookWebhooks(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hook_list_failed", err.Error())
		return
	}
	for _, hook := range hooks {
		if hook.StackID == id {
			writeError(w, http.StatusConflict, "stack_in_use_by_webhooks", "stack is referenced by webhook "+hook.Name+"; change or delete the webhook first")
			return
		}
	}
	if err := s.Stacks.Delete(r.Context(), id, deleteFiles); err != nil {
		writeStackError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleReorderStacks(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if err := s.Stacks.Reorder(r.Context(), in.IDs); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, "order_conflict", "order does not match current stack set")
			return
		}
		writeError(w, http.StatusInternalServerError, "reorder_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListRevisions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	revs, err := s.Store.ListRevisions(r.Context(), id, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_revisions_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": revs})
}

func (s *Server) handleRevisionDiff(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	revisionID, err := strconv.ParseInt(r.PathValue("revision"), 10, 64)
	if err != nil || revisionID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_revision", "invalid revision id")
		return
	}
	rev, err := s.Store.GetRevision(r.Context(), revisionID)
	if err != nil || rev.StackID != id {
		writeError(w, http.StatusNotFound, "revision_not_found", "revision not found")
		return
	}
	current, err := s.Stacks.Get(r.Context(), id)
	if err != nil {
		writeStackError(w, err)
		return
	}
	targetCompose, err := os.ReadFile(filepath.Join(rev.SnapshotRef, "compose.yaml"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "revision_unreadable", err.Error())
		return
	}
	targetEnv, err := os.ReadFile(filepath.Join(rev.SnapshotRef, ".env"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "revision_unreadable", err.Error())
		return
	}
	composeDiff, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: difflib.SplitLines(string(targetCompose)), B: difflib.SplitLines(current.Compose),
		FromFile: fmt.Sprintf("revision-%d/compose.yaml", rev.ID), ToFile: "current/compose.yaml", Context: 3,
	})
	envDiff, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: difflib.SplitLines(stack.MaskEnv(string(targetEnv))), B: difflib.SplitLines(stack.MaskEnv(current.Env)),
		FromFile: fmt.Sprintf("revision-%d/.env", rev.ID), ToFile: "current/.env", Context: 3,
	})
	writeJSON(w, http.StatusOK, map[string]any{"diff": map[string]any{
		"revision_id": rev.ID, "revision_reason": rev.Reason, "compose_diff": composeDiff, "env_diff": envDiff,
		"before_compose": string(targetCompose), "after_compose": current.Compose,
		"before_env": stack.MaskEnv(string(targetEnv)), "after_env": stack.MaskEnv(current.Env),
	}})
}

func (s *Server) handleDeploymentDiff(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	deploymentID, err := strconv.ParseInt(r.PathValue("deployment"), 10, 64)
	if err != nil || deploymentID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_deployment", "invalid deployment id")
		return
	}
	dep, err := s.Store.GetDeployment(r.Context(), deploymentID)
	if err != nil || dep.StackID != id {
		writeError(w, http.StatusNotFound, "deployment_not_found", "deployment not found")
		return
	}
	revs, err := s.Store.ListRevisions(r.Context(), id, 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_revisions_failed", err.Error())
		return
	}
	var pre *store.StackRevision
	for i := range revs {
		if strings.HasPrefix(revs[i].Reason, "pre_") && !revs[i].CreatedAt.After(dep.StartedAt) {
			pre = &revs[i]
			break
		}
	}
	if pre == nil && dep.RevisionID != nil {
		pre, _ = s.Store.GetRevision(r.Context(), *dep.RevisionID)
	}
	if pre == nil {
		writeError(w, http.StatusNotFound, "revision_not_found", "pre-deployment revision not found")
		return
	}

	var beforeRev, afterRev *store.StackRevision
	if dep.RollbackOf != nil {
		// Rollback: before = pre-rollback snapshot, after = target revision.
		beforeRev = pre
		if dep.RevisionID != nil {
			afterRev, _ = s.Store.GetRevision(r.Context(), *dep.RevisionID)
		}
	} else {
		// Normal deploy: compare the previous successful deployment's desired
		// revision with this deployment's desired revision. This matches the
		// image-change summary in the UI and is not affected by later rollbacks.
		deps, _ := s.Store.ListDeployments(r.Context(), id, 100)
		for i := range deps {
			d := deps[i]
			if d.ID >= dep.ID {
				continue
			}
			if d.Status != "succeeded" && d.Status != "rolled_back" {
				continue
			}
			if d.RevisionID == nil {
				continue
			}
			beforeRev, _ = s.Store.GetRevision(r.Context(), *d.RevisionID)
			if beforeRev != nil {
				break
			}
		}
		if beforeRev == nil {
			beforeRev = pre
		}
		if dep.RevisionID != nil {
			afterRev, _ = s.Store.GetRevision(r.Context(), *dep.RevisionID)
		}
		if afterRev == nil {
			afterRev = pre
		}
	}
	if beforeRev == nil || afterRev == nil {
		writeError(w, http.StatusNotFound, "revision_not_found", "revision not found")
		return
	}
	beforeCompose, err := os.ReadFile(filepath.Join(beforeRev.SnapshotRef, "compose.yaml"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "revision_unreadable", err.Error())
		return
	}
	beforeEnv, err := os.ReadFile(filepath.Join(beforeRev.SnapshotRef, ".env"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "revision_unreadable", err.Error())
		return
	}
	afterCompose, err := os.ReadFile(filepath.Join(afterRev.SnapshotRef, "compose.yaml"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "revision_unreadable", err.Error())
		return
	}
	afterEnv, err := os.ReadFile(filepath.Join(afterRev.SnapshotRef, ".env"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "revision_unreadable", err.Error())
		return
	}
	composeDiff, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: difflib.SplitLines(string(beforeCompose)), B: difflib.SplitLines(string(afterCompose)),
		FromFile: fmt.Sprintf("revision-%d/compose.yaml", beforeRev.ID), ToFile: fmt.Sprintf("revision-%d/compose.yaml", afterRev.ID), Context: 3,
	})
	envDiff, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: difflib.SplitLines(stack.MaskEnv(string(beforeEnv))), B: difflib.SplitLines(stack.MaskEnv(string(afterEnv))),
		FromFile: fmt.Sprintf("revision-%d/.env", beforeRev.ID), ToFile: fmt.Sprintf("revision-%d/.env", afterRev.ID), Context: 3,
	})
	writeJSON(w, http.StatusOK, map[string]any{"diff": map[string]any{
		"deployment_id": dep.ID, "from_revision_id": beforeRev.ID, "to_revision_id": afterRev.ID,
		"compose_diff": composeDiff, "env_diff": envDiff,
		"before_compose": string(beforeCompose), "after_compose": string(afterCompose),
		"before_env": stack.MaskEnv(string(beforeEnv)), "after_env": stack.MaskEnv(string(afterEnv)),
	}})
}

func (s *Server) handleListDeployments(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	deps, err := s.Store.ListDeployments(r.Context(), id, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_deployments_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deployments": deps})
}

func (s *Server) requireOperator(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	u := userFrom(r)
	if u == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "login required")
		return nil, false
	}
	if u.Role != "admin" && u.Role != "deployer" {
		writeError(w, http.StatusForbidden, "forbidden", "admin or deployer role required")
		return nil, false
	}
	return u, true
}

func (s *Server) handleDeployStack(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireOperator(w, r)
	if !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	idemKey := r.Header.Get("Idempotency-Key")
	endpoint := fmt.Sprintf("deploy:%d", id)
	if idemKey != "" {
		if rec, err := s.Store.GetIdempotency(r.Context(), u.TokenID, endpoint, idemKey); err == nil {
			if rec.DeploymentID != nil {
				if dep, err := s.Store.GetDeployment(r.Context(), *rec.DeploymentID); err == nil {
					writeJSON(w, http.StatusAccepted, map[string]any{"deployment": dep, "idempotent": true})
					return
				}
			}
			writeJSON(w, rec.ResponseStatus, map[string]any{"idempotent": true})
			return
		}
	}
	var in struct {
		Tags map[string]string `json:"tags"`
		Note string            `json:"note"`
	}
	if r.ContentLength > 0 {
		if err := decodeJSON(w, r, &in); err != nil {
			return
		}
	}
	triggerType := "manual"
	if u.ViaToken {
		triggerType = "api"
	}
	dep, err := s.Stacks.DeployWithOptions(r.Context(), id, triggerType, u.Username, stack.DeployOptions{Tags: in.Tags, Note: in.Note})
	if err != nil {
		writeStackError(w, err)
		return
	}
	if idemKey != "" {
		payload, _ := json.Marshal(in)
		_ = s.Store.SaveIdempotency(r.Context(), u.TokenID, endpoint, idemKey, checksum(fmt.Sprintf("%d:%s:%s", id, triggerType, payload)), http.StatusAccepted, &dep.ID, 24*time.Hour)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"deployment": dep})
}

func (s *Server) handleDownStack(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOperator(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	if err := s.Stacks.Down(r.Context(), id); err != nil {
		writeStackError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleStartStack(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOperator(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	if err := s.Stacks.Start(r.Context(), id); err != nil {
		writeStackError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleStopStack(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOperator(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	if err := s.Stacks.Stop(r.Context(), id); err != nil {
		writeStackError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRollbackStack(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireOperator(w, r)
	if !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	var in struct {
		DeploymentID int64 `json:"deployment_id"`
	}
	if r.ContentLength > 0 {
		if err := decodeJSON(w, r, &in); err != nil {
			return
		}
	}
	dep, err := s.Stacks.Rollback(r.Context(), id, in.DeploymentID, u.Username)
	if err != nil {
		writeStackError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"deployment": dep})
}

type stackFileView struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func validStackFileName(name string) bool {
	if name == "" || name == "." || filepath.Base(name) != name {
		return false
	}
	return !strings.HasPrefix(name, ".rollback-") && !strings.HasPrefix(name, ".images-") && !strings.HasPrefix(name, ".tags-")
}

func (s *Server) stackFilePath(ctx context.Context, id int64, name string) (string, *store.Stack, error) {
	st, err := s.Store.GetStack(ctx, id)
	if err != nil {
		return "", nil, err
	}
	if !validStackFileName(name) {
		return "", nil, store.ErrNotFound
	}
	path := filepath.Join(st.Path, name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil, store.ErrNotFound
	}
	return path, st, nil
}

func (s *Server) handleStackFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	st, err := s.Store.GetStack(r.Context(), id)
	if err != nil {
		writeStackError(w, err)
		return
	}
	entries, err := os.ReadDir(st.Path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_files_failed", err.Error())
		return
	}
	files := []stackFileView{}
	for _, entry := range entries {
		if !validStackFileName(entry.Name()) || entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, stackFileView{Name: entry.Name(), Size: info.Size()})
	}
	sort.Slice(files, func(i, j int) bool {
		order := func(n string) int {
			switch n {
			case "compose.yaml":
				return 0
			case ".env":
				return 1
			case "config.yaml":
				return 2
			default:
				return 3
			}
		}
		if order(files[i].Name) != order(files[j].Name) {
			return order(files[i].Name) < order(files[j].Name)
		}
		return files[i].Name < files[j].Name
	})
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleStackFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	name := r.PathValue("name")
	path, _, err := s.stackFilePath(r.Context(), id, name)
	if err != nil {
		writeError(w, http.StatusNotFound, "file_not_found", "file not found")
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "read_file_failed", err.Error())
		return
	}
	if len(data) > 1<<20 {
		writeError(w, http.StatusBadRequest, "file_too_large", "file exceeds 1 MiB")
		return
	}
	content := string(data)
	if name == ".env" {
		if u := userFrom(r); u == nil || u.Role != "admin" {
			content = stack.MaskEnv(content)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"file": map[string]any{"name": name, "content": content}})
}

func (s *Server) handleUpdateStackFile(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	name := r.PathValue("name")
	path, _, err := s.stackFilePath(r.Context(), id, name)
	if err != nil {
		writeError(w, http.StatusNotFound, "file_not_found", "file not found")
		return
	}
	var in struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	data := []byte(in.Content)
	if len(data) > 1<<20 {
		writeError(w, http.StatusBadRequest, "file_too_large", "file exceeds 1 MiB")
		return
	}
	if name == "compose.yaml" || name == ".env" {
		var detail *stack.Detail
		if name == "compose.yaml" {
			detail, err = s.Stacks.Update(r.Context(), id, strPtr(string(data)), nil, nil, nil)
		} else {
			detail, err = s.Stacks.Update(r.Context(), id, nil, strPtr(string(data)), nil, nil)
		}
		if err != nil {
			writeStackError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"file": map[string]any{"name": name, "content": string(data)}, "stack": stackView{Stack: detail.Stack}})
		return
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		writeError(w, http.StatusInternalServerError, "write_file_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"file": map[string]any{"name": name, "content": string(data)}})
}

func strPtr(v string) *string { return &v }

func (s *Server) handleStackServices(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	services, err := s.Stacks.Catalog(r.Context(), id)
	if err != nil {
		writeStackError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"services": services})
}

func writeStackError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "stack_not_found", "stack not found")
	case errors.Is(err, stack.ErrValidation):
		writeError(w, http.StatusBadRequest, "validation", err.Error())
	case errors.Is(err, stack.ErrConflict), errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, stack.ErrNoEngine):
		writeError(w, http.StatusNotImplemented, "engine_unavailable", "Docker Compose engine is not available")
	case errors.Is(err, stack.ErrNoRollback):
		writeError(w, http.StatusConflict, "no_rollback", "no successful revision to roll back to")
	default:
		writeError(w, http.StatusInternalServerError, "stack_failed", err.Error())
	}
}

func (s *Server) handleServiceAction(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	service := r.PathValue("service")
	action := r.PathValue("action")
	detail, err := s.Stacks.ServiceAction(r.Context(), id, service, action)
	if err != nil {
		writeStackError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stack": stackView{Stack: detail.Stack}})
}

func (s *Server) handleScaleService(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	service := r.PathValue("service")
	var in struct {
		Replicas int `json:"replicas"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	detail, err := s.Stacks.ScaleService(r.Context(), id, service, in.Replicas)
	if err != nil {
		writeStackError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stack": stackView{Stack: detail.Stack}})
}

func (s *Server) handleCancelDeployment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireOperator(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	depID, err := strconv.ParseInt(r.PathValue("deployment"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid deployment id")
		return
	}
	if _, ok := s.requireStackAccess(w, r, id); !ok {
		return
	}
	if err := s.Stacks.CancelDeployment(r.Context(), id, depID); err != nil {
		writeStackError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancel_requested": true})
}
