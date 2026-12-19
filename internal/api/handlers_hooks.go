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
	"net/url"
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

type hookParam struct {
	Key         string   `json:"key"`
	Source      string   `json:"source"`
	Type        string   `json:"type"`
	Required    bool     `json:"required"`
	Default     string   `json:"default"`
	Values      []string `json:"values"`
	From        string   `json:"from"`
	Description string   `json:"description"`
}

type hookExecutorView struct {
	store.HookExecutor
	Params []hookParam `json:"params"`
}

func executorView(e store.HookExecutor) hookExecutorView {
	params := []hookParam{}
	if strings.TrimSpace(e.ParamsSchema) != "" {
		_ = json.Unmarshal([]byte(e.ParamsSchema), &params)
	}
	if len(params) == 0 && strings.TrimSpace(e.RequiredParams) != "" {
		for _, k := range splitCSV(e.RequiredParams) {
			params = append(params, hookParam{Key: k, Source: "config", Type: "string", Required: true})
		}
	}
	return hookExecutorView{HookExecutor: e, Params: params}
}

type hookExecutorInput struct {
	Name           string      `json:"name"`
	Kind           string      `json:"kind"`
	StackID        int64       `json:"stack_id"`
	ServiceName    string      `json:"service_name"`
	ScriptPath     string      `json:"script_path"`
	RequiredParams string      `json:"required_params"`
	Params         []hookParam `json:"params"`
	TimeoutSeconds int         `json:"timeout_seconds"`
	Enabled        bool        `json:"enabled"`
}

func (in *hookExecutorInput) validate() error {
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
		return errors.New("timeout must be <= 3600")
	}
	return nil
}
func (s *Server) handleListHookExecutors(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	list, err := s.Store.ListHookExecutors(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "runner_list_failed", err.Error())
		return
	}
	out := make([]hookExecutorView, 0, len(list))
	for _, e := range list {
		out = append(out, executorView(e))
	}
	writeJSON(w, http.StatusOK, map[string]any{"executors": out})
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
		writeError(w, http.StatusBadRequest, "invalid_runner", err.Error())
		return
	}
	paramsJSON, _ := json.Marshal(in.Params)
	e, err := s.Store.CreateHookExecutor(r.Context(), store.HookExecutor{Name: in.Name, Kind: in.Kind, StackID: in.StackID, ServiceName: in.ServiceName, ScriptPath: in.ScriptPath, RequiredParams: in.RequiredParams, ParamsSchema: string(paramsJSON), TimeoutSeconds: in.TimeoutSeconds, Enabled: in.Enabled})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "runner_create_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"executor": executorView(*e)})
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
		writeError(w, http.StatusBadRequest, "invalid_runner", err.Error())
		return
	}
	paramsJSON, _ := json.Marshal(in.Params)
	if err := s.Store.UpdateHookExecutor(r.Context(), store.HookExecutor{ID: id, Name: in.Name, Kind: in.Kind, StackID: in.StackID, ServiceName: in.ServiceName, ScriptPath: in.ScriptPath, RequiredParams: in.RequiredParams, ParamsSchema: string(paramsJSON), TimeoutSeconds: in.TimeoutSeconds, Enabled: in.Enabled}); err != nil {
		writeError(w, http.StatusInternalServerError, "runner_update_failed", err.Error())
		return
	}
	out, _ := s.Store.GetHookExecutor(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"executor": executorView(*out)})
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
		writeError(w, http.StatusInternalServerError, "runner_delete_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type hookWebhookView struct {
	ID              int64             `json:"id"`
	Name            string            `json:"name"`
	StackID         int64             `json:"stack_id"`
	ExecutorID      int64             `json:"executor_id"`
	OverrideParams  []string          `json:"override_params"`
	RestartServices []string          `json:"restart_services"`
	Params          map[string]string `json:"params"`
	VerifySignature bool              `json:"verify_signature"`
	Enabled         bool              `json:"enabled"`
	WebhookURL      string            `json:"webhook_url"`
	Secret          string            `json:"secret,omitempty"`
}

