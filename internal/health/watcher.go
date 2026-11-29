package health

import (
	"context"
	"log/slog"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"

	"docompose/internal/alerts"
	"docompose/internal/store"
)

type Container struct {
	ID      string
	Project string
	Service string
	Health  string
}

type Source interface {
	Containers(ctx context.Context) ([]Container, error)
}

type DockerSource struct {
	Client client.APIClient
}

func (d *DockerSource) Containers(ctx context.Context) ([]Container, error) {
	list, err := d.Client.ContainerList(ctx, container.ListOptions{
		All:     true,
		Filters: filters.NewArgs(filters.Arg("label", "com.docker.compose.project")),
	})
	if err != nil {
		return nil, err
	}
	out := make([]Container, 0, len(list))
	for _, c := range list {
		info, err := d.Client.ContainerInspect(ctx, c.ID)
		if err != nil {
			continue
		}
		health := ""
		if info.State != nil && info.State.Health != nil {
			health = info.State.Health.Status
		}
		out = append(out, Container{
			ID: c.ID, Project: c.Labels["com.docker.compose.project"],
			Service: c.Labels["com.docker.compose.service"], Health: health,
		})
	}
	return out, nil
}

type Watcher struct {
	Store    *store.Store
	Alerts   *alerts.Dispatcher
	Source   Source
	Interval time.Duration
	Logger   *slog.Logger
}

func (w *Watcher) Run(ctx context.Context) {
	if w.Source == nil {
		return
	}
	interval := w.Interval
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	w.scan(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.scan(ctx)
		}
	}
}

func (w *Watcher) scan(ctx context.Context) {
	containers, err := w.Source.Containers(ctx)
	if err != nil {
		if w.Logger != nil {
			w.Logger.Warn("health scan failed", "error", err)
		}
		return
	}
	unhealthy := map[string]int{}
	for _, c := range containers {
		if c.Health != "unhealthy" {
			continue
		}
		unhealthy[c.Project]++
		if w.Alerts != nil {
			_ = w.Alerts.Emit(ctx, alerts.Event{
				Type: alerts.EventContainerUnhealthy, DedupeKey: c.ID,
				Data: map[string]any{"project": c.Project, "service": c.Service, "container_id": c.ID},
			})
		}
	}
	seen := map[string]bool{}
	for project, n := range unhealthy {
		st, err := w.Store.GetStackByName(ctx, project)
		if err != nil {
			continue
		}
		seen[project] = true
		_ = w.Store.SetStackStatus(ctx, st.ID, "degraded")
		_ = n
	}
	stacks, _ := w.Store.ListStacks(ctx)
	for _, st := range stacks {
		if st.Status != "degraded" || seen[st.Name] {
			continue
		}
		_ = w.Store.SetStackStatus(ctx, st.ID, "healthy")
	}
}
