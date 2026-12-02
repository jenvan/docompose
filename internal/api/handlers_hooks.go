package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"docompose/internal/secret"
	"docompose/internal/store"
)

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
func tokenHash(v string) string { sum := sha256.Sum256([]byte(v)); return hex.EncodeToString(sum[:]) }

func (s *Server) handleListHookExecutors(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	list, err := s.Store.ListHookExecutors(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hook_list_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"executors": list})
}

type hookExecutorInput struct {
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	StackID        int64  `json:"stack_id"`
	ServiceName    string `json:"service_name"`
	ContainerName  string `json:"container_name"`
	ScriptPath     string `json:"script_path"`
	RequiredParams string `json:"required_params"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	Enabled        bool   `json:"enabled"`
}

func (in hookExecutorInput) validate() error {
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.ScriptPath) == "" {
		return errors.New("name and script_path are required")
	}
	if in.StackID == 0 || strings.TrimSpace(in.ServiceName) == "" {
		return errors.New("runner stack and service are required")
	}
	if in.Kind != "hook" && in.Kind != "build" {
		return errors.New("kind must be hook or build")
	}
	if in.TimeoutSeconds <= 0 {
		in.TimeoutSeconds = 600
	}
	if in.TimeoutSeconds > 3600 {
		return errors.New("timeout must be <= 3600 seconds")
	}
	return nil
}
func (s *Server) handleCreateHookExecutor(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var in hookExecutorInput
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if err := in.validate(); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_hook", err.Error())
		return
	}
	e, err := s.Store.CreateHookExecutor(r.Context(), store.HookExecutor{Name: in.Name, Kind: in.Kind, StackID: in.StackID, ServiceName: in.ServiceName, ContainerName: in.ContainerName, ScriptPath: in.ScriptPath, RequiredParams: in.RequiredParams, TimeoutSeconds: in.TimeoutSeconds, Enabled: in.Enabled})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hook_create_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"executor": e})
}
func (s *Server) handleUpdateHookExecutor(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	var in hookExecutorInput
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if err := in.validate(); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_hook", err.Error())
		return
	}
	e := store.HookExecutor{ID: id, Name: in.Name, Kind: in.Kind, StackID: in.StackID, ServiceName: in.ServiceName, ContainerName: in.ContainerName, ScriptPath: in.ScriptPath, RequiredParams: in.RequiredParams, TimeoutSeconds: in.TimeoutSeconds, Enabled: in.Enabled}
	if err := s.Store.UpdateHookExecutor(r.Context(), e); err != nil {
		writeError(w, http.StatusInternalServerError, "hook_update_failed", err.Error())
		return
	}
	out, _ := s.Store.GetHookExecutor(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"executor": out})
}
func (s *Server) handleDeleteHookExecutor(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	if err := s.Store.DeleteHookExecutor(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "hook_delete_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type hookBindingView struct {
	ID              int64    `json:"id"`
	StackID         int64    `json:"stack_id"`
	ExecutorID      int64    `json:"executor_id"`
	EnvFile         string   `json:"env_file"`
	BranchFilter    string   `json:"branch_filter"`
	RestartServices []string `json:"restart_services"`
	Enabled         bool     `json:"enabled"`
	WebhookURL      string   `json:"webhook_url"`
	Secret          string   `json:"secret,omitempty"`
}

func (s *Server) bindingView(r *http.Request, b *store.HookBinding, revealSecret bool) hookBindingView {
	token, _ := secret.Decrypt(s.Auth.SecretKey, b.TokenEnc)
	sec, _ := secret.Decrypt(s.Auth.SecretKey, b.SecretEnc)
	var services []string
	_ = json.Unmarshal([]byte(b.RestartServices), &services)
	if services == nil {
		services = []string{}
	}
	v := hookBindingView{ID: b.ID, StackID: b.StackID, ExecutorID: b.ExecutorID, EnvFile: b.EnvFile, BranchFilter: b.BranchFilter, RestartServices: services, Enabled: b.Enabled}
	if token != "" {
		v.WebhookURL = "/api/v1/hooks/" + token
	}
	if revealSecret {
		v.Secret = sec
	}
	return v
}
func (s *Server) handleGetHookBinding(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	b, err := s.Store.GetHookBindingByStack(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{"binding": nil})
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hook_get_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"binding": s.bindingView(r, b, false)})
}
func (s *Server) handlePutHookBinding(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	var in struct {
		ExecutorID      int64    `json:"executor_id"`
		EnvFile         string   `json:"env_file"`
		BranchFilter    string   `json:"branch_filter"`
		RestartServices []string `json:"restart_services"`
		Enabled         bool     `json:"enabled"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if _, err := s.Store.GetHookExecutor(r.Context(), in.ExecutorID); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_executor", "executor not found")
		return
	}
	if in.EnvFile == "" {
		in.EnvFile = ".hook.env"
	}
	if filepath.Base(in.EnvFile) != in.EnvFile || strings.HasPrefix(in.EnvFile, ".") && in.EnvFile != ".hook.env" {
		writeError(w, http.StatusBadRequest, "invalid_env_file", "invalid env file")
		return
	}
	stack, err := s.Store.GetStack(r.Context(), id)
	if err != nil {
		writeStackError(w, err)
		return
	}
	token := randomToken(32)
	sec := randomToken(32)
	tokenEnc, _ := secret.Encrypt(s.Auth.SecretKey, token)
	secEnc, _ := secret.Encrypt(s.Auth.SecretKey, sec)
	old, _ := s.Store.GetHookBindingByStack(r.Context(), id)
	if old != nil {
		token = ""
		sec = ""
		tokenEnc = old.TokenEnc
		secEnc = old.SecretEnc
	}
	services, _ := json.Marshal(in.RestartServices)
	b := store.HookBinding{StackID: id, ExecutorID: in.ExecutorID, EnvFile: in.EnvFile, BranchFilter: in.BranchFilter, RestartServices: string(services), SecretEnc: secEnc, TokenEnc: tokenEnc, TokenHash: tokenHash(token), Enabled: in.Enabled}
	if old != nil {
		b.TokenHash = old.TokenHash
	}
	saved, err := s.Store.UpsertHookBinding(r.Context(), b)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hook_save_failed", err.Error())
		return
	}
	// Create a default .hook.env so it is editable in the orchestration file list.
	envPath := filepath.Join(stack.Path, in.EnvFile)
	if _, err := os.Stat(envPath); os.IsNotExist(err) {
		_ = os.WriteFile(envPath, []byte("# Parameters required by the hook executor\n"), 0o600)
	}
	v := s.bindingView(r, saved, token != "")
	writeJSON(w, http.StatusOK, map[string]any{"binding": v})
}
func (s *Server) handleRegenerateHook(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	b, err := s.Store.GetHookBindingByStack(r.Context(), id)
	if err != nil {
		writeStackError(w, err)
		return
	}
	token, sec := randomToken(32), randomToken(32)
	tokenEnc, _ := secret.Encrypt(s.Auth.SecretKey, token)
	secEnc, _ := secret.Encrypt(s.Auth.SecretKey, sec)
	b.TokenEnc, b.SecretEnc, b.TokenHash = tokenEnc, secEnc, tokenHash(token)
	saved, err := s.Store.UpsertHookBinding(r.Context(), *b)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hook_regenerate_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"binding": s.bindingView(r, saved, true)})
}
func (s *Server) handleListHookRuns(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	b, err := s.Store.GetHookBindingByStack(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"runs": []any{}})
		return
	}
	runs, err := s.Store.ListHookRuns(r.Context(), b.ID, 20)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hook_runs_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) handleHook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "body too large")
		return
	}
	token := r.PathValue("token")
	b, err := s.Store.GetHookBindingByTokenHash(r.Context(), tokenHash(token))
	if err != nil || !b.Enabled {
		writeError(w, http.StatusNotFound, "hook_not_found", "hook not found")
		return
	}
	sec, _ := secret.Decrypt(s.Auth.SecretKey, b.SecretEnc)
	if !verifyHookSignature(r, body, sec) {
		writeError(w, http.StatusUnauthorized, "invalid_signature", "invalid webhook signature")
		return
	}
	ref, commit, branch, repo := parseHookPayload(body)
	event := r.Header.Get("X-Docompose-Event")
	if event == "" {
		event = "push"
	}
	allowed := splitCSV(b.BranchFilter)
	if len(allowed) > 0 && !contains(allowed, branch) {
		writeError(w, http.StatusForbidden, "branch_not_allowed", "branch is not allowed")
		return
	}
	if repo != "" && len(allowed) > 0 {
		_ = repo
	}
	exec, err := s.Store.GetHookExecutor(r.Context(), b.ExecutorID)
	if err != nil || !exec.Enabled {
		writeError(w, http.StatusBadRequest, "executor_unavailable", "executor unavailable")
		return
	}
	run, err := s.Store.CreateHookRun(r.Context(), b.ID, branch, commit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "run_create_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run_id": run.ID})
	go s.executeHookRun(b, exec, run.ID, branch, commit, ref, repo, event)
}

