package compose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/docker/cli/cli/command"
	cliflags "github.com/docker/cli/cli/flags"
	"github.com/docker/compose/v5/pkg/api"
	composeapi "github.com/docker/compose/v5/pkg/compose"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
)

var ErrUnavailable = errors.New("compose engine unavailable")

type Spec struct {
	Name         string
	Dir          string
	ComposeFile  string
	EnvFile      string
	OverrideFile string
}

type Result struct {
	Digests map[string]string      `json:"digests"`
	PS      []api.ContainerSummary `json:"ps"`
}

type Engine interface {
	Up(ctx context.Context, spec Spec) (Result, error)
	Down(ctx context.Context, name string, volumes bool) error
	Start(ctx context.Context, name string) error
	Stop(ctx context.Context, name string) error
	Ps(ctx context.Context, name string) ([]api.ContainerSummary, error)
	ServiceAction(ctx context.Context, project, service, action string) error
	ScaleService(ctx context.Context, spec Spec, service string, replicas int) error
	Exec(ctx context.Context, containerName, script string, env []string) (int, string, error)
	ExecService(ctx context.Context, project, service, script string, env []string) (int, string, error)
}

type DockerEngine struct {
	docker         client.APIClient
	compose        api.Compose
	caddyContainer string
	logger         *slog.Logger
}

func NewDockerEngine(host, caddyContainer string, logger *slog.Logger) (*DockerEngine, error) {
	if strings.TrimSpace(host) == "" {
		host = "unix:///var/run/docker.sock"
	}
	if strings.HasPrefix(host, "unix://") {
		socket := strings.TrimPrefix(host, "unix://")
		if _, err := os.Stat(socket); err != nil {
			return nil, fmt.Errorf("docker socket %s: %w", socket, err)
		}
	}
	apiClient, err := client.NewClientWithOpts(client.WithHost(host), client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, fmt.Errorf("docker client: %w", err)
	}
	cli, err := command.NewDockerCli(command.WithAPIClient(apiClient))
	if err != nil {
		return nil, fmt.Errorf("docker cli: %w", err)
	}
	if err := cli.Initialize(&cliflags.ClientOptions{Hosts: []string{host}}); err != nil {
		return nil, fmt.Errorf("docker cli initialize: %w", err)
	}
	svc, err := composeapi.NewComposeService(cli)
	if err != nil {
		return nil, fmt.Errorf("compose service: %w", err)
	}
	return &DockerEngine{docker: apiClient, compose: svc, caddyContainer: caddyContainer, logger: logger}, nil
}

func (e *DockerEngine) Docker() client.APIClient { return e.docker }

func (e *DockerEngine) load(ctx context.Context, spec Spec) (*api.ProjectLoadOptions, error) {
	if spec.Name == "" || spec.Dir == "" || spec.ComposeFile == "" {
		return nil, errors.New("invalid compose spec")
	}
	envFiles := []string{spec.EnvFile}
	if _, err := os.Stat(spec.EnvFile); err != nil {
		envFiles = nil
	}
	configPaths := []string{spec.ComposeFile}
	if spec.OverrideFile != "" {
		configPaths = append(configPaths, spec.OverrideFile)
	}
	opts := &api.ProjectLoadOptions{
		ProjectName: spec.Name,
		ConfigPaths: configPaths,
		WorkingDir:  spec.Dir,
		EnvFiles:    envFiles,
	}
	if len(envFiles) > 0 {
		// Stack .env is the stack's source of truth. Preload it before
		// compose-go imports the Docompose process environment, otherwise
		// variables such as APP_SECRET_KEY from the panel container leak
		// into unrelated stacks.
		envMap, err := dotenv.GetEnvFromFile(map[string]string{}, envFiles)
		if err != nil {
			return nil, fmt.Errorf("read stack env: %w", err)
		}
		pairs := make([]string, 0, len(envMap))
		for k, v := range envMap {
			pairs = append(pairs, k+"="+v)
		}
		opts.ProjectOptionsFns = []cli.ProjectOptionsFn{cli.WithEnv(pairs)}
	}
	return opts, nil
}

