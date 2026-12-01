package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (s *Store) ListStacks(ctx context.Context) ([]Stack, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, path, status, source, auto_rollback, deploy_timeout_seconds, sort_order, created_at, updated_at FROM stacks ORDER BY sort_order, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Stack{}
	for rows.Next() {
		st, err := scanStack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

func (s *Store) GetStack(ctx context.Context, id int64) (*Stack, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, name, path, status, source, auto_rollback, deploy_timeout_seconds, sort_order, created_at, updated_at FROM stacks WHERE id = ?`, id)
	st, err := scanStack(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return st, nil
}

func (s *Store) GetStackByName(ctx context.Context, name string) (*Stack, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, name, path, status, source, auto_rollback, deploy_timeout_seconds, sort_order, created_at, updated_at FROM stacks WHERE name = ?`, name)
	st, err := scanStack(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return st, nil
}

type stackScanner interface {
	Scan(dest ...any) error
}

func scanStack(sc stackScanner) (*Stack, error) {
	st := &Stack{}
	var auto int
	var created, updated string
	if err := sc.Scan(&st.ID, &st.Name, &st.Path, &st.Status, &st.Source, &auto, &st.DeployTimeoutSeconds, &st.SortOrder, &created, &updated); err != nil {
		return nil, err
	}
	st.AutoRollback = auto != 0
	st.CreatedAt = mustTime(created)
	st.UpdatedAt = mustTime(updated)
	return st, nil
}

func (s *Store) CreateStack(ctx context.Context, name, path string, autoRollback bool) (*Stack, error) {
	return s.CreateStackWithSource(ctx, name, path, "created", autoRollback)
}

func (s *Store) CreateStackWithSource(ctx context.Context, name, path, source string, autoRollback bool) (*Stack, error) {
	var order int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_order), -1) + 1 FROM stacks`).Scan(&order); err != nil {
		return nil, err
	}
	nowS := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO stacks(name, path, status, source, auto_rollback, sort_order, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		name, path, "idle", source, boolInt(autoRollback), order, nowS, nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetStack(ctx, id)
}

func (s *Store) SetStackStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE stacks SET status = ?, updated_at = ? WHERE id = ?`, status, now(), id)
	return err
}

func (s *Store) SetStackAutoRollback(ctx context.Context, id int64, enabled bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE stacks SET auto_rollback = ?, updated_at = ? WHERE id = ?`, boolInt(enabled), now(), id)
	return err
}

func (s *Store) SetStackDeployTimeout(ctx context.Context, id int64, seconds int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE stacks SET deploy_timeout_seconds = ?, updated_at = ? WHERE id = ?`, seconds, now(), id)
	return err
}

func (s *Store) DeleteStack(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM stacks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateRevision(ctx context.Context, stackID int64, composeChecksum, envChecksum, snapshotRef, reason string) (*StackRevision, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO stack_revisions(stack_id, compose_checksum, env_checksum, snapshot_ref, reason, created_at) VALUES(?,?,?,?,?,?)`,
		stackID, composeChecksum, envChecksum, snapshotRef, reason, now())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &StackRevision{ID: id, StackID: stackID, ComposeChecksum: composeChecksum, EnvChecksum: envChecksum, SnapshotRef: snapshotRef, Reason: reason, CreatedAt: time.Now().UTC()}, nil
}

func (s *Store) ListRevisions(ctx context.Context, stackID int64, limit int) ([]StackRevision, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, stack_id, compose_checksum, env_checksum, snapshot_ref, reason, created_at FROM stack_revisions WHERE stack_id = ? ORDER BY id DESC LIMIT ?`, stackID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StackRevision{}
	for rows.Next() {
		var r StackRevision
		var created string
		if err := rows.Scan(&r.ID, &r.StackID, &r.ComposeChecksum, &r.EnvChecksum, &r.SnapshotRef, &r.Reason, &created); err != nil {
			return nil, err
		}
		r.CreatedAt = mustTime(created)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetRevision(ctx context.Context, id int64) (*StackRevision, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, stack_id, compose_checksum, env_checksum, snapshot_ref, reason, created_at FROM stack_revisions WHERE id = ?`, id)
	var r StackRevision
	var created string
	if err := row.Scan(&r.ID, &r.StackID, &r.ComposeChecksum, &r.EnvChecksum, &r.SnapshotRef, &r.Reason, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	r.CreatedAt = mustTime(created)
	return &r, nil
}

func (s *Store) CreateDeployment(ctx context.Context, stackID int64, revisionID *int64, rollbackOf *int64, triggerType, triggeredBy, status, note string) (*Deployment, error) {
	nowS := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO deployments(stack_id, revision_id, rollback_of, trigger_type, triggered_by, status, note, started_at) VALUES(?,?,?,?,?,?,?,?)`,
		stackID, revisionID, rollbackOf, triggerType, triggeredBy, status, note, nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetDeployment(ctx, id)
}

func (s *Store) GetDeployment(ctx context.Context, id int64) (*Deployment, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, stack_id, revision_id, rollback_of, trigger_type, triggered_by, status, stage, cancel_requested, image_digests, error, note, started_at, finished_at FROM deployments WHERE id = ?`, id)
	return scanDeployment(row)
}

func (s *Store) FinishDeployment(ctx context.Context, id int64, status, imageDigests, errText string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE deployments SET status = ?, image_digests = ?, error = ?, finished_at = ? WHERE id = ?`, status, imageDigests, errText, now(), id)
	return err
}

func (s *Store) SetDeploymentStage(ctx context.Context, id int64, stage string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE deployments SET stage = ? WHERE id = ?`, stage, id)
	return err
}

func (s *Store) RequestDeploymentCancel(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE deployments SET cancel_requested = 1 WHERE id = ? AND status = 'running'`, id)
	return err
}

func (s *Store) ListDeployments(ctx context.Context, stackID int64, limit int) ([]Deployment, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id, stack_id, revision_id, rollback_of, trigger_type, triggered_by, status, stage, cancel_requested, image_digests, error, note, started_at, finished_at FROM deployments`
	args := []any{}
	if stackID > 0 {
		q += ` WHERE stack_id = ?`
		args = append(args, stackID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Deployment{}
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

type deploymentScanner interface {
	Scan(dest ...any) error
}

func scanDeployment(sc deploymentScanner) (*Deployment, error) {
	d := &Deployment{}
	var rev, rollback sql.NullInt64
	var started string
	var finished sql.NullString
	var cancelReq int
	if err := sc.Scan(&d.ID, &d.StackID, &rev, &rollback, &d.TriggerType, &d.TriggeredBy, &d.Status, &d.Stage, &cancelReq, &d.ImageDigests, &d.Error, &d.Note, &started, &finished); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if rev.Valid {
		v := rev.Int64
		d.RevisionID = &v
	}
	if rollback.Valid {
		v := rollback.Int64
		d.RollbackOf = &v
	}
	d.CancelRequested = cancelReq != 0
	d.StartedAt = mustTime(started)
	d.FinishedAt = parseTime(finished)
	return d, nil
}

func (s *Store) RecoverInterrupted(ctx context.Context) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE deployments SET status = 'failed', error = 'interrupted by Docompose restart', finished_at = ? WHERE status = 'running'`, now())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if _, err := tx.ExecContext(ctx, `UPDATE stacks SET status = 'failed', updated_at = ? WHERE status IN ('deploying','rolling_back')`, now()); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}