func verifyHookSignature(r *http.Request, body []byte, secretText string) bool {
	if secretText == "" {
		return false
	}
	if sig := r.Header.Get("X-Docompose-Signature"); strings.HasPrefix(sig, "sha256=") {
		ts := r.Header.Get("X-Docompose-Timestamp")
		if ts == "" {
			return false
		}
		n, err := strconv.ParseInt(ts, 10, 64)
		if err != nil || time.Since(time.Unix(n, 0)) > 5*time.Minute || time.Until(time.Unix(n, 0)) > 5*time.Minute {
			return false
		}
		mac := hmac.New(sha256.New, []byte(secretText))
		mac.Write([]byte(ts + "\n"))
		mac.Write(body)
		return hmac.Equal([]byte("sha256="+hex.EncodeToString(mac.Sum(nil))), []byte(sig))
	}
	if sig := r.Header.Get("X-Hub-Signature-256"); strings.HasPrefix(sig, "sha256=") {
		mac := hmac.New(sha256.New, []byte(secretText))
		mac.Write(body)
		return hmac.Equal([]byte("sha256="+hex.EncodeToString(mac.Sum(nil))), []byte(sig))
	}
	return false
}

func parseHookPayload(body []byte) (ref, commit, branch, repo string) {
	var p map[string]any
	_ = json.Unmarshal(body, &p)
	ref, _ = p["ref"].(string)
	commit, _ = p["after"].(string)
	if c, ok := p["checkout_sha"].(string); ok {
		commit = c
	}
	if c, ok := p["commit"].(string); ok && commit == "" {
		commit = c
	}
	branch = strings.TrimPrefix(ref, "refs/heads/")
	if strings.HasPrefix(ref, "refs/tags/") {
		branch = strings.TrimPrefix(ref, "refs/tags/")
	}
	if r, ok := p["repository"].(map[string]any); ok {
		if s, ok := r["full_name"].(string); ok {
			repo = s
		}
		if s, ok := r["path_with_namespace"].(string); ok {
			repo = s
		}
	}
	if s, ok := p["project"].(map[string]any); ok {
		if v, ok := s["path_with_namespace"].(string); ok {
			repo = v
		}
	}
	return
}

