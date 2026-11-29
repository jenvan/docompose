package certjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"docompose/internal/cert"
	"docompose/internal/secret"
	"docompose/internal/store"

	"github.com/docker/docker/client"
)

var (
	ErrValidation = errors.New("validation")
	ErrDocker     = errors.New("docker unavailable")
)

type Credentials struct {
	AccessKeyID     string `json:"access_key_id,omitempty"`
	AccessKeySecret string `json:"access_key_secret,omitempty"`
	SecurityToken   string `json:"security_token,omitempty"`
	SecretID        string `json:"secret_id,omitempty"`
	SecretKey       string `json:"secret_key,omitempty"`
	APIToken        string `json:"api_token,omitempty"`
	APIKey          string `json:"api_key,omitempty"`
	APISecret       string `json:"api_secret,omitempty"`
}

type Input struct {
	Name            string      `json:"name"`
	RootDomain      string      `json:"root_domain"`
	Provider        string      `json:"provider"`
	Credentials     Credentials `json:"credentials"`
	Email           string      `json:"email"`
	Enabled         bool        `json:"enabled"`
	RenewBeforeDays int         `json:"renew_before_days"`
}

type Service struct {
	Store       *store.Store
	Certs       *cert.Service
	Docker      client.APIClient
	Key         [32]byte
	Logger      *slog.Logger
	DataDir     string
	HostDataDir string
	Image       string
	mu          sync.Mutex
	locks       map[int64]*sync.Mutex
}

func (s *Service) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		s.runDue(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.runDue(ctx)
			}
		}
	}()
}

func (s *Service) runDue(ctx context.Context) {
	jobs, err := s.Store.DueCertificateJobs(ctx, time.Now())
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("list due certificate jobs", "error", err)
		}
		return
	}
	for _, j := range jobs {
		if !j.Enabled {
			continue
		}
		if err := s.Run(ctx, j.ID); err != nil && s.Logger != nil {
			s.Logger.Warn("certificate job failed", "job", j.Name, "error", err)
		}
	}
}

func (s *Service) Create(ctx context.Context, in Input) (*store.CertificateJob, error) {
	in, err := s.normalize(ctx, in, 0)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(in.Credentials)
	if err != nil {
		return nil, err
	}
	enc, err := secret.Encrypt(s.Key, string(raw))
	if err != nil {
		return nil, err
	}
	root := strings.TrimPrefix(in.RootDomain, "*.")
	return s.Store.CreateCertificateJob(ctx, in.Name, root, "*."+root, in.Provider, enc, in.Email, in.Enabled, in.RenewBeforeDays)
}

func (s *Service) Update(ctx context.Context, id int64, in Input) (*store.CertificateJob, error) {
	old, err := s.Store.GetCertificateJob(ctx, id)
	if err != nil {
		return nil, err
	}
	enc := old.CredentialsEnc
	if in.Credentials == (Credentials{}) {
		plain, err := secret.Decrypt(s.Key, old.CredentialsEnc)
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(plain), &in.Credentials)
	}
	in, err = s.normalize(ctx, in, id)
	if err != nil {
		return nil, err
	}
	if in.Credentials != (Credentials{}) {
		raw, _ := json.Marshal(in.Credentials)
		enc, err = secret.Encrypt(s.Key, string(raw))
		if err != nil {
			return nil, err
		}
	}
	root := strings.TrimPrefix(in.RootDomain, "*.")
	_, err = s.Store.UpdateCertificateJob(ctx, id, in.Name, root, "*."+root, in.Provider, enc, in.Email, in.Enabled, in.RenewBeforeDays)
	if err != nil {
		return nil, err
	}
	switch {
	case !in.Enabled:
		if err := s.Store.SetCertificateJobNextRun(ctx, id, nil); err != nil {
			return nil, err
		}
	case !old.Enabled || old.RootDomain != root || old.Provider != in.Provider:
		next := time.Now().Add(time.Minute)
		if err := s.Store.SetCertificateJobNextRun(ctx, id, &next); err != nil {
			return nil, err
		}
	}
	return s.Store.GetCertificateJob(ctx, id)
}