func (s *Server) webhookView(w *store.HookWebhook, revealSecret bool) hookWebhookView {
	token, _ := secret.Decrypt(s.Auth.SecretKey, w.TokenEnc)
	sec, _ := secret.Decrypt(s.Auth.SecretKey, w.SecretEnc)
	params := map[string]string{}
	if plain, err := secret.Decrypt(s.Auth.SecretKey, w.ParamsEnc); err == nil {
		_ = json.Unmarshal([]byte(plain), &params)
	}
	var services []string
	_ = json.Unmarshal([]byte(w.RestartServices), &services)
	if services == nil {
		services = []string{}
	}
	overrides := []string{}
	_ = json.Unmarshal([]byte(w.OverrideParams), &overrides)
	v := hookWebhookView{ID: w.ID, Name: w.Name, StackID: w.StackID, ExecutorID: w.ExecutorID, OverrideParams: overrides, RestartServices: services, Params: params, VerifySignature: w.VerifySignature, Enabled: w.Enabled}
	if token != "" {
		v.WebhookURL = "/api/v1/hooks/" + token
	}
	if revealSecret {
		v.Secret = sec
	}
	return v
}
func (s *Server) handleListHookWebhooks(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	list, err := s.Store.ListHookWebhooks(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "webhook_list_failed", err.Error())
		return
	}
	out := make([]hookWebhookView, 0, len(list))
	for i := range list {
		out = append(out, s.webhookView(&list[i], false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhooks": out})
}

type hookWebhookInput struct {
	Name            string            `json:"name"`
	StackID         int64             `json:"stack_id"`
	ExecutorID      int64             `json:"executor_id"`
	OverrideParams  []string          `json:"override_params"`
	RestartServices []string          `json:"restart_services"`
	Params          map[string]string `json:"params"`
	VerifySignature *bool             `json:"verify_signature"`
	Enabled         bool              `json:"enabled"`
}

func (s *Server) validateWebhookTarget(ctx context.Context, stackID int64, restartServices []string) error {
	if _, err := s.Store.GetStack(ctx, stackID); err != nil {
		return errors.New("stack not found")
	}
	if len(restartServices) == 0 {
		return nil
	}
	services, err := s.Stacks.Catalog(ctx, stackID)
	if err != nil {
		return err
	}
	known := make(map[string]bool, len(services))
	for _, svc := range services {
		known[svc.Name] = true
	}
	for _, name := range restartServices {
		if !known[name] {
			return fmt.Errorf("restart service %q not found in stack", name)
		}
	}
	return nil
}

func (s *Server) handleCreateHookWebhook(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var in hookWebhookInput
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if strings.TrimSpace(in.Name) == "" || in.StackID == 0 || in.ExecutorID == 0 {
		writeError(w, http.StatusBadRequest, "invalid_webhook", "name, stack and runner are required")
		return
	}
	exec, err := s.Store.GetHookExecutor(r.Context(), in.ExecutorID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_runner", "runner not found")
		return
	}
	if err := s.validateOverrideParams(exec, in.OverrideParams); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_override", err.Error())
		return
	}
	if err := s.validateWebhookTarget(r.Context(), in.StackID, in.RestartServices); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_target", err.Error())
		return
	}
	token, sec := randomToken(32), randomToken(32)
	tokenEnc, _ := secret.Encrypt(s.Auth.SecretKey, token)
	secEnc, _ := secret.Encrypt(s.Auth.SecretKey, sec)
	paramsJSON, _ := json.Marshal(in.Params)
	paramsEnc, _ := secret.Encrypt(s.Auth.SecretKey, string(paramsJSON))
	services, _ := json.Marshal(in.RestartServices)
	verify := true
	if in.VerifySignature != nil {
		verify = *in.VerifySignature
	}
	overrides, _ := json.Marshal(in.OverrideParams)
	wb, err := s.Store.CreateHookWebhook(r.Context(), store.HookWebhook{Name: in.Name, StackID: in.StackID, ExecutorID: in.ExecutorID, OverrideParams: string(overrides), RestartServices: string(services), ParamsEnc: paramsEnc, SecretEnc: secEnc, TokenEnc: tokenEnc, TokenHash: tokenHash(token), VerifySignature: verify, Enabled: in.Enabled})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "webhook_create_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"webhook": s.webhookView(wb, true)})
}
func (s *Server) handleUpdateHookWebhook(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	old, err := s.Store.GetHookWebhook(r.Context(), id)
	if err != nil {
		writeStackError(w, err)
		return
	}
	var in hookWebhookInput
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if strings.TrimSpace(in.Name) == "" || in.StackID == 0 || in.ExecutorID == 0 {
		writeError(w, http.StatusBadRequest, "invalid_webhook", "name, stack and runner are required")
		return
	}
	exec, err := s.Store.GetHookExecutor(r.Context(), in.ExecutorID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_runner", "runner not found")
		return
	}
	if err := s.validateOverrideParams(exec, in.OverrideParams); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_override", err.Error())
		return
	}
	if err := s.validateWebhookTarget(r.Context(), in.StackID, in.RestartServices); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_target", err.Error())
		return
	}
	paramsJSON, _ := json.Marshal(in.Params)
	paramsEnc, _ := secret.Encrypt(s.Auth.SecretKey, string(paramsJSON))
	services, _ := json.Marshal(in.RestartServices)
	overrides, _ := json.Marshal(in.OverrideParams)
	old.Name, old.StackID, old.ExecutorID, old.OverrideParams, old.RestartServices, old.ParamsEnc, old.Enabled = in.Name, in.StackID, in.ExecutorID, string(overrides), string(services), paramsEnc, in.Enabled
	if in.VerifySignature != nil {
		old.VerifySignature = *in.VerifySignature
	}
	if err := s.Store.UpdateHookWebhook(r.Context(), *old); err != nil {
		writeError(w, http.StatusInternalServerError, "webhook_update_failed", err.Error())
		return
	}
	out, _ := s.Store.GetHookWebhook(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"webhook": s.webhookView(out, false)})
}
func (s *Server) handleDeleteHookWebhook(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	if err := s.Store.DeleteHookWebhook(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "webhook_delete_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleRegenerateHookWebhook(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	wb, err := s.Store.GetHookWebhook(r.Context(), id)
	if err != nil {
		writeStackError(w, err)
		return
	}
	token, sec := randomToken(32), randomToken(32)
	tokenEnc, _ := secret.Encrypt(s.Auth.SecretKey, token)
	secEnc, _ := secret.Encrypt(s.Auth.SecretKey, sec)
	wb.TokenEnc, wb.SecretEnc, wb.TokenHash = tokenEnc, secEnc, tokenHash(token)
	if err := s.Store.UpdateHookWebhook(r.Context(), *wb); err != nil {
		writeError(w, http.StatusInternalServerError, "webhook_regenerate_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhook": s.webhookView(wb, true)})
}
func (s *Server) handleListHookWebhookRuns(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		return
	}
	runs, err := s.Store.ListHookWebhookRuns(r.Context(), id, 20)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "webhook_runs_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) skipHookRun(wb *store.HookWebhook, branch, commit, message string) *store.HookWebhookRun {
	run, err := s.Store.CreateHookWebhookRun(context.Background(), wb.ID, branch, commit)
	if err != nil {
		return nil
	}
	_ = s.Store.FinishHookWebhookRun(context.Background(), run.ID, "skipped", "", message)
	return run
}

