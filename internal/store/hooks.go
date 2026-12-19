package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type HookExecutor struct {
	ID             int64     `json:"id"`
	Name           string    `json:"name"`
	Kind           string    `json:"kind"`
	StackID        int64     `json:"stack_id"`
	ServiceName    string    `json:"service_name"`
	ContainerName  string    `json:"-"`
	ScriptPath     string    `json:"script_path"`
	RequiredParams string    `json:"required_params"`
	ParamsSchema   string    `json:"params_schema"`
	TimeoutSeconds int       `json:"timeout_seconds"`
	Enabled        bool      `json:"enabled"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type HookBinding struct {
	ID              int64     `json:"id"`
	StackID         int64     `json:"stack_id"`
	ExecutorID      int64     `json:"executor_id"`
	EnvFile         string    `json:"env_file"`
	BranchFilter    string    `json:"branch_filter"`
	OverrideParams  string    `json:"override_params"`
	RestartServices string    `json:"restart_services"`
	SecretEnc       string    `json:"-"`
	TokenEnc        string    `json:"-"`
	TokenHash       string    `json:"-"`
	VerifySignature bool      `json:"verify_signature"`
	Enabled         bool      `json:"enabled"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type HookRun struct {
	ID         int64      `json:"id"`
	BindingID  int64      `json:"binding_id"`
	Status     string     `json:"status"`
	Branch     string     `json:"branch"`
	CommitSHA  string     `json:"commit"`
	Output     string     `json:"output"`
	Error      string     `json:"error"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

func (s *Store) ListHookExecutors(ctx context.Context) ([]HookExecutor, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,kind,stack_id,service_name,container_name,script_path,required_params,params_schema,timeout_seconds,enabled,created_at,updated_at FROM hook_executors ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HookExecutor{}
	for rows.Next() {
		var e HookExecutor
		var created, updated string
		var enabled int
		if err := rows.Scan(&e.ID, &e.Name, &e.Kind, &e.StackID, &e.ServiceName, &e.ContainerName, &e.ScriptPath, &e.RequiredParams, &e.ParamsSchema, &e.TimeoutSeconds, &enabled, &created, &updated); err != nil {
			return nil, err
		}
		e.Enabled = enabled != 0
		e.CreatedAt = mustTime(created)
		e.UpdatedAt = mustTime(updated)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) GetHookExecutor(ctx context.Context, id int64) (*HookExecutor, error) {
	var e HookExecutor
	var created, updated string
	var enabled int
	err := s.db.QueryRowContext(ctx, `SELECT id,name,kind,stack_id,service_name,container_name,script_path,required_params,params_schema,timeout_seconds,enabled,created_at,updated_at FROM hook_executors WHERE id=?`, id).Scan(&e.ID, &e.Name, &e.Kind, &e.StackID, &e.ServiceName, &e.ContainerName, &e.ScriptPath, &e.RequiredParams, &e.ParamsSchema, &e.TimeoutSeconds, &enabled, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	e.Enabled = enabled != 0
	e.CreatedAt = mustTime(created)
	e.UpdatedAt = mustTime(updated)
	return &e, nil
}

func (s *Store) CreateHookExecutor(ctx context.Context, e HookExecutor) (*HookExecutor, error) {
	nowS := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO hook_executors(name,kind,stack_id,service_name,container_name,script_path,required_params,params_schema,timeout_seconds,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, e.Name, e.Kind, e.StackID, e.ServiceName, e.ContainerName, e.ScriptPath, e.RequiredParams, e.ParamsSchema, e.TimeoutSeconds, boolInt(e.Enabled), nowS, nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetHookExecutor(ctx, id)
}

func (s *Store) UpdateHookExecutor(ctx context.Context, e HookExecutor) error {
	_, err := s.db.ExecContext(ctx, `UPDATE hook_executors SET name=?,kind=?,stack_id=?,service_name=?,container_name=?,script_path=?,required_params=?,params_schema=?,timeout_seconds=?,enabled=?,updated_at=? WHERE id=?`, e.Name, e.Kind, e.StackID, e.ServiceName, e.ContainerName, e.ScriptPath, e.RequiredParams, e.ParamsSchema, e.TimeoutSeconds, boolInt(e.Enabled), now(), e.ID)
	return err
}

func (s *Store) DeleteHookExecutor(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM hook_executors WHERE id=?`, id)
	return err
}

