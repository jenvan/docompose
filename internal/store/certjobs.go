package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type CertificateJob struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	RootDomain      string     `json:"root_domain"`
	Pattern         string     `json:"pattern"`
	Provider        string     `json:"provider"`
	CredentialsEnc  string     `json:"-"`
	Email           string     `json:"email"`
	Enabled         bool       `json:"enabled"`
	RenewBeforeDays int        `json:"renew_before_days"`
	LastRunAt       *time.Time `json:"last_run_at,omitempty"`
	LastStatus      string     `json:"last_status"`
	LastError       string     `json:"last_error"`
	NextRunAt       *time.Time `json:"next_run_at,omitempty"`
	CertificateID   *int64     `json:"certificate_id,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func scanCertJob(sc interface{ Scan(...any) error }) (*CertificateJob, error) {
	j := &CertificateJob{}
	var enabled int
	var lastRun, nextRun sql.NullString
	var cert sql.NullInt64
	var created, updated string
	if err := sc.Scan(&j.ID, &j.Name, &j.RootDomain, &j.Pattern, &j.Provider, &j.CredentialsEnc, &j.Email, &enabled, &j.RenewBeforeDays, &lastRun, &j.LastStatus, &j.LastError, &nextRun, &cert, &created, &updated); err != nil {
		return nil, err
	}
	j.Enabled = enabled != 0
	j.LastRunAt = parseTime(lastRun)
	j.NextRunAt = parseTime(nextRun)
	if cert.Valid {
		v := cert.Int64
		j.CertificateID = &v
	}
	j.CreatedAt = mustTime(created)
	j.UpdatedAt = mustTime(updated)
	return j, nil
}

func (s *Store) CreateCertificateJob(ctx context.Context, name, rootDomain, pattern, provider, credentialsEnc, email string, enabled bool, renewBeforeDays int) (*CertificateJob, error) {
	nowS := now()
	var next any = time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano)
	if !enabled {
		next = nil
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO certificate_jobs(name, root_domain, pattern, provider, credentials_enc, email, enabled, renew_before_days, last_status, next_run_at, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		name, rootDomain, pattern, provider, credentialsEnc, email, boolInt(enabled), renewBeforeDays, "pending", next, nowS, nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetCertificateJob(ctx, id)
}

func (s *Store) UpdateCertificateJob(ctx context.Context, id int64, name, rootDomain, pattern, provider, credentialsEnc, email string, enabled bool, renewBeforeDays int) (*CertificateJob, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE certificate_jobs SET name=?, root_domain=?, pattern=?, provider=?, credentials_enc=?, email=?, enabled=?, renew_before_days=?, updated_at=? WHERE id=?`,
		name, rootDomain, pattern, provider, credentialsEnc, email, boolInt(enabled), renewBeforeDays, now(), id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	return s.GetCertificateJob(ctx, id)
}

func (s *Store) SetCertificateJobNextRun(ctx context.Context, id int64, next *time.Time) error {
	var nextArg any
	if next != nil {
		nextArg = next.UTC().Format(time.RFC3339Nano)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE certificate_jobs SET next_run_at=?, updated_at=? WHERE id=?`, nextArg, now(), id)
	return err
}

func (s *Store) GetCertificateJob(ctx context.Context, id int64) (*CertificateJob, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, name, root_domain, pattern, provider, credentials_enc, email, enabled, renew_before_days, last_run_at, last_status, last_error, next_run_at, certificate_id, created_at, updated_at FROM certificate_jobs WHERE id=?`, id)
	j, err := scanCertJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

func (s *Store) ListCertificateJobs(ctx context.Context) ([]CertificateJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, root_domain, pattern, provider, credentials_enc, email, enabled, renew_before_days, last_run_at, last_status, last_error, next_run_at, certificate_id, created_at, updated_at FROM certificate_jobs ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CertificateJob{}
	for rows.Next() {
		j, err := scanCertJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (s *Store) DeleteCertificateJob(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM certificate_jobs WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetCertificateJobResult(ctx context.Context, id int64, status, errText string, next time.Time, certID *int64) error {
	var nextArg any
	if !next.IsZero() {
		nextArg = next.UTC().Format(time.RFC3339Nano)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE certificate_jobs SET last_run_at=?, last_status=?, last_error=?, next_run_at=?, certificate_id=COALESCE(?, certificate_id), updated_at=? WHERE id=?`,
		now(), status, errText, nextArg, certID, now(), id)
	return err
}

func (s *Store) DueCertificateJobs(ctx context.Context, at time.Time) ([]CertificateJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, root_domain, pattern, provider, credentials_enc, email, enabled, renew_before_days, last_run_at, last_status, last_error, next_run_at, certificate_id, created_at, updated_at FROM certificate_jobs WHERE enabled=1 AND (next_run_at IS NULL OR next_run_at <= ?) ORDER BY id`, at.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CertificateJob{}
	for rows.Next() {
		j, err := scanCertJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (s *Store) CertificateJobExistsByName(ctx context.Context, name string, exceptID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM certificate_jobs WHERE name=? AND id<>?`, name, exceptID).Scan(&n)
	return n > 0, err
}

func (s *Store) CertificateJobExistsByRoot(ctx context.Context, root string, exceptID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM certificate_jobs WHERE root_domain=? AND id<>?`, root, exceptID).Scan(&n)
	return n > 0, err
}