func (e *DockerEngine) Up(ctx context.Context, spec Spec) (Result, error) {
	opts, err := e.load(ctx, spec)
	if err != nil {
		return Result{}, err
	}
	project, err := e.compose.LoadProject(ctx, *opts)
	if err != nil {
		return Result{}, fmt.Errorf("load compose project: %w", err)
	}
	for name, svc := range project.Services {
		if svc.Build != nil {
			return Result{}, fmt.Errorf("stack %s service %s uses build; build images in CI and use image:", spec.Name, name)
		}
	}
	if err := e.compose.Pull(ctx, project, api.PullOptions{IgnoreFailures: true}); err != nil {
		return Result{}, fmt.Errorf("pull images: %w", err)
	}
	if err := e.compose.Up(ctx, project, api.UpOptions{
		Create: api.CreateOptions{RemoveOrphans: true},
		Start:  api.StartOptions{Wait: true, WaitTimeout: 60 * time.Second},
	}); err != nil {
		return Result{}, fmt.Errorf("compose up: %w", err)
	}
	if err := e.attachCaddy(ctx, spec.Name); err != nil {
		return Result{}, fmt.Errorf("attach caddy network: %w", err)
	}
	ps, err := e.compose.Ps(ctx, spec.Name, api.PsOptions{Project: project, All: true})
	if err != nil {
		return Result{}, fmt.Errorf("compose ps: %w", err)
	}
	digests := map[string]string{}
	for _, c := range ps {
		info, err := e.docker.ContainerInspect(ctx, c.ID)
		if err != nil || info.Image == "" {
			continue
		}
		ref := info.Image
		if imageInfo, err := e.docker.ImageInspect(ctx, info.Image); err == nil && len(imageInfo.RepoDigests) > 0 {
			ref = imageInfo.RepoDigests[0]
		}
		digests[c.Service] = ref
	}
	return Result{Digests: digests, PS: ps}, nil
}

func (e *DockerEngine) Down(ctx context.Context, name string, volumes bool) error {
	e.detachCaddy(ctx, name)
	if err := e.compose.Down(ctx, name, api.DownOptions{RemoveOrphans: true, Volumes: volumes}); err != nil {
		return fmt.Errorf("compose down: %w", err)
	}
	return nil
}

func (e *DockerEngine) Start(ctx context.Context, name string) error {
	if err := e.compose.Start(ctx, name, api.StartOptions{Wait: true, WaitTimeout: 60 * time.Second}); err != nil {
		return fmt.Errorf("compose start: %w", err)
	}
	return e.attachCaddy(ctx, name)
}

func (e *DockerEngine) Stop(ctx context.Context, name string) error {
	e.detachCaddy(ctx, name)
	if err := e.compose.Stop(ctx, name, api.StopOptions{}); err != nil {
		return fmt.Errorf("compose stop: %w", err)
	}
	return nil
}

func (e *DockerEngine) ServiceAction(ctx context.Context, project, service, action string) error {
	list, err := e.docker.ContainerList(ctx, container.ListOptions{All: true, Filters: filters.NewArgs(
		filters.Arg("label", "com.docker.compose.project="+project),
		filters.Arg("label", "com.docker.compose.service="+service),
	)})
	if err != nil {
		return fmt.Errorf("list service containers: %w", err)
	}
	if len(list) == 0 {
		return fmt.Errorf("service %s has no containers", service)
	}
	for _, c := range list {
		switch action {
		case "restart":
			err = e.docker.ContainerRestart(ctx, c.ID, container.StopOptions{Timeout: intPtr(10)})
		case "start":
			err = e.docker.ContainerStart(ctx, c.ID, container.StartOptions{})
		case "stop":
			err = e.docker.ContainerStop(ctx, c.ID, container.StopOptions{Timeout: intPtr(10)})
		default:
			return fmt.Errorf("unknown service action %s", action)
		}
		if err != nil {
			return fmt.Errorf("%s service %s: %w", action, service, err)
		}
	}
	return nil
}

func intPtr(v int) *int { return &v }

