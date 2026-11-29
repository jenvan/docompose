package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (s *Store) CreateCertificate(ctx context.Context, name, fingerprint, sans, issuer string, notBefore, notAfter time.Time, source string) (*Certificate, error) {
	nowS := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO certificates(name, fingerprint, sans, issuer, not_before, not_after, source, current_version, created_at, updated_at) VALUES(?,?,?,?,?,?,?,1,?,?)`,
		name, fingerprint, sans, issuer, notBefore.UTC().Format(time.RFC3339Nano), notAfter.UTC().Format(time.RFC3339Nano), source, nowS, nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.GetCertificate(ctx, id)
}

func (s *Store) GetCertificate(ctx context.Context, id int64) (*Certificate, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, name, fingerprint, sans, issuer, not_before, not_after, source, current_version, last_notified_threshold, last_notified_at, created_at, updated_at FROM certificates WHERE id = ?`, id)
	return scanCertificate(row)
}

func (s *Store) GetCertificateByName(ctx context.Context, name string) (*Certificate, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, name, fingerprint, sans, issuer, not_before, not_after, source, current_version, last_notified_threshold, last_notified_at, created_at, updated_at FROM certificates WHERE name = ?`, name)
	return scanCertificate(row)
}

func (s *Store) GetCertificateByFingerprint(ctx context.Context, fingerprint string) (*Certificate, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, name, fingerprint, sans, issuer, not_before, not_after, source, current_version, last_notified_threshold, last_notified_at, created_at, updated_at FROM certificates WHERE fingerprint = ?`, fingerprint)
	return scanCertificate(row)
}

type certificateScanner interface{ Scan(dest ...any) error }

func scanCertificate(sc certificateScanner) (*Certificate, error) {
	c := &Certificate{}
	var notBefore, notAfter, created, updated string
	var threshold sql.NullInt64
	var notified sql.NullString
	if err := sc.Scan(&c.ID, &c.Name, &c.Fingerprint, &c.SANs, &c.Issuer, &notBefore, &notAfter, &c.Source, &c.CurrentVersion, &threshold, &notified, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	c.NotBefore = mustTime(notBefore)
	c.NotAfter = mustTime(notAfter)
	c.CreatedAt = mustTime(created)
	c.UpdatedAt = mustTime(updated)
	if threshold.Valid {
		v := int(threshold.Int64)
		c.LastNotifiedThreshold = &v
	}
	c.LastNotifiedAt = parseTime(notified)
	return c, nil
}

func (s *Store) ListCertificates(ctx context.Context) ([]Certificate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, fingerprint, sans, issuer, not_before, not_after, source, current_version, last_notified_threshold, last_notified_at, created_at, updated_at FROM certificates ORDER BY not_after, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Certificate{}
	for rows.Next() {
		c, err := scanCertificate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *Store) UpdateCertificate(ctx context.Context, id int64, name, fingerprint, sans, issuer string, notBefore, notAfter time.Time, source string, version int) (*Certificate, error) {
	_, err := s.db.ExecContext(ctx, `UPDATE certificates SET name = ?, fingerprint = ?, sans = ?, issuer = ?, not_before = ?, not_after = ?, source = ?, current_version = ?, last_notified_threshold = NULL, last_notified_at = NULL, updated_at = ? WHERE id = ?`,
		name, fingerprint, sans, issuer, notBefore.UTC().Format(time.RFC3339Nano), notAfter.UTC().Format(time.RFC3339Nano), source, version, now(), id)
	if err != nil {
		return nil, err
	}
	return s.GetCertificate(ctx, id)
}

func (s *Store) RenameCertificate(ctx context.Context, id int64, name string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE certificates SET name=?, updated_at=? WHERE id=?`, name, now(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteCertificate(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM certificates WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) MarkCertificateNotified(ctx context.Context, id int64, threshold int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE certificates SET last_notified_threshold = ?, last_notified_at = ?, updated_at = ? WHERE id = ?`, threshold, now(), now(), id)
	return err
}

func (s *Store) ListCertificatesForExpiry(ctx context.Context) ([]Certificate, error) {
	return s.ListCertificates(ctx)
}

func (s *Store) GetAlertWebhookConfig(ctx context.Context) (*AlertWebhookConfig, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, url, headers_enc, hmac_secret_enc, timeout_ms, cooldown_seconds, enabled, updated_at FROM alert_webhook_config WHERE id = 1`)
	cfg := &AlertWebhookConfig{}
	var enabled int
	var updated string
	err := row.Scan(&cfg.ID, &cfg.URL, &cfg.HeadersEnc, &cfg.HMACSecretEnc, &cfg.TimeoutMS, &cfg.CooldownSeconds, &enabled, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return &AlertWebhookConfig{ID: 1, TimeoutMS: 10000, CooldownSeconds: 300}, nil
	}
	if err != nil {
		return nil, err
	}
	cfg.Enabled = enabled != 0
	cfg.UpdatedAt = mustTime(updated)
	return cfg, nil
}

func (s *Store) UpsertAlertWebhookConfig(ctx context.Context, cfg AlertWebhookConfig) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO alert_webhook_config(id, url, headers_enc, hmac_secret_enc, timeout_ms, cooldown_seconds, enabled, updated_at)
VALUES(1,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET url=excluded.url, headers_enc=excluded.headers_enc, hmac_secret_enc=excluded.hmac_secret_enc, timeout_ms=excluded.timeout_ms, cooldown_seconds=excluded.cooldown_seconds, enabled=excluded.enabled, updated_at=excluded.updated_at`,
		cfg.URL, cfg.HeadersEnc, cfg.HMACSecretEnc, cfg.TimeoutMS, cfg.CooldownSeconds, boolInt(cfg.Enabled), now())
	return err
}

func (s *Store) DashboardCounts(ctx context.Context) (DashboardCounts, error) {
	var c DashboardCounts
	queries := []struct {
		q    string
		dest *int
	}{
		{`SELECT COUNT(*) FROM stacks`, &c.StacksTotal},
		{`SELECT COUNT(*) FROM stacks WHERE status = 'healthy'`, &c.StacksRunning},
		{`SELECT COUNT(*) FROM stacks WHERE status = 'degraded'`, &c.StacksUnhealthy},
		{`SELECT COUNT(*) FROM sites`, &c.SitesTotal},
		{`SELECT COUNT(*) FROM sites WHERE enabled = 1`, &c.SitesEnabled},
		{`SELECT COUNT(*) FROM certificates`, &c.Certificates},
		{`SELECT COUNT(*) FROM certificates WHERE not_after > ? AND not_after <= ?`, &c.CertsExpiring},
		{`SELECT COUNT(*) FROM certificates WHERE not_after <= ?`, &c.CertsExpired},
		{`SELECT COUNT(*) FROM deployments WHERE substr(started_at,1,10) = substr(?,1,10)`, &c.DeploymentsToday},
		{`SELECT COUNT(*) FROM deployments WHERE status IN ('failed','rollback_failed') AND substr(started_at,1,10) = substr(?,1,10)`, &c.DeploymentsFail},
	}
	nowS := time.Now().UTC().Format(time.RFC3339Nano)
	in30 := time.Now().UTC().Add(30 * 24 * time.Hour).Format(time.RFC3339Nano)
	args := [][]any{
		{}, {}, {}, {}, {}, {}, {nowS, in30}, {nowS}, {nowS}, {nowS},
	}
	for i, item := range queries {
		if err := s.db.QueryRowContext(ctx, item.q, args[i]...).Scan(item.dest); err != nil {
			return c, err
		}
	}
	return c, nil
}
