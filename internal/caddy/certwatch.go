package caddy

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"

	"docompose/internal/alerts"
)

type CertWatcher struct {
	Docker    client.APIClient
	Container string
	Alerts    *alerts.Dispatcher
	Logger    *slog.Logger
	mu        sync.Mutex
	seen      map[string]time.Time
}

func (w *CertWatcher) Run(ctx context.Context) {
	if w.Docker == nil || w.Container == "" {
		return
	}
	var rc io.ReadCloser
	for {
		var err error
		rc, err = w.Docker.ContainerLogs(ctx, w.Container, container.LogsOptions{
			ShowStdout: true, ShowStderr: true, Follow: true, Tail: "0", Timestamps: true,
		})
		if err == nil {
			break
		}
		if w.Logger != nil {
			w.Logger.Warn("caddy cert watcher waiting for container", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
	defer rc.Close()
	sink := &certLineSink{watcher: w}
	_, _ = stdcopy.StdCopy(sink, sink, rc)
	sink.flush()
}

type certLineSink struct {
	watcher *CertWatcher
	buf     strings.Builder
}

func (s *certLineSink) Write(p []byte) (int, error) {
	for _, b := range p {
		if b == '\n' {
			s.flush()
			continue
		}
		s.buf.WriteByte(b)
	}
	return len(p), nil
}

func (s *certLineSink) flush() {
	line := s.buf.String()
	s.buf.Reset()
	domain, errText, ok := ParseCaddyCertError([]byte(line))
	if !ok {
		return
	}
	s.watcher.mu.Lock()
	if s.watcher.seen == nil {
		s.watcher.seen = map[string]time.Time{}
	}
	key := domain
	if key == "" {
		key = "global"
	}
	if t, exists := s.watcher.seen[key]; exists && time.Since(t) < 10*time.Minute {
		s.watcher.mu.Unlock()
		return
	}
	s.watcher.seen[key] = time.Now()
	s.watcher.mu.Unlock()
	if s.watcher.Alerts != nil {
		_ = s.watcher.Alerts.Emit(context.Background(), alerts.Event{
			Type: alerts.EventCaddyCertFailed, DedupeKey: key,
			Data: map[string]any{"domain": domain, "error": errText},
		})
	}
}

// ParseCaddyCertError recognizes Caddy JSON log lines that report a certificate
// acquisition failure. It is intentionally conservative to avoid noisy alerts.
func ParseCaddyCertError(line []byte) (domain, errText string, ok bool) {
	var entry map[string]any
	if err := json.Unmarshal(line, &entry); err != nil {
		return "", "", false
	}
	msg, _ := entry["msg"].(string)
	msg = strings.ToLower(msg)
	if !strings.Contains(msg, "certificate") {
		return "", "", false
	}
	if !strings.Contains(msg, "obtain") && !strings.Contains(msg, "issu") && !strings.Contains(msg, "renew") && !strings.Contains(msg, "error") {
		return "", "", false
	}
	errText, _ = entry["error"].(string)
	if errText == "" && !strings.Contains(msg, "failed") && !strings.Contains(msg, "error") {
		return "", "", false
	}
	for _, key := range []string{"identifier", "domain", "host"} {
		if v, ok := entry[key].(string); ok && v != "" {
			domain = v
			break
		}
	}
	if domain == "" {
		if data, ok := entry["data"].(map[string]any); ok {
			for _, key := range []string{"identifier", "domain", "host"} {
				if v, ok := data[key].(string); ok && v != "" {
					domain = v
					break
				}
			}
		}
	}
	return domain, errText, true
}
