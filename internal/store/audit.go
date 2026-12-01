package store

import (
	"context"
	"time"
)

func (s *Store) AddAudit(ctx context.Context, actor string, viaToken bool, action, target, result, ip, requestID, details string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO audit_logs(created_at, actor, via_token, action, target, result, ip, request_id, details) VALUES(?,?,?,?,?,?,?,?,?)`, now(), actor, boolInt(viaToken), action, target, result, ip, requestID, details)
	return err
}

func (s *Store) ListAudit(ctx context.Context, limit int) ([]AuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, created_at, actor, via_token, action, target, result, ip, request_id, details FROM audit_logs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditLog{}
	for rows.Next() {
		var a AuditLog
		var created string
		var via int
		if err := rows.Scan(&a.ID, &created, &a.Actor, &via, &a.Action, &a.Target, &a.Result, &a.IP, &a.RequestID, &a.Details); err != nil {
			return nil, err
		}
		a.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		a.ViaToken = via != 0
		out = append(out, a)
	}
	return out, rows.Err()
}
