package caddy

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"

	"docompose/internal/store"
)

type Manager struct {
	Store   *store.Store
	Builder Builder
	Client  *Client
	mu      sync.Mutex
}

func (m *Manager) Push(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.push(ctx, 0)
}

func (m *Manager) SetPanelHost(host string) {
	m.mu.Lock()
	m.Builder.PanelHost = host
	m.mu.Unlock()
}

func (m *Manager) PanelHost() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Builder.PanelHost
}

func (m *Manager) PushExcluding(ctx context.Context, certID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.push(ctx, certID)
}

func (m *Manager) push(ctx context.Context, excludeCertID int64) error {
	sites, err := m.Store.ListSites(ctx)
	if err != nil {
		return err
	}
	certs, err := m.Store.ListCertificates(ctx)
	if err != nil {
		return err
	}
	paths := make(map[int64]CertPath, len(certs))
	filtered := make([]store.Certificate, 0, len(certs))
	for _, c := range certs {
		if c.ID == excludeCertID {
			continue
		}
		filtered = append(filtered, c)
		paths[c.ID] = m.Builder.CertificatePath(c)
	}
	cfg, err := m.Builder.Build(sites, filtered, paths)
	if err != nil {
		return err
	}
	if err := m.Client.Load(ctx, cfg); err != nil {
		for _, s := range sites {
			_ = m.Store.SetSitePushResult(ctx, s.ID, err.Error())
		}
		return err
	}
	for _, s := range sites {
		_ = m.Store.SetSitePushResult(ctx, s.ID, "")
	}
	return nil
}

func (m *Manager) Preview(ctx context.Context) ([]byte, error) {
	sites, err := m.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	certs, err := m.Store.ListCertificates(ctx)
	if err != nil {
		return nil, err
	}
	paths := make(map[int64]CertPath, len(certs))
	for _, c := range certs {
		paths[c.ID] = m.Builder.CertificatePath(c)
	}
	return m.Builder.Build(sites, certs, paths)
}

func (m *Manager) Reconcile(ctx context.Context) error {
	expected, err := m.Preview(ctx)
	if err != nil {
		return err
	}
	current, err := m.Client.CurrentConfig(ctx)
	if err != nil {
		return err
	}
	var want, got any
	if err := json.Unmarshal(expected, &want); err != nil {
		return err
	}
	if err := json.Unmarshal(current, &got); err != nil {
		return err
	}
	wb, _ := json.Marshal(want)
	gb, _ := json.Marshal(got)
	if bytes.Equal(wb, gb) {
		return nil
	}
	return m.Push(ctx)
}

func (m *Manager) Status(ctx context.Context) error {
	return m.Client.Ping(ctx)
}
