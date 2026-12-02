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
	RestartServices string    `json:"restart_services"`
	SecretEnc       string    `json:"-"`
	TokenEnc        string    `json:"-"`
	TokenHash       string    `json:"-"`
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
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,kind,stack_id,service_name,container_name,script_path,required_params,timeout_seconds,enabled,created_at,updated_at FROM hook_executors ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HookExecutor{}
	for rows.Next() {
		var e HookExecutor
		var created, updated string
		var enabled int
		if err := rows.Scan(&e.ID, &e.Name, &e.Kind, &e.ContainerName, &e.ScriptPath, &e.RequiredParams, &e.TimeoutSeconds, &enabled, &created, &updated); err != nil {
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
	err := s.db.QueryRowContext(ctx, `SELECT id,name,kind,stack_id,service_name,container_name,script_path,required_params,timeout_seconds,enabled,created_at,updated_at FROM hook_executors WHERE id=?`, id).Scan(&e.ID, &e.Name, &e.Kind, &e.ContainerName, &e.ScriptPath, &e.RequiredParams, &e.TimeoutSeconds, &enabled, &created, &updated)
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
	res, err := s.db.ExecContext(ctx, `INSERT INTO hook_executors(name,kind,container_name,script_path,required_params,timeout_seconds,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`, e.Name, e.Kind, e.ContainerName, e.ScriptPath, e.RequiredParams, e.TimeoutSeconds, boolInt(e.Enabled), nowS, nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetHookExecutor(ctx, id)
}

func (s *Store) UpdateHookExecutor(ctx context.Context, e HookExecutor) error {
	_, err := s.db.ExecContext(ctx, `UPDATE hook_executors SET name=?,kind=?,container_name=?,script_path=?,required_params=?,timeout_seconds=?,enabled=?,updated_at=? WHERE id=?`, e.Name, e.Kind, e.ContainerName, e.ScriptPath, e.RequiredParams, e.TimeoutSeconds, boolInt(e.Enabled), now(), e.ID)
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