func (e *DockerEngine) ScaleService(ctx context.Context, spec Spec, service string, replicas int) error {
	if replicas < 0 || replicas > 100 {
		return errors.New("replicas must be between 0 and 100")
	}
	opts, err := e.load(ctx, spec)
	if err != nil {
		return err
	}
	project, err := e.compose.LoadProject(ctx, *opts)
	if err != nil {
		return fmt.Errorf("load compose project: %w", err)
	}
	svc, ok := project.Services[service]
	if !ok {
		return fmt.Errorf("service %s not found", service)
	}
	svc.Scale = &replicas
	project.Services[service] = svc
	if err := e.compose.Up(ctx, project, api.UpOptions{
		Create: api.CreateOptions{Services: []string{service}},
		Start:  api.StartOptions{Services: []string{service}, Wait: true, WaitTimeout: 60 * time.Second},
	}); err != nil {
		return fmt.Errorf("scale service: %w", err)
	}
	return e.attachCaddy(ctx, spec.Name)
}

func (e *DockerEngine) Exec(ctx context.Context, containerName, script string, env []string) (int, string, error) {
	create, err := e.docker.ContainerExecCreate(ctx, containerName, container.ExecOptions{Cmd: []string{"/bin/sh", "-c", script}, Env: env, AttachStdout: true, AttachStderr: true, Tty: false})
	if err != nil {
		return -1, "", fmt.Errorf("exec create: %w", err)
	}
	resp, err := e.docker.ContainerExecAttach(ctx, create.ID, container.ExecStartOptions{Tty: false})
	if err != nil {
		return -1, "", fmt.Errorf("exec attach: %w", err)
	}
	defer resp.Close()
	var out bytes.Buffer
	_, _ = stdcopy.StdCopy(&out, &out, resp.Reader)
	if out.Len() > 512*1024 {
		return -1, out.String()[:512*1024], errors.New("exec output exceeded 512 KiB")
	}
	info, err := e.docker.ContainerExecInspect(ctx, create.ID)
	if err != nil {
		return -1, out.String(), fmt.Errorf("exec inspect: %w", err)
	}
	return info.ExitCode, out.String(), nil
}

func (e *DockerEngine) ExecService(ctx context.Context, project, service, script string, env []string) (int, string, error) {
	list, err := e.docker.ContainerList(ctx, container.ListOptions{All: true, Filters: filters.NewArgs(
		filters.Arg("label", "com.docker.compose.project="+project),
		filters.Arg("label", "com.docker.compose.service="+service),
	)})
	if err != nil {
		return -1, "", fmt.Errorf("list runner containers: %w", err)
	}
	if len(list) == 0 {
		return -1, "", fmt.Errorf("runner service %s/%s has no containers", project, service)
	}
	for _, c := range list {
		if c.State == "running" {
			return e.Exec(ctx, c.ID, script, env)
		}
	}
	return -1, "", fmt.Errorf("runner service %s/%s is not running", project, service)
}

func (e *DockerEngine) Ps(ctx context.Context, name string) ([]api.ContainerSummary, error) {
	ps, err := e.compose.Ps(ctx, name, api.PsOptions{All: true})
	if err != nil {
		return nil, fmt.Errorf("compose ps: %w", err)
	}
	return ps, nil
}

func (e *DockerEngine) projectNetworks(ctx context.Context, name string) ([]string, error) {
	list, err := e.docker.NetworkList(ctx, network.ListOptions{
		Filters: filters.NewArgs(filters.Arg("label", "com.docker.compose.project="+name)),
	})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(list))
	for _, n := range list {
		if n.Name == "docompose-edge" {
			continue
		}
		out = append(out, n.ID)
	}
	return out, nil
}

func (e *DockerEngine) AttachCaddy(ctx context.Context, project string) error {
	return e.attachCaddy(ctx, project)
}

func (e *DockerEngine) attachCaddy(ctx context.Context, project string) error {
	if e.caddyContainer == "" {
		return nil
	}
	nets, err := e.projectNetworks(ctx, project)
	if err != nil {
		return err
	}
	for _, id := range nets {
		if err := e.docker.NetworkConnect(ctx, id, e.caddyContainer, &network.EndpointSettings{}); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "already exists") || strings.Contains(strings.ToLower(err.Error()), "already connected") {
				continue
			}
			return err
		}
	}
	return nil
}

func (e *DockerEngine) detachCaddy(ctx context.Context, project string) {
	if e.caddyContainer == "" {
		return
	}
	nets, err := e.projectNetworks(ctx, project)
	if err != nil {
		return
	}
	for _, id := range nets {
		_ = e.docker.NetworkDisconnect(ctx, id, e.caddyContainer, true)
	}
}