func (s *Server) failHookRun(wb *store.HookWebhook, branch, commit, message string) {
	run, err := s.Store.CreateHookWebhookRun(context.Background(), wb.ID, branch, commit)
	if err != nil {
		return
	}
	_ = s.Store.FinishHookWebhookRun(context.Background(), run.ID, "failed", "", message)
}

func (s *Server) handleListHookRuns(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	webhookID := int64(0)
	if raw := strings.TrimSpace(r.URL.Query().Get("webhook_id")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "invalid_webhook", "invalid webhook id")
			return
		}
		webhookID = n
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := s.Store.ListAllHookWebhookRuns(r.Context(), webhookID, limit)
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
	wb, err := s.Store.GetHookWebhookByTokenHash(r.Context(), tokenHash(token))
	if err != nil || !wb.Enabled {
		writeError(w, http.StatusNotFound, "hook_not_found", "hook not found")
		return
	}
	sec, _ := secret.Decrypt(s.Auth.SecretKey, wb.SecretEnc)
	if wb.VerifySignature && !verifyHookSignature(r, body, sec) {
		writeError(w, http.StatusUnauthorized, "invalid_signature", "invalid webhook signature")
		return
	}
	payloadBody, err := hookPayloadBody(r, body)
	if err != nil {
		s.failHookRun(wb, "", "", err.Error())
		writeError(w, http.StatusBadRequest, "invalid_payload", err.Error())
		return
	}
	ref, commit, branch, repo := parseHookPayload(payloadBody)
	event := r.Header.Get("X-Docompose-Event")
	if event == "" {
		event = "push"
	}
	exec, err := s.Store.GetHookExecutor(r.Context(), wb.ExecutorID)
	if err != nil || !exec.Enabled {
		s.failHookRun(wb, branch, commit, "runner unavailable")
		writeError(w, http.StatusBadRequest, "runner_unavailable", "runner unavailable")
		return
	}
	overrideKeys := []string{}
	_ = json.Unmarshal([]byte(wb.OverrideParams), &overrideKeys)
	reqParams, err := extractOverrideParams(exec, payloadBody, overrideKeys)
	if err != nil {
		s.failHookRun(wb, branch, commit, err.Error())
		writeError(w, http.StatusBadRequest, "invalid_payload", err.Error())
		return
	}
	run, err := s.Store.CreateHookWebhookRun(r.Context(), wb.ID, branch, commit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "run_create_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run_id": run.ID})
	go s.executeHookRun(wb, exec, run.ID, branch, commit, ref, repo, event, reqParams)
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
func hookPayloadBody(r *http.Request, body []byte) ([]byte, error) {
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/x-www-form-urlencoded") {
		values, err := url.ParseQuery(string(body))
		if err != nil {
			return nil, fmt.Errorf("invalid form payload: %w", err)
		}
		payload := values.Get("payload")
		if strings.TrimSpace(payload) == "" {
			return nil, errors.New("form payload is missing payload field")
		}
		return []byte(payload), nil
	}
	return body, nil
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
func (s *Server) hookRunnerLock(id int64) *sync.Mutex {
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
func (s *Server) executeHookRun(wb *store.HookWebhook, exec *store.HookExecutor, runID int64, branch, commit, ref, repo, event string, reqParams map[string]string) {
	lock := s.hookRunnerLock(exec.ID)
	lock.Lock()
	defer lock.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(exec.TimeoutSeconds)*time.Second)
	defer cancel()
	fail := func(err error) {
		_ = s.Store.FinishHookWebhookRun(context.Background(), runID, "failed", "", err.Error())
	}
	stack, err := s.Store.GetStack(context.Background(), wb.StackID)
	if err != nil {
		fail(err)
		return
	}
	params := map[string]string{}
	if plain, err := secret.Decrypt(s.Auth.SecretKey, wb.ParamsEnc); err == nil {
		_ = json.Unmarshal([]byte(plain), &params)
	}
	for k, v := range reqParams {
		params[k] = v
	}
	if err := validateConfigParams(exec, params); err != nil {
		fail(err)
		return
	}
	env, err := hookEnv(params, stack, wb.ID, branch, commit, ref, repo, event)
	if err != nil {
		fail(err)
		return
	}
	if s.Stacks.Engine == nil {
		fail(errors.New("docker engine unavailable"))
		return
	}
	code, out, err := s.Stacks.Engine.ExecService(ctx, runnerProject(ctx, s, exec), exec.ServiceName, exec.ScriptPath, env)
	if err != nil {
		_ = s.Store.FinishHookWebhookRun(context.Background(), runID, "failed", out, err.Error())
		return
	}
	if code == 78 {
		_ = s.Store.FinishHookWebhookRun(context.Background(), runID, "skipped", out, "")
		return
	}
	if code != 0 {
		_ = s.Store.FinishHookWebhookRun(context.Background(), runID, "failed", out, fmt.Sprintf("script exited with %d", code))
		return
	}
	var services []string
	_ = json.Unmarshal([]byte(wb.RestartServices), &services)
	for _, svc := range services {
		if _, err := s.Stacks.ServiceAction(context.Background(), stack.ID, svc, "restart"); err != nil {
			_ = s.Store.FinishHookWebhookRun(context.Background(), runID, "failed", out, "restart "+svc+": "+err.Error())
			return
		}
	}
	_ = s.Store.FinishHookWebhookRun(context.Background(), runID, "succeeded", out, "")
}
func runnerProject(ctx context.Context, s *Server, exec *store.HookExecutor) string {
	if exec.StackID > 0 {
		if st, err := s.Store.GetStack(ctx, exec.StackID); err == nil {
			return st.Name
		}
	}
	return ""
}
func hookEnv(params map[string]string, st *store.Stack, webhookID int64, branch, commit, ref, repo, event string) ([]string, error) {
	values := map[string]string{}
	for k, v := range params {
		if !strings.HasPrefix(k, "DOCOMPOSE_") {
			values[k] = v
		}
	}
	values["DOCOMPOSE_APP_ID"] = strconv.FormatInt(st.ID, 10)
	values["DOCOMPOSE_APP_NAME"] = st.Name
	values["DOCOMPOSE_APP_HOST_PATH"] = st.Path
	values["DOCOMPOSE_COMPOSE_HOST_PATH"] = st.Path + "/compose.yaml"
	values["DOCOMPOSE_HOOK_ID"] = strconv.FormatInt(webhookID, 10)
	values["DOCOMPOSE_BRANCH"] = branch
	values["DOCOMPOSE_COMMIT"] = commit
	values["DOCOMPOSE_REF"] = ref
	values["DOCOMPOSE_REPO"] = repo
	values["DOCOMPOSE_EVENT"] = event
	values["PATH"] = "/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	values["HOME"] = "/root"
	values["GOPATH"] = "/go"
	values["GOCACHE"] = "/root/.cache/go-build"
	env := make([]string, 0, len(values))
	for k, v := range values {
		env = append(env, k+"="+v)
	}
	return env, nil
}
func executorSchema(e *store.HookExecutor) []hookParam {
	params := []hookParam{}
	if strings.TrimSpace(e.ParamsSchema) != "" {
		_ = json.Unmarshal([]byte(e.ParamsSchema), &params)
	}
	if len(params) == 0 && strings.TrimSpace(e.RequiredParams) != "" {
		for _, k := range splitCSV(e.RequiredParams) {
			params = append(params, hookParam{Key: k, Source: "config", Type: "string", Required: true})
		}
	}
	return params
}

