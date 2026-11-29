package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"
	"github.com/gorilla/websocket"
)

type Service struct {
	Docker  client.APIClient
	Timeout time.Duration
}

func (s *Service) Attach(ctx context.Context, project, service string, ws *websocket.Conn) error {
	if s.Docker == nil {
		return errors.New("docker unavailable")
	}
	if service == "" {
		return errors.New("service is required")
	}
	containers, err := s.Docker.ContainerList(ctx, container.ListOptions{
		All: false,
		Filters: filters.NewArgs(
			filters.Arg("label", "com.docker.compose.project="+project),
			filters.Arg("label", "com.docker.compose.service="+service),
		),
	})
	if err != nil {
		return err
	}
	if len(containers) == 0 {
		return fmt.Errorf("no running container for service %s", service)
	}
	containerID := containers[0].ID
	exec, err := s.Docker.ContainerExecCreate(ctx, containerID, container.ExecOptions{
		AttachStdin: true, AttachStdout: true, AttachStderr: true, Tty: true,
		Cmd: []string{"/bin/sh"},
	})
	if err != nil {
		return err
	}
	hj, err := s.Docker.ContainerExecAttach(ctx, exec.ID, container.ExecAttachOptions{Tty: true})
	if err != nil {
		return err
	}
	defer hj.Close()
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(wsWriter{ws: ws}, hj.Reader)
	}()
	go func() {
		<-runCtx.Done()
		_ = ws.Close()
	}()
	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			break
		}
		if len(data) == 0 {
			continue
		}
		if strings.HasPrefix(string(data), `{"type":"resize"`) {
			var resize struct {
				Cols int `json:"cols"`
				Rows int `json:"rows"`
			}
			if json.Unmarshal(data, &resize) == nil && resize.Cols > 0 && resize.Rows > 0 {
				_ = s.Docker.ContainerExecResize(runCtx, exec.ID, container.ResizeOptions{
					Height: uint(resize.Rows), Width: uint(resize.Cols),
				})
			}
			continue
		}
		if _, err := hj.Conn.Write(data); err != nil {
			break
		}
	}
	_ = hj.Conn.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
	}
	return nil
}

type wsWriter struct{ ws *websocket.Conn }

func (w wsWriter) Write(p []byte) (int, error) {
	if err := w.ws.WriteMessage(websocket.BinaryMessage, p); err != nil {
		return 0, err
	}
	return len(p), nil
}