func (s *Server) hookExecutorLock(id int64) *sync.Mutex {
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	if s.hookLocks == nil {
		s.hookLocks = map[int64]*sync.Mutex{}
	}
	lock := s.hookLocks[id]
	if lock == nil {
		lock = &sync.Mutex{}
		s.hookLocks[id] = lock
	}
	return lock
}

func (s *Server) executeHookRun(b *store.HookBinding, exec *store.HookExecutor, runID int64, branch, commit, ref, repo, event string) {
	lock := s.hookExecutorLock(exec.ID)
	lock.Lock()
	defer lock.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(exec.TimeoutSeconds)*time.Second)
	defer cancel()
	fail := func(err error) { _ = s.Store.FinishHookRun(context.Background(), runID, "failed", "", err.Error()) }
	stack, err := s.Store.GetStack(context.Background(), b.StackID)
	if err != nil {
		fail(err)
		return
	}
	env, err := hookEnv(stack.Path, b.EnvFile, exec.RequiredParams, stack, b.ID, branch, commit, ref, repo, event)
	if err != nil {
		fail(err)
		return
	}
	if s.Stacks.Engine == nil {
		fail(errors.New("docker engine unavailable"))
		return
	}
	var code int
	var out string
	if exec.StackID > 0 && exec.ServiceName != "" {
		runnerStack, err := s.Store.GetStack(context.Background(), exec.StackID)
		if err != nil {
			fail(err)
			return
		}
		code, out, err = s.Stacks.Engine.ExecService(ctx, runnerStack.Name, exec.ServiceName, exec.ScriptPath, env)
	} else {
		code, out, err = s.Stacks.Engine.Exec(ctx, exec.ContainerName, exec.ScriptPath, env)
	}
	if err != nil {
		_ = s.Store.FinishHookRun(context.Background(), runID, "failed", out, err.Error())
		return
	}
	if code != 0 {
		_ = s.Store.FinishHookRun(context.Background(), runID, "failed", out, fmt.Sprintf("script exited with %d", code))
		return
	}
	var services []string
	_ = json.Unmarshal([]byte(b.RestartServices), &services)
	for _, svc := range services {
		if _, err := s.Stacks.ServiceAction(context.Background(), stack.ID, svc, "restart"); err != nil {
			_ = s.Store.FinishHookRun(context.Background(), runID, "failed", out, "restart "+svc+": "+err.Error())
			return
		}
	}
	_ = s.Store.FinishHookRun(context.Background(), runID, "succeeded", out, "")
}