func (s *Service) normalize(ctx context.Context, in Input, id int64) (Input, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.RootDomain = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(in.RootDomain)), "*.")
	in.Provider = strings.TrimSpace(in.Provider)
	in.Email = strings.TrimSpace(in.Email)
	if in.Name == "" || in.RootDomain == "" {
		return in, fmt.Errorf("%w: name and root_domain are required", ErrValidation)
	}
	if !validDomain(in.RootDomain) || strings.Contains(in.RootDomain, "*") {
		return in, fmt.Errorf("%w: invalid root_domain", ErrValidation)
	}
	switch in.Provider {
	case "alidns":
		if in.Credentials.AccessKeyID == "" || in.Credentials.AccessKeySecret == "" {
			return in, fmt.Errorf("%w: alidns access key is required", ErrValidation)
		}
	case "tencentcloud":
		if in.Credentials.SecretID == "" || in.Credentials.SecretKey == "" {
			return in, fmt.Errorf("%w: tencentcloud secret is required", ErrValidation)
		}
	case "cloudflare":
		if in.Credentials.APIToken == "" {
			return in, fmt.Errorf("%w: cloudflare api_token is required", ErrValidation)
		}
	case "godaddy":
		if in.Credentials.APIKey == "" || in.Credentials.APISecret == "" {
			return in, fmt.Errorf("%w: godaddy api_key/api_secret is required", ErrValidation)
		}
	default:
		return in, fmt.Errorf("%w: unsupported provider", ErrValidation)
	}
	if in.RenewBeforeDays <= 0 || in.RenewBeforeDays > 90 {
		in.RenewBeforeDays = 30
	}
	exists, err := s.Store.CertificateJobExistsByName(ctx, in.Name, id)
	if err != nil {
		return in, err
	}
	if exists {
		return in, fmt.Errorf("%w: job name already exists", store.ErrConflict)
	}
	rootExists, err := s.Store.CertificateJobExistsByRoot(ctx, in.RootDomain, id)
	if err != nil {
		return in, err
	}
	if rootExists {
		return in, fmt.Errorf("%w: root domain already has a certificate job", store.ErrConflict)
	}
	return in, nil
}

func (s *Service) Run(ctx context.Context, id int64) error {
	job, err := s.Store.GetCertificateJob(ctx, id)
	if err != nil {
		return err
	}
	if s.Docker == nil {
		return ErrDocker
	}
	if s.Certs == nil {
		return fmt.Errorf("certificate service unavailable")
	}
	lock := s.jobLock(id)
	lock.Lock()
	defer lock.Unlock()
	plain, err := secret.Decrypt(s.Key, job.CredentialsEnc)
	if err != nil {
		return fmt.Errorf("decrypt credentials: %w", err)
	}
	var creds Credentials
	if err := json.Unmarshal([]byte(plain), &creds); err != nil {
		return fmt.Errorf("decode credentials: %w", err)
	}
	certPEM, keyPEM, err := s.runLego(ctx, *job, creds)
	if err != nil {
		err = friendlyLegoError(err)
		_ = s.Store.SetCertificateJobResult(ctx, id, "failed", err.Error(), time.Now().Add(time.Hour), nil)
		return err
	}
	var certID *int64
	if job.CertificateID != nil {
		c, err := s.Certs.Rotate(ctx, *job.CertificateID, certPEM, keyPEM, "lego")
		if err != nil {
			_ = s.Store.SetCertificateJobResult(ctx, id, "failed", err.Error(), time.Now().Add(time.Hour), nil)
			return err
		}
		certID = &c.ID
	} else {
		c, err := s.Certs.Upload(ctx, job.Name, certPEM, keyPEM, "lego")
		if err != nil {
			_ = s.Store.SetCertificateJobResult(ctx, id, "failed", err.Error(), time.Now().Add(time.Hour), nil)
			return err
		}
		certID = &c.ID
	}
	_ = s.Store.SetCertificateJobResult(ctx, id, "succeeded", "", time.Now().Add(24*time.Hour), certID)
	return nil
}

func friendlyLegoError(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "AuthFailure.UnauthorizedOperation") && strings.Contains(msg, "tencentcloud"):
		return fmt.Errorf("腾讯云 CAM 权限不足：请给 SecretId 所属子用户授予 QcloudDNSPodFullAccess（或该域名的 CAM 读写权限），然后点“立即运行”；原始错误: %v", err)
	case strings.Contains(msg, "dnspod:DescribeDomainList"):
		return fmt.Errorf("腾讯云 DNSPod 权限不足：缺少 dnspod:DescribeDomainList；请给 SecretId 所属子用户授予 QcloudDNSPodFullAccess，或该域名的 CAM 读写权限；原始错误: %v", err)
	case strings.Contains(msg, "AuthFailure") && strings.Contains(msg, "alidns"):
		return fmt.Errorf("阿里云 RAM 权限不足：请给 AccessKey 所属账号授予 AliyunDNSFullAccess，或该域名的 DNS 读写权限；原始错误: %v", err)
	case strings.Contains(msg, "NXDOMAIN") || strings.Contains(msg, "DNS problem: NXDOMAIN"):
		return fmt.Errorf("DNS-01 TXT 记录未生效：请确认 _acme-challenge.<root> 已创建、test.zhuli.net 在 DNSPod 同一账号下，且没有过早清理；必要时稍后重试（已把 propagation timeout 调大）；原始错误: %v", err)
	case strings.Contains(msg, "unauthorized") && strings.Contains(msg, "cloudflare"):
		return fmt.Errorf("Cloudflare API Token 权限不足：需要 Zone.Zone:Read 与 Zone.DNS:Edit；原始错误: %v", err)
	default:
		return err
	}
}

func (s *Service) jobLock(id int64) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locks == nil {
		s.locks = map[int64]*sync.Mutex{}
	}
	if s.locks[id] == nil {
		s.locks[id] = &sync.Mutex{}
	}
	return s.locks[id]
}

func validDomain(v string) bool {
	if len(v) == 0 || len(v) > 253 || strings.ContainsAny(v, " \t\r\n/*") {
		return false
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 63 || strings.HasPrefix(p, "-") || strings.HasSuffix(p, "-") {
			return false
		}
	}
	return true
}