func validateConfigParams(e *store.HookExecutor, params map[string]string) error {
	for _, p := range executorSchema(e) {
		v := strings.TrimSpace(params[p.Key])
		if v == "" {
			v = p.Default
		}
		if p.Required && v == "" {
			return fmt.Errorf("missing required parameter %s", p.Key)
		}
		if len(p.Values) > 0 && v != "" && !containsValue(p.Values, v) {
			return fmt.Errorf("parameter %s must be one of %s", p.Key, strings.Join(p.Values, ", "))
		}
	}
	return nil
}

func (s *Server) validateOverrideParams(exec *store.HookExecutor, keys []string) error {
	known := map[string]bool{}
	for _, p := range executorSchema(exec) {
		known[p.Key] = true
	}
	for _, key := range keys {
		if !known[key] {
			return fmt.Errorf("override parameter %q is not defined by runner", key)
		}
		if sensitiveParam(key) {
			return fmt.Errorf("parameter %q cannot be overridden by request", key)
		}
	}
	return nil
}

func sensitiveParam(key string) bool {
	key = strings.ToUpper(key)
	for _, part := range []string{"SECRET", "TOKEN", "PASSWORD", "KEY"} {
		if strings.Contains(key, part) {
			return true
		}
	}
	return false
}

func extractOverrideParams(exec *store.HookExecutor, body []byte, allowed []string) (map[string]string, error) {
	if len(allowed) == 0 {
		return map[string]string{}, nil
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("invalid JSON payload")
	}
	schema := map[string]hookParam{}
	for _, p := range executorSchema(exec) {
		schema[p.Key] = p
	}
	out := map[string]string{}
	for _, key := range allowed {
		p, ok := schema[key]
		if !ok || sensitiveParam(key) {
			continue
		}
		path := p.From
		if strings.TrimSpace(path) == "" {
			path = key
		}
		if v, ok := jsonPath(payload, path); ok {
			out[key] = fmt.Sprint(v)
		}
	}
	return out, nil
}

func jsonPath(v any, path string) (any, bool) {
	cur := v
	for _, part := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[part]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func containsValue(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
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
