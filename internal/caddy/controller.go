package caddy

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
)

type Controller struct {
	docker    client.APIClient
	container string
}

func NewController(host, containerName string) (*Controller, error) {
	if strings.TrimSpace(containerName) == "" {
		return nil, fmt.Errorf("caddy container name is required")
	}
	if strings.HasPrefix(host, "unix://") {
		socket := strings.TrimPrefix(host, "unix://")
		if _, err := os.Stat(socket); err != nil {
			return nil, fmt.Errorf("docker socket %s: %w", socket, err)
		}
	}
	apiClient, err := client.NewClientWithOpts(client.WithHost(host), client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, err
	}
	return &Controller{docker: apiClient, container: containerName}, nil
}

func (c *Controller) Status(ctx context.Context) (string, error) {
	info, err := c.docker.ContainerInspect(ctx, c.container)
	if err != nil {
		return "missing", err
	}
	if info.State == nil {
		return "unknown", nil
	}
	if info.State.Running {
		return "running", nil
	}
	return "stopped", nil
}

func (c *Controller) Start(ctx context.Context) error {
	if _, err := c.docker.ContainerInspect(ctx, c.container); err != nil {
		return err
	}
	return c.docker.ContainerStart(ctx, c.container, container.StartOptions{})
}

func (c *Controller) Restart(ctx context.Context) error {
	if _, err := c.docker.ContainerInspect(ctx, c.container); err != nil {
		return err
	}
	return c.docker.ContainerRestart(ctx, c.container, container.StopOptions{})
}

func (c *Controller) Stop(ctx context.Context) error {
	if _, err := c.docker.ContainerInspect(ctx, c.container); err != nil {
		return err
	}
	return c.docker.ContainerStop(ctx, c.container, container.StopOptions{})
}
