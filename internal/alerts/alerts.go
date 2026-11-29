package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"docompose/internal/store"
)

const (
	EventDeploySucceeded     = "deploy.succeeded"
	EventDeployFailed        = "deploy.failed"
	EventRollbackSucceeded   = "rollback.succeeded"
	EventRollbackFailed      = "rollback.failed"
	EventContainerUnhealthy  = "container.unhealthy"
	EventCaddyCertFailed     = "caddy.cert_failed"
	EventCaddyPushFailed     = "caddy.push_failed"
	EventCertificateExpiring = "certificate.expiring"
	EventWebhookTest         = "webhook.test"
)

type Event struct {
	ID         string         `json:"event_id"`
	Type       string         `json:"event"`
	OccurredAt time.Time      `json:"occurred_at"`
	Data       map[string]any `json:"data"`
	DedupeKey  string         `json:"-"`
}

type Dispatcher struct {
	Store    *store.Store
	Client   *http.Client
	Logger   *slog.Logger
	mu       sync.Mutex
	seen     map[string]time.Time
	keyValue [32]byte
}

func NewDispatcher(st *store.Store, logger *slog.Logger, key [32]byte) *Dispatcher {
	return &Dispatcher{
		Store:    st,
		Client:   &http.Client{Timeout: 15 * time.Second},
		Logger:   logger,
		seen:     map[string]time.Time{},
		keyValue: key,
	}
}

func (d *Dispatcher) Emit(ctx context.Context, ev Event) error {
	if ev.ID == "" {
		ev.ID = newEventID()
	}
	if ev.OccurredAt.IsZero() {
		ev.OccurredAt = time.Now().UTC()
	}
	cfg, err := d.Store.GetAlertWebhookConfig(ctx)
	if err != nil || !cfg.Enabled || strings.TrimSpace(cfg.URL) == "" {
		return nil
	}
	if cfg.TimeoutMS > 0 {
		d.Client.Timeout = time.Duration(cfg.TimeoutMS) * time.Millisecond
	}
	if !d.allow(cfg.URL, ev, time.Duration(cfg.CooldownSeconds)*time.Second) {
		return nil
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	headers := map[string]string{"Content-Type": "application/json", "User-Agent": "Docompose-Webhook/1"}
	if cfg.HeadersEnc != "" {
		var extra map[string]string
		if raw, err := DecryptString(d.key(), cfg.HeadersEnc); err == nil {
			_ = json.Unmarshal([]byte(raw), &extra)
			for k, v := range extra {
				headers[k] = v
			}
		}
	}
	if cfg.HMACSecretEnc != "" {
		if secret, err := DecryptString(d.key(), cfg.HMACSecretEnc); err == nil && secret != "" {
			h := hmac.New(sha256.New, []byte(secret))
			_, _ = h.Write(body)
			headers["X-Docompose-Signature"] = "sha256=" + hex.EncodeToString(h.Sum(nil))
		}
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(1<<uint(attempt-1)) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(body))
		if err != nil {
			return err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := d.Client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode/100 == 2 {
			return nil
		}
		lastErr = fmt.Errorf("webhook status %d", resp.StatusCode)
		if resp.StatusCode < 500 {
			break
		}
	}
	if d.Logger != nil {
		d.Logger.Warn("webhook delivery failed", "event", ev.Type, "error", lastErr)
	}
	return lastErr
}

func (d *Dispatcher) EmitCertificateExpiring(ctx context.Context, c store.Certificate, threshold, days, covered int) {
	var sans []string
	_ = json.Unmarshal([]byte(c.SANs), &sans)
	_ = d.Emit(ctx, Event{
		Type:      EventCertificateExpiring,
		DedupeKey: fmt.Sprintf("%d:%d", c.ID, threshold),
		Data: map[string]any{
			"certificate_id": c.ID,
			"name":           c.Name,
			"sans":           sans,
			"not_after":      c.NotAfter.UTC().Format(time.RFC3339),
			"days_remaining": days,
			"threshold":      threshold,
			"covered_sites":  covered,
		},
	})
}

func (d *Dispatcher) Test(ctx context.Context) error {
	return d.Emit(ctx, Event{
		Type:      EventWebhookTest,
		DedupeKey: fmt.Sprintf("test:%d", time.Now().UnixNano()),
		Data:      map[string]any{"message": "Docompose webhook test"},
	})
}

func (d *Dispatcher) allow(url string, ev Event, cooldown time.Duration) bool {
	if cooldown <= 0 {
		return true
	}
	key := url + "\x00" + ev.Type + "\x00" + ev.DedupeKey
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	for k, t := range d.seen {
		if now.Sub(t) > cooldown {
			delete(d.seen, k)
		}
	}
	if t, ok := d.seen[key]; ok && now.Sub(t) < cooldown {
		return false
	}
	d.seen[key] = now
	return true
}

func (d *Dispatcher) key() [32]byte {
	return d.keyValue
}

var newEventID = func() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
