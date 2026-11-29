package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_users`).Scan(&n)
	return n, err
}

func (s *Store) CreateAdmin(ctx context.Context, username, passwordHash string) (*AdminUser, error) {
	nowS := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO admin_users(username, password_hash, created_at, updated_at) VALUES(?,?,?,?)`, username, passwordHash, nowS, nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &AdminUser{ID: id, Username: username, CreatedAt: mustTime(nowS), UpdatedAt: mustTime(nowS)}, nil
}

func (s *Store) GetAdminByUsername(ctx context.Context, username string) (*AdminUser, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, username, password_hash, totp_secret_enc, totp_enabled, created_at, updated_at, last_login_at FROM admin_users WHERE username = ?`, username)
	u := &AdminUser{}
	var created, updated string
	var last sql.NullString
	var totpEnabled int
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.TOTPSecretEnc, &totpEnabled, &created, &updated, &last); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.TOTPEnabled = totpEnabled != 0
	u.CreatedAt = mustTime(created)
	u.UpdatedAt = mustTime(updated)
	u.LastLoginAt = parseTime(last)
	return u, nil
}

func (s *Store) SetAdminTOTP(ctx context.Context, id int64, secretEnc string, enabled bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE admin_users SET totp_secret_enc=?, totp_enabled=?, updated_at=? WHERE id=?`, secretEnc, boolInt(enabled), now(), id)
	return err
}

func (s *Store) ClearAdminTOTP(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE admin_users SET totp_secret_enc='', totp_enabled=0, updated_at=? WHERE id=?`, now(), id)
	return err
}

func (s *Store) RevokeAllSessions(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE admin_sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL`, now(), userID)
	return err
}

func (s *Store) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key=?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO app_settings(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, value, now())
	return err
}

func (s *Store) GetAdminByID(ctx context.Context, id int64) (*AdminUser, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, username, password_hash, totp_secret_enc, totp_enabled, created_at, updated_at, last_login_at FROM admin_users WHERE id = ?`, id)
	u := &AdminUser{}
	var created, updated string
	var last sql.NullString
	var totpEnabled int
	if err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.TOTPSecretEnc, &totpEnabled, &created, &updated, &last); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.TOTPEnabled = totpEnabled != 0
	u.CreatedAt = mustTime(created)
	u.UpdatedAt = mustTime(updated)
	u.LastLoginAt = parseTime(last)
	return u, nil
}

func (s *Store) UpdateAdminPassword(ctx context.Context, id int64, hash string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE admin_users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, now(), id)
	return err
}

func (s *Store) TouchAdminLogin(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE admin_users SET last_login_at = ?, updated_at = ? WHERE id = ?`, now(), now(), id)
	return err
}

func (s *Store) CreateSession(ctx context.Context, userID int64, tokenHash, csrfSecret, ip, userAgent string, expires time.Time) (int64, error) {
	nowS := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO admin_sessions(user_id, token_hash, csrf_secret, ip, user_agent, created_at, last_seen_at, expires_at) VALUES(?,?,?,?,?,?,?,?)`,
		userID, tokenHash, csrfSecret, ip, userAgent, nowS, nowS, expires.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash string) (*AdminSession, error) {
	row := s.db.QueryRowContext(ctx, `SELECT s.id, s.user_id, s.token_hash, s.csrf_secret, s.ip, s.user_agent, s.created_at, s.last_seen_at, s.expires_at, s.revoked_at, u.username
FROM admin_sessions s JOIN admin_users u ON u.id = s.user_id WHERE s.token_hash = ?`, tokenHash)
	sess := &AdminSession{}
	var created, seen, expires string
	var revoked sql.NullString
	if err := row.Scan(&sess.ID, &sess.UserID, &sess.TokenHash, &sess.CSRFSecret, &sess.IP, &sess.UserAgent, &created, &seen, &expires, &revoked, &sess.Username); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	sess.CreatedAt = mustTime(created)
	sess.LastSeenAt = mustTime(seen)
	sess.ExpiresAt = mustTime(expires)
	sess.RevokedAt = parseTime(revoked)
	if sess.RevokedAt != nil || !sess.ExpiresAt.After(time.Now()) {
		return nil, ErrNotFound
	}
	return sess, nil
}

func (s *Store) TouchSession(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE admin_sessions SET last_seen_at = ? WHERE id = ?`, now(), id)
	return err
}

func (s *Store) RevokeSession(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE admin_sessions SET revoked_at = ? WHERE id = ?`, now(), id)
	return err
}

func (s *Store) RevokeOtherSessions(ctx context.Context, userID, keepID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE admin_sessions SET revoked_at = ? WHERE user_id = ? AND id <> ? AND revoked_at IS NULL`, now(), userID, keepID)
	return err
}

func (s *Store) CreateAPIToken(ctx context.Context, name, role, scope, tokenHash, prefix string, expires *time.Time) (*APIToken, error) {
	var exp any
	if expires != nil {
		exp = expires.UTC().Format(time.RFC3339Nano)
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO api_tokens(name, role, stack_scope, token_hash, token_prefix, expires_at, created_at) VALUES(?,?,?,?,?,?,?)`, name, role, scope, tokenHash, prefix, exp, now())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &APIToken{ID: id, Name: name, Role: role, StackScope: scope, TokenPrefix: prefix, ExpiresAt: expires, CreatedAt: time.Now().UTC()}, nil
}

func (s *Store) ListAPITokens(ctx context.Context) ([]APIToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, role, stack_scope, token_prefix, expires_at, last_used_at, paused_at, created_at FROM api_tokens ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		var t APIToken
		var exp, last, paused, created sql.NullString
		if err := rows.Scan(&t.ID, &t.Name, &t.Role, &t.StackScope, &t.TokenPrefix, &exp, &last, &paused, &created); err != nil {
			return nil, err
		}
		t.ExpiresAt = parseTime(exp)
		t.LastUsedAt = parseTime(last)
		t.PausedAt = parseTime(paused)
		t.CreatedAt = mustTime(created.String)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) FindAPITokenByHash(ctx context.Context, tokenHash string) (*APIToken, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, name, role, stack_scope, token_prefix, expires_at, last_used_at, paused_at, created_at FROM api_tokens WHERE token_hash = ?`, tokenHash)
	t := &APIToken{}
	var exp, last, paused, created sql.NullString
	if err := row.Scan(&t.ID, &t.Name, &t.Role, &t.StackScope, &t.TokenPrefix, &exp, &last, &paused, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	t.ExpiresAt = parseTime(exp)
	t.LastUsedAt = parseTime(last)
	t.PausedAt = parseTime(paused)
	t.CreatedAt = mustTime(created.String)
	if t.PausedAt != nil || (t.ExpiresAt != nil && !t.ExpiresAt.After(time.Now())) {
		return nil, ErrNotFound
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, now(), t.ID)
	return t, nil
}

func (s *Store) PauseAPIToken(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE api_tokens SET paused_at = COALESCE(paused_at, ?) WHERE id = ?`, now(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ResumeAPIToken(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE api_tokens SET paused_at = NULL WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteAPIToken(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func mustTime(v string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}
	}
	return t
}

var _ = fmt.Sprintf