func (s *Store) GetHookBindingByStack(ctx context.Context, stackID int64) (*HookBinding, error) {
	return s.scanHookBinding(s.db.QueryRowContext(ctx, `SELECT id,stack_id,executor_id,env_file,branch_filter,restart_services,secret_enc,token_enc,token_hash,enabled,created_at,updated_at FROM hook_bindings WHERE stack_id=?`, stackID))
}

func (s *Store) GetHookBindingByTokenHash(ctx context.Context, hash string) (*HookBinding, error) {
	return s.scanHookBinding(s.db.QueryRowContext(ctx, `SELECT id,stack_id,executor_id,env_file,branch_filter,restart_services,secret_enc,token_enc,token_hash,enabled,created_at,updated_at FROM hook_bindings WHERE token_hash=?`, hash))
}

type hookBindingScanner interface{ Scan(...any) error }

func (s *Store) scanHookBinding(row hookBindingScanner) (*HookBinding, error) {
	var b HookBinding
	var enabled int
	var created, updated string
	err := row.Scan(&b.ID, &b.StackID, &b.ExecutorID, &b.EnvFile, &b.BranchFilter, &b.RestartServices, &b.SecretEnc, &b.TokenEnc, &b.TokenHash, &enabled, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	b.Enabled = enabled != 0
	b.CreatedAt = mustTime(created)
	b.UpdatedAt = mustTime(updated)
	return &b, nil
}

func (s *Store) UpsertHookBinding(ctx context.Context, b HookBinding) (*HookBinding, error) {
	nowS := now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO hook_bindings(stack_id,executor_id,env_file,branch_filter,restart_services,secret_enc,token_enc,token_hash,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(stack_id) DO UPDATE SET executor_id=excluded.executor_id,env_file=excluded.env_file,branch_filter=excluded.branch_filter,restart_services=excluded.restart_services,secret_enc=excluded.secret_enc,token_enc=excluded.token_enc,token_hash=excluded.token_hash,enabled=excluded.enabled,updated_at=excluded.updated_at`, b.StackID, b.ExecutorID, b.EnvFile, b.BranchFilter, b.RestartServices, b.SecretEnc, b.TokenEnc, b.TokenHash, boolInt(b.Enabled), nowS, nowS)
	if err != nil {
		return nil, err
	}
	return s.GetHookBindingByStack(ctx, b.StackID)
}

func (s *Store) CreateHookRun(ctx context.Context, bindingID int64, branch, commit string) (*HookRun, error) {
	nowS := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO hook_runs(binding_id,status,branch,commit,started_at) VALUES(?,?,?,?,?)`, bindingID, "running", branch, commit, nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	var r HookRun
	var started string
	if err := s.db.QueryRowContext(ctx, `SELECT id,binding_id,status,branch,commit,output,error,started_at,finished_at FROM hook_runs WHERE id=?`, id).Scan(&r.ID, &r.BindingID, &r.Status, &r.Branch, &r.CommitSHA, &r.Output, &r.Error, &started, &sql.NullString{}); err != nil {
		return nil, err
	}
	r.StartedAt = mustTime(started)
	return &r, nil
}

func (s *Store) FinishHookRun(ctx context.Context, id int64, status, output, errText string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE hook_runs SET status=?,output=?,error=?,finished_at=? WHERE id=?`, status, output, errText, now(), id)
	return err
}

func (s *Store) ListHookRuns(ctx context.Context, bindingID int64, limit int) ([]HookRun, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,binding_id,status,branch,commit_sha,output,error,started_at,finished_at FROM hook_runs WHERE binding_id=? ORDER BY id DESC LIMIT ?`, bindingID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HookRun{}
	for rows.Next() {
		var r HookRun
		var started string
		var finished sql.NullString
		if err := rows.Scan(&r.ID, &r.BindingID, &r.Status, &r.Branch, &r.CommitSHA, &r.Output, &r.Error, &started, &finished); err != nil {
			return nil, err
		}
		r.StartedAt = mustTime(started)
		if finished.Valid {
			t := mustTime(finished.String)
			r.FinishedAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type HookWebhook struct {
	ID              int64     `json:"id"`
	Name            string    `json:"name"`
	StackID         int64     `json:"stack_id"`
	ExecutorID      int64     `json:"executor_id"`
	BranchFilter    string    `json:"branch_filter"`
	OverrideParams  string    `json:"override_params"`
	RestartServices string    `json:"restart_services"`
	ParamsEnc       string    `json:"-"`
	SecretEnc       string    `json:"-"`
	TokenEnc        string    `json:"-"`
	TokenHash       string    `json:"-"`
	VerifySignature bool      `json:"verify_signature"`
	Enabled         bool      `json:"enabled"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type HookWebhookRun struct {
	ID          int64      `json:"id"`
	WebhookID   int64      `json:"webhook_id"`
	WebhookName string     `json:"webhook_name,omitempty"`
	Status      string     `json:"status"`
	Branch      string     `json:"branch"`
	CommitSHA   string     `json:"commit"`
	Output      string     `json:"output"`
	Error       string     `json:"error"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
}

func (s *Store) ListHookWebhooks(ctx context.Context) ([]HookWebhook, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,stack_id,executor_id,branch_filter,override_params,restart_services,params_enc,secret_enc,token_enc,token_hash,verify_signature,enabled,created_at,updated_at FROM hook_webhooks ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HookWebhook{}
	for rows.Next() {
		w, err := scanHookWebhook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}
func (s *Store) GetHookWebhook(ctx context.Context, id int64) (*HookWebhook, error) {
	return scanHookWebhook(s.db.QueryRowContext(ctx, `SELECT id,name,stack_id,executor_id,branch_filter,override_params,restart_services,params_enc,secret_enc,token_enc,token_hash,verify_signature,enabled,created_at,updated_at FROM hook_webhooks WHERE id=?`, id))
}
func (s *Store) GetHookWebhookByTokenHash(ctx context.Context, hash string) (*HookWebhook, error) {
	return scanHookWebhook(s.db.QueryRowContext(ctx, `SELECT id,name,stack_id,executor_id,branch_filter,override_params,restart_services,params_enc,secret_enc,token_enc,token_hash,verify_signature,enabled,created_at,updated_at FROM hook_webhooks WHERE token_hash=?`, hash))
}

type hookWebhookScanner interface{ Scan(...any) error }

func scanHookWebhook(row hookWebhookScanner) (*HookWebhook, error) {
	var w HookWebhook
	var enabled, verify int
	var created, updated string
	err := row.Scan(&w.ID, &w.Name, &w.StackID, &w.ExecutorID, &w.BranchFilter, &w.OverrideParams, &w.RestartServices, &w.ParamsEnc, &w.SecretEnc, &w.TokenEnc, &w.TokenHash, &verify, &enabled, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	w.VerifySignature = verify != 0
	w.Enabled = enabled != 0
	w.CreatedAt = mustTime(created)
	w.UpdatedAt = mustTime(updated)
	return &w, nil
}
func (s *Store) CreateHookWebhook(ctx context.Context, w HookWebhook) (*HookWebhook, error) {
	nowS := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO hook_webhooks(name,stack_id,executor_id,branch_filter,override_params,restart_services,params_enc,secret_enc,token_enc,token_hash,verify_signature,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, w.Name, w.StackID, w.ExecutorID, w.BranchFilter, w.OverrideParams, w.RestartServices, w.ParamsEnc, w.SecretEnc, w.TokenEnc, w.TokenHash, boolInt(w.VerifySignature), boolInt(w.Enabled), nowS, nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetHookWebhook(ctx, id)
}
func (s *Store) UpdateHookWebhook(ctx context.Context, w HookWebhook) error {
	_, err := s.db.ExecContext(ctx, `UPDATE hook_webhooks SET name=?,stack_id=?,executor_id=?,branch_filter=?,override_params=?,restart_services=?,params_enc=?,secret_enc=?,token_enc=?,token_hash=?,verify_signature=?,enabled=?,updated_at=? WHERE id=?`, w.Name, w.StackID, w.ExecutorID, w.BranchFilter, w.OverrideParams, w.RestartServices, w.ParamsEnc, w.SecretEnc, w.TokenEnc, w.TokenHash, boolInt(w.VerifySignature), boolInt(w.Enabled), now(), w.ID)
	return err
}
func (s *Store) DeleteHookWebhook(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM hook_webhooks WHERE id=?`, id)
	return err
}
func (s *Store) CreateHookWebhookRun(ctx context.Context, webhookID int64, branch, commit string) (*HookWebhookRun, error) {
	nowS := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO hook_webhook_runs(webhook_id,status,branch,commit_sha,started_at) VALUES(?,?,?,?,?)`, webhookID, "running", branch, commit, nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	var r HookWebhookRun
	var started string
	var finished sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT id,webhook_id,status,branch,commit_sha,output,error,started_at,finished_at FROM hook_webhook_runs WHERE id=?`, id).Scan(&r.ID, &r.WebhookID, &r.Status, &r.Branch, &r.CommitSHA, &r.Output, &r.Error, &started, &finished); err != nil {
		return nil, err
	}
	r.StartedAt = mustTime(started)
	return &r, nil
}
func (s *Store) FinishHookWebhookRun(ctx context.Context, id int64, status, output, errText string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE hook_webhook_runs SET status=?,output=?,error=?,finished_at=? WHERE id=?`, status, output, errText, now(), id)
	return err
}
func (s *Store) ListHookWebhookRuns(ctx context.Context, webhookID int64, limit int) ([]HookWebhookRun, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,webhook_id,status,branch,commit_sha,output,error,started_at,finished_at FROM hook_webhook_runs WHERE webhook_id=? ORDER BY id DESC LIMIT ?`, webhookID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HookWebhookRun{}
	for rows.Next() {
		var r HookWebhookRun
		var started string
		var finished sql.NullString
		if err := rows.Scan(&r.ID, &r.WebhookID, &r.Status, &r.Branch, &r.CommitSHA, &r.Output, &r.Error, &started, &finished); err != nil {
			return nil, err
		}
		r.StartedAt = mustTime(started)
		if finished.Valid {
			t := mustTime(finished.String)
			r.FinishedAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListAllHookWebhookRuns(ctx context.Context, webhookID int64, limit int) ([]HookWebhookRun, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	query := `SELECT r.id,r.webhook_id,COALESCE(w.name,''),r.status,r.branch,r.commit_sha,r.output,r.error,r.started_at,r.finished_at
		FROM hook_webhook_runs r LEFT JOIN hook_webhooks w ON w.id=r.webhook_id`
	args := []any{}
	if webhookID > 0 {
		query += ` WHERE r.webhook_id=?`
		args = append(args, webhookID)
	}
	query += ` ORDER BY r.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HookWebhookRun{}
	for rows.Next() {
		var r HookWebhookRun
		var started string
		var finished sql.NullString
		if err := rows.Scan(&r.ID, &r.WebhookID, &r.WebhookName, &r.Status, &r.Branch, &r.CommitSHA, &r.Output, &r.Error, &started, &finished); err != nil {
			return nil, err
		}
		r.StartedAt = mustTime(started)
		if finished.Valid {
			t := mustTime(finished.String)
			r.FinishedAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
