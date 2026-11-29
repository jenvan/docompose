package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (s *Store) ListSites(ctx context.Context) ([]Site, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, kind, upstream_type, upstream, stack_id, service_name, service_port, options, enabled, sort_order, last_push_at, last_push_error, last_cert_event, created_at, updated_at FROM sites ORDER BY sort_order, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Site{}
	for rows.Next() {
		site, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *site)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		domains, err := s.loadSiteDomains(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Domains = domains
	}
	return out, nil
}

func (s *Store) GetSite(ctx context.Context, id int64) (*Site, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, name, kind, upstream_type, upstream, stack_id, service_name, service_port, options, enabled, sort_order, last_push_at, last_push_error, last_cert_event, created_at, updated_at FROM sites WHERE id = ?`, id)
	site, err := scanSite(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	domains, err := s.loadSiteDomains(ctx, id)
	if err != nil {
		return nil, err
	}
	site.Domains = domains
	return site, nil
}

type siteScanner interface {
	Scan(dest ...any) error
}

func scanSite(sc siteScanner) (*Site, error) {
	site := &Site{}
	var enabled int
	var stackID sql.NullInt64
	var options string
	var lastPush sql.NullString
	var created, updated string
	if err := sc.Scan(&site.ID, &site.Name, &site.Kind, &site.UpstreamType, &site.Upstream, &stackID, &site.ServiceName, &site.ServicePort, &options, &enabled, &site.SortOrder, &lastPush, &site.LastPushError, &site.LastCertEvent, &created, &updated); err != nil {
		return nil, err
	}
	if stackID.Valid {
		v := stackID.Int64
		site.StackID = &v
	}
	site.Options = options
	site.OptionsData = ParseSiteOptions(options)
	site.Enabled = enabled != 0
	site.LastPushAt = parseTime(lastPush)
	site.CreatedAt = mustTime(created)
	site.UpdatedAt = mustTime(updated)
	return site, nil
}

func ParseSiteOptions(raw string) SiteOptions {
	o := DefaultSiteOptions()
	if strings.TrimSpace(raw) == "" {
		return o
	}
	_ = json.Unmarshal([]byte(raw), &o)
	if o.TLSMode == "" {
		o.TLSMode = "auto"
	}
	if o.Compression == "" {
		o.Compression = "none"
	}
	return o
}

func (s *Store) loadSiteDomains(ctx context.Context, siteID int64) ([]SiteDomain, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, site_id, domain, is_primary, created_at FROM site_domains WHERE site_id = ? ORDER BY is_primary DESC, id`, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteDomain{}
	for rows.Next() {
		var d SiteDomain
		var primary int
		var created string
		if err := rows.Scan(&d.ID, &d.SiteID, &d.Domain, &primary, &created); err != nil {
			return nil, err
		}
		d.IsPrimary = primary != 0
		d.CreatedAt = mustTime(created)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) DomainInUse(ctx context.Context, domain string, exceptSiteID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_domains WHERE domain = ? AND site_id <> ?`, strings.ToLower(strings.TrimSpace(domain)), exceptSiteID).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) CreateSite(ctx context.Context, name, kind, upstreamType, upstream string, stackID *int64, serviceName string, servicePort int, options string, enabled bool, primary string, aliases []string) (*Site, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	nowS := now()
	var sortOrder int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_order), -1) + 1 FROM sites`).Scan(&sortOrder); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO sites(name, kind, upstream_type, upstream, stack_id, service_name, service_port, options, enabled, sort_order, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		name, kind, upstreamType, upstream, stackID, serviceName, servicePort, options, boolInt(enabled), sortOrder, nowS, nowS)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	if err := insertDomains(ctx, tx, id, primary, aliases); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetSite(ctx, id)
}

func (s *Store) UpdateSite(ctx context.Context, id int64, name, kind, upstreamType, upstream string, stackID *int64, serviceName string, servicePort int, options string, enabled bool, primary string, aliases []string) (*Site, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE sites SET name = ?, kind = ?, upstream_type = ?, upstream = ?, stack_id = ?, service_name = ?, service_port = ?, options = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		name, kind, upstreamType, upstream, stackID, serviceName, servicePort, options, boolInt(enabled), now(), id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_domains WHERE site_id = ?`, id); err != nil {
		return nil, err
	}
	if err := insertDomains(ctx, tx, id, primary, aliases); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetSite(ctx, id)
}

func insertDomains(ctx context.Context, tx *sql.Tx, siteID int64, primary string, aliases []string) error {
	nowS := now()
	if _, err := tx.ExecContext(ctx, `INSERT INTO site_domains(site_id, domain, is_primary, created_at) VALUES(?,?,1,?)`, siteID, strings.ToLower(strings.TrimSpace(primary)), nowS); err != nil {
		return err
	}
	seen := map[string]bool{strings.ToLower(strings.TrimSpace(primary)): true}
	for _, a := range aliases {
		a = strings.ToLower(strings.TrimSpace(a))
		if a == "" || seen[a] {
			continue
		}
		seen[a] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO site_domains(site_id, domain, is_primary, created_at) VALUES(?,?,0,?)`, siteID, a, nowS); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeleteSite(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sites WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ReorderSites(ctx context.Context, ids []int64) error {
	return reorder(ctx, s.db, "sites", ids)
}

func (s *Store) SetSitePushResult(ctx context.Context, id int64, errText string) error {
	nowS := now()
	_, err := s.db.ExecContext(ctx, `UPDATE sites SET last_push_at = ?, last_push_error = ?, updated_at = ? WHERE id = ?`, nowS, errText, nowS, id)
	return err
}

func (s *Store) SetSiteCertEvent(ctx context.Context, id int64, event string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sites SET last_cert_event = ?, updated_at = ? WHERE id = ?`, event, now(), id)
	return err
}

func (s *Store) ReorderStacks(ctx context.Context, ids []int64) error {
	return reorder(ctx, s.db, "stacks", ids)
}

func reorder(ctx context.Context, db *sql.DB, table string, ids []int64) error {
	if len(ids) == 0 {
		return fmt.Errorf("empty order")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM `+table)
	if err != nil {
		return err
	}
	existing := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		existing[id] = true
	}
	_ = rows.Close()
	if len(existing) != len(ids) {
		return ErrConflict
	}
	for i, id := range ids {
		if !existing[id] {
			return ErrConflict
		}
		res, err := tx.ExecContext(ctx, `UPDATE `+table+` SET sort_order = ?, updated_at = ? WHERE id = ?`, i, now(), id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return ErrConflict
		}
	}
	return tx.Commit()
}

func expiredCertificate(notAfter time.Time) bool {
	return !notAfter.After(time.Now())
}
