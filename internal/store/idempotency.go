package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type IdempotencyRecord struct {
	ResponseStatus int
	DeploymentID   *int64
}

func (s *Store) GetIdempotency(ctx context.Context, tokenID int64, endpoint, key string) (*IdempotencyRecord, error) {
	row := s.db.QueryRowContext(ctx, `SELECT response_status, deployment_id FROM idempotency_keys WHERE token_id = ? AND endpoint = ? AND key = ? AND expires_at > ?`, tokenID, endpoint, key, now())
	var rec IdempotencyRecord
	var dep sql.NullInt64
	if err := row.Scan(&rec.ResponseStatus, &dep); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if dep.Valid {
		v := dep.Int64
		rec.DeploymentID = &v
	}
	return &rec, nil
}

func (s *Store) SaveIdempotency(ctx context.Context, tokenID int64, endpoint, key, requestHash string, responseStatus int, deploymentID *int64, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO idempotency_keys(token_id, endpoint, key, request_hash, response_status, deployment_id, created_at, expires_at)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(token_id, endpoint, key) DO NOTHING`,
		tokenID, endpoint, key, requestHash, responseStatus, deploymentID, now(), time.Now().UTC().Add(ttl).Format(time.RFC3339Nano))
	return err
}