func hookEnv(path, envFile string, required string, st *store.Stack, bindingID int64, branch, commit, ref, repo, event string) ([]string, error) {
	values := map[string]string{}
	if envFile == "" {
		envFile = ".hook.env"
	}
	data, err := os.ReadFile(filepath.Join(path, envFile))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", envFile, err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.Index(line, "=")
		if i <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:i])
		if strings.HasPrefix(key, "DOCOMPOSE_") {
			continue
		}
		values[key] = strings.Trim(strings.TrimSpace(line[i+1:]), `"'`)
	}
	for _, key := range splitCSV(required) {
		if values[key] == "" {
			return nil, fmt.Errorf(".hook.env missing required parameter %s", key)
		}
	}
	values["DOCOMPOSE_APP_ID"] = strconv.FormatInt(st.ID, 10)
	values["DOCOMPOSE_APP_NAME"] = st.Name
	values["DOCOMPOSE_APP_HOST_PATH"] = st.Path
	values["DOCOMPOSE_COMPOSE_HOST_PATH"] = filepath.Join(st.Path, "compose.yaml")
	values["DOCOMPOSE_HOOK_ID"] = strconv.FormatInt(bindingID, 10)
	values["DOCOMPOSE_BRANCH"] = branch
	values["DOCOMPOSE_COMMIT"] = commit
	values["DOCOMPOSE_REF"] = ref
	env := make([]string, 0, len(values))
	for k, v := range values {
		env = append(env, k+"="+v)
	}
	return env, nil
}

func splitCSV(v string) []string {
	out := []string{}
	for _, x := range strings.Split(v, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}
func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
