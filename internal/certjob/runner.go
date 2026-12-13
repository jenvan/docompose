package certjob

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"docompose/internal/store"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/pkg/stdcopy"
)

func (s *Service) runLego(ctx context.Context, job store.CertificateJob, creds Credentials) ([]byte, []byte, error) {
	imageName := s.Image
	if imageName == "" {
		return nil, nil, fmt.Errorf("lego image is not configured")
	}
	appDir := filepath.Join(s.DataDir, "certjobs", strconv.FormatInt(job.ID, 10))
	hostDir := filepath.Join(s.HostDataDir, "certjobs", strconv.FormatInt(job.ID, 10))
	if s.HostDataDir == "" {
		hostDir = appDir
	}
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		return nil, nil, err
	}
	if err := os.Chmod(appDir, 0o700); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	if _, err := s.Docker.ImageInspect(ctx, imageName); err != nil {
		reader, pullErr := s.Docker.ImagePull(ctx, imageName, image.PullOptions{})
		if pullErr != nil {
			return nil, nil, fmt.Errorf("pull lego image: %w", pullErr)
		}
		_, _ = io.Copy(io.Discard, reader)
		_ = reader.Close()
	}

	args := []string{"--accept-tos", "--email", job.Email, "--dns", job.Provider, "--domains", job.Pattern}
	if job.RootDomain != "" && job.RootDomain != job.Pattern {
		args = append(args, "--domains", job.RootDomain)
	}
	args = append(args, "--path", "/out")
	renew := false
	_ = filepath.WalkDir(appDir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ".crt") {
			renew = true
		}
		return nil
	})
	if renew {
		args = append(args, "renew", "--days", strconv.Itoa(job.RenewBeforeDays), "--force-cert-domains")
	} else {
		args = append(args, "run")
	}
	env := legoEnv(job.Provider, creds)
	created, err := s.Docker.ContainerCreate(ctx, &container.Config{
		Image: imageName, Cmd: args, Env: env,
		Labels: map[string]string{"docompose.certjob": strconv.FormatInt(job.ID, 10)},
	}, &container.HostConfig{
		AutoRemove:  false,
		Binds:       []string{hostDir + ":/out"},
		NetworkMode: "bridge",
	}, nil, nil, "docompose-lego-"+strconv.FormatInt(job.ID, 10)+"-"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err != nil {
		return nil, nil, fmt.Errorf("create lego container: %w", err)
	}
	defer func() {
		_ = s.Docker.ContainerRemove(context.Background(), created.ID, container.RemoveOptions{Force: true})
	}()
	if err := s.Docker.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		return nil, nil, fmt.Errorf("start lego container: %w", err)
	}
	waitCh, errCh := s.Docker.ContainerWait(ctx, created.ID, container.WaitConditionNotRunning)
	select {
	case <-ctx.Done():
		_ = s.Docker.ContainerKill(context.Background(), created.ID, "SIGKILL")
		return nil, nil, ctx.Err()
	case err := <-errCh:
		if err != nil {
			return nil, nil, fmt.Errorf("wait lego container: %w", err)
		}
	case res := <-waitCh:
		if res.StatusCode != 0 {
			logs, _ := s.Docker.ContainerLogs(context.Background(), created.ID, container.LogsOptions{ShowStdout: true, ShowStderr: true, Tail: "100"})
			var b strings.Builder
			if logs != nil {
				_, _ = stdcopy.StdCopy(&b, &b, logs)
				_ = logs.Close()
			}
			return nil, nil, fmt.Errorf("lego exited %d: %s", res.StatusCode, strings.TrimSpace(b.String()))
		}
	}
	certPEM, keyPEM, err := findCertificate(appDir)
	if err != nil {
		return nil, nil, err
	}
	return certPEM, keyPEM, nil
}

func legoEnv(provider string, c Credentials) []string {
	switch provider {
	case "alidns":
		return []string{"ALICLOUD_ACCESS_KEY=" + c.AccessKeyID, "ALICLOUD_SECRET_KEY=" + c.AccessKeySecret, "ALICLOUD_SECURITY_TOKEN=" + c.SecurityToken, "ALICLOUD_PROPAGATION_TIMEOUT=300", "ALICLOUD_POLLING_INTERVAL=5"}
	case "tencentcloud":
		return []string{"TENCENTCLOUD_SECRET_ID=" + c.SecretID, "TENCENTCLOUD_SECRET_KEY=" + c.SecretKey, "TENCENTCLOUD_PROPAGATION_TIMEOUT=300", "TENCENTCLOUD_POLLING_INTERVAL=5"}
	case "cloudflare":
		return []string{"CF_DNS_API_TOKEN=" + c.APIToken, "CLOUDFLARE_PROPAGATION_TIMEOUT=300", "CLOUDFLARE_POLLING_INTERVAL=5"}
	case "godaddy":
		return []string{"GODADDY_API_KEY=" + c.APIKey, "GODADDY_API_SECRET=" + c.APISecret, "GODADDY_PROPAGATION_TIMEOUT=300", "GODADDY_POLLING_INTERVAL=5"}
	default:
		return nil
	}
}

func findCertificate(dir string) ([]byte, []byte, error) {
	type pair struct {
		crt, key string
		mod      time.Time
	}
	var pairs []pair
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".crt") || strings.HasSuffix(d.Name(), ".key") {
			info, err := d.Info()
			if err != nil {
				return nil
			}
			base := strings.TrimSuffix(path, filepath.Ext(path))
			pairs = append(pairs, pair{crt: base + ".crt", key: base + ".key", mod: info.ModTime()})
		}
		return nil
	})
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].mod.After(pairs[j].mod) })
	for _, p := range pairs {
		crt, err := os.ReadFile(p.crt)
		if err != nil {
			continue
		}
		key, err := os.ReadFile(p.key)
		if err != nil {
			continue
		}
		if len(crt) > 0 && len(key) > 0 {
			return crt, key, nil
		}
	}
	return nil, nil, fmt.Errorf("lego certificate output not found")
}
