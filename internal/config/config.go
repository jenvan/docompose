package config

import (
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed config.default.yaml
var defaultConfig []byte

type Config struct {
	HTTP struct {
		Addr         string `yaml:"addr"`
		SecureCookie bool   `yaml:"secure_cookie"`
	} `yaml:"http"`
	Data struct {
		Dir    string `yaml:"dir"`
		DBPath string `yaml:"db_path"`
	} `yaml:"data"`
	Stacks struct {
		Root string `yaml:"root"`
	} `yaml:"stacks"`
	Caddy struct {
		AdminSocket   string `yaml:"admin_socket"`
		PanelHost     string `yaml:"panel_host"`
		PanelUpstream string `yaml:"panel_upstream"`
		CertsDir      string `yaml:"certs_dir"`
		DataDir       string `yaml:"data_dir"`
		ConfigDir     string `yaml:"config_dir"`
		ContainerName string `yaml:"container_name"`
	} `yaml:"caddy"`
	Docker struct {
		Host string `yaml:"host"`
	} `yaml:"docker"`
	Lego struct {
		Image string `yaml:"image"`
	} `yaml:"lego"`
	Deploy struct {
		GlobalConcurrency   int  `yaml:"global_concurrency"`
		AutoRollbackDefault bool `yaml:"auto_rollback_default"`
	} `yaml:"deploy"`
	Alerts struct {
		Timeout  string `yaml:"timeout"`
		Cooldown string `yaml:"cooldown"`
	} `yaml:"alerts"`
}

type Runtime struct {
	Config
	SecretKey      [32]byte
	AppSecretKey   string
	AdminUsername  string
	AdminPassword  string
	AdminReset     bool
	SessionTTL     time.Duration
	ConfigPath     string
	WorkingDir     string
	HostRoot       string
	HostDataDir    string
	HostStacksRoot string
	HostCaddyRoot  string
	HostCaddyAdmin string
	HostCaddyCerts string
}

func Load(configPath string) (*Runtime, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	if err := loadDotEnv(filepath.Join(cwd, ".env")); err != nil {
		return nil, fmt.Errorf("load .env: %w", err)
	}

	var cfg Config
	if err := decodeStrict(defaultConfig, &cfg); err != nil {
		return nil, fmt.Errorf("decode default config: %w", err)
	}

	path := strings.TrimSpace(os.Getenv("DOCOMPOSE_CONFIG"))
	if path == "" {
		path = configPath
	}
	if path == "" {
		path = filepath.Join(cwd, "config.yaml")
	}
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			if err := decodeStrict(b, &cfg); err != nil {
				return nil, fmt.Errorf("decode %s: %w", path, err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read %s: %w", path, err)
		} else if os.Getenv("DOCOMPOSE_CONFIG") != "" || configPath != "" {
			return nil, fmt.Errorf("config file not found: %s", path)
		} else {
			path = ""
		}
	}

	applyEnv(&cfg)

	rt := &Runtime{Config: cfg, WorkingDir: cwd, ConfigPath: path}
	rt.AppSecretKey = strings.TrimSpace(os.Getenv("APP_SECRET_KEY"))
	if rt.AppSecretKey == "" {
		if path := strings.TrimSpace(os.Getenv("APP_SECRET_KEY_FILE")); path != "" {
			b, err := os.ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("read APP_SECRET_KEY_FILE: %w", err)
			}
			rt.AppSecretKey = strings.TrimSpace(string(b))
		}
	}
	if rt.AppSecretKey == "" && strings.EqualFold(strings.TrimSpace(os.Getenv("DOCOMPOSE_AUTO_SECRET")), "true") {
		secretPath := filepath.Join(cfg.Data.Dir, ".app_secret")
		if b, err := os.ReadFile(secretPath); err == nil {
			rt.AppSecretKey = strings.TrimSpace(string(b))
		} else if errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(cfg.Data.Dir, 0o700); err != nil {
				return nil, fmt.Errorf("create data dir: %w", err)
			}
			raw := make([]byte, 48)
			if _, err := rand.Read(raw); err != nil {
				return nil, err
			}
			rt.AppSecretKey = base64.RawStdEncoding.EncodeToString(raw)
			if err := os.WriteFile(secretPath, []byte(rt.AppSecretKey), 0o600); err != nil {
				return nil, fmt.Errorf("write generated secret: %w", err)
			}
		} else {
			return nil, fmt.Errorf("read generated secret: %w", err)
		}
	}
	if len(rt.AppSecretKey) < 32 {
		return nil, errors.New("APP_SECRET_KEY must be set to at least 32 bytes (or set DOCOMPOSE_AUTO_SECRET=true)")
	}
	rt.AdminReset = strings.EqualFold(strings.TrimSpace(os.Getenv("DOCOMPOSE_ADMIN_RESET")), "true")
	rt.SecretKey = sha256.Sum256([]byte(rt.AppSecretKey))
	rt.AdminUsername = strings.TrimSpace(os.Getenv("DOCOMPOSE_ADMIN_USERNAME"))
	if rt.AdminUsername == "" {
		rt.AdminUsername = "admin"
	}
	rt.AdminPassword = os.Getenv("DOCOMPOSE_ADMIN_PASSWORD")
	if rt.AdminPassword == "" {
		if path := strings.TrimSpace(os.Getenv("DOCOMPOSE_ADMIN_PASSWORD_FILE")); path != "" {
			b, err := os.ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("read DOCOMPOSE_ADMIN_PASSWORD_FILE: %w", err)
			}
			rt.AdminPassword = strings.TrimSpace(string(b))
		}
	}
	rt.SessionTTL = 12 * time.Hour
	if v := strings.TrimSpace(os.Getenv("DOCOMPOSE_SESSION_TTL")); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("invalid DOCOMPOSE_SESSION_TTL: %q", v)
		}
		rt.SessionTTL = d
	}
	if rt.Data.DBPath == "" {
		rt.Data.DBPath = filepath.Join(rt.Data.Dir, "docompose.db")
	}
	if err := rt.Validate(); err != nil {
		return nil, err
	}
	rt.HostRoot = strings.TrimSpace(os.Getenv("DOCOMPOSE_ROOT"))
	if rt.HostRoot != "" {
		rt.HostDataDir = filepath.Join(rt.HostRoot, "data")
		rt.HostCaddyRoot = filepath.Join(rt.HostRoot, "caddy")
		rt.HostCaddyAdmin = filepath.Join(rt.HostCaddyRoot, "admin")
		rt.HostCaddyCerts = filepath.Join(rt.HostCaddyRoot, "certs")
		rt.HostStacksRoot = rt.Stacks.Root
		if !filepath.IsAbs(rt.HostStacksRoot) {
			rt.HostStacksRoot = filepath.Join(rt.HostRoot, "stacks")
		}
	}
	return rt, nil
}

func (c *Runtime) Validate() error {
	if strings.TrimSpace(c.HTTP.Addr) == "" {
		return errors.New("http.addr is required")
	}
	if _, _, err := net.SplitHostPort(c.HTTP.Addr); err != nil {
		return fmt.Errorf("http.addr must be host:port: %w", err)
	}
	if strings.TrimSpace(c.Data.Dir) == "" {
		return errors.New("data.dir is required")
	}
	if strings.TrimSpace(c.Data.DBPath) == "" {
		return errors.New("data.db_path is required")
	}
	if strings.TrimSpace(c.Stacks.Root) == "" {
		return errors.New("stacks.root is required")
	}
	if strings.TrimSpace(c.Caddy.AdminSocket) == "" {
		return errors.New("caddy.admin_socket is required")
	}
	if strings.TrimSpace(c.Caddy.PanelUpstream) == "" {
		return errors.New("caddy.panel_upstream is required")
	}
	if strings.TrimSpace(c.Caddy.ContainerName) == "" {
		return errors.New("caddy.container_name is required")
	}
	if strings.TrimSpace(c.Caddy.CertsDir) == "" {
		return errors.New("caddy.certs_dir is required")
	}
	if c.Deploy.GlobalConcurrency < 1 {
		return errors.New("deploy.global_concurrency must be >= 1")
	}
	if strings.TrimSpace(c.Docker.Host) == "" {
		return errors.New("docker.host is required")
	}
	c.Caddy.PanelHost = strings.ToLower(strings.TrimSpace(c.Caddy.PanelHost))
	if c.Caddy.PanelHost != "" && !validExactHost(c.Caddy.PanelHost) {
		return fmt.Errorf("invalid caddy.panel_host: %q", c.Caddy.PanelHost)
	}
	if _, err := time.ParseDuration(c.Alerts.Timeout); err != nil {
		return fmt.Errorf("invalid alerts.timeout: %w", err)
	}
	if _, err := time.ParseDuration(c.Alerts.Cooldown); err != nil {
		return fmt.Errorf("invalid alerts.cooldown: %w", err)
	}
	return nil
}

func validExactHost(host string) bool {
	if strings.ContainsAny(host, "*/\\") || strings.Contains(host, ":") || strings.Contains(host, "/") {
		return false
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

func applyEnv(c *Config) {
	set := func(key string, dst *string) {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			*dst = v
		}
	}
	set("DOCOMPOSE_HTTP_ADDR", &c.HTTP.Addr)
	set("DOCOMPOSE_DATA_DIR", &c.Data.Dir)
	set("DOCOMPOSE_DB_PATH", &c.Data.DBPath)
	set("DOCOMPOSE_STACKS_ROOT", &c.Stacks.Root)
	set("CADDY_ADMIN_SOCKET", &c.Caddy.AdminSocket)
	set("DOCOMPOSE_PANEL_HOST", &c.Caddy.PanelHost)
	set("DOCOMPOSE_PANEL_UPSTREAM", &c.Caddy.PanelUpstream)
	set("DOCOMPOSE_CERTS_DIR", &c.Caddy.CertsDir)
	set("DOCOMPOSE_CADDY_DATA_DIR", &c.Caddy.DataDir)
	set("DOCOMPOSE_CADDY_CONFIG_DIR", &c.Caddy.ConfigDir)
	set("DOCOMPOSE_CADDY_CONTAINER", &c.Caddy.ContainerName)
	set("DOCKER_HOST", &c.Docker.Host)
	set("DOCOMPOSE_LEGO_IMAGE", &c.Lego.Image)
	if v := strings.TrimSpace(os.Getenv("DOCOMPOSE_GLOBAL_CONCURRENCY")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Deploy.GlobalConcurrency = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("DOCOMPOSE_AUTO_ROLLBACK_DEFAULT")); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Deploy.AutoRollbackDefault = b
		}
	}
	if v := strings.TrimSpace(os.Getenv("DOCOMPOSE_SECURE_COOKIE")); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			c.HTTP.SecureCookie = b
		}
	}
	if v := strings.TrimSpace(os.Getenv("DOCOMPOSE_ALERTS_TIMEOUT")); v != "" {
		c.Alerts.Timeout = v
	}
	if v := strings.TrimSpace(os.Getenv("DOCOMPOSE_ALERTS_COOLDOWN")); v != "" {
		c.Alerts.Cooldown = v
	}
}

func decodeStrict(b []byte, out any) error {
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	return dec.Decode(out)
}

func loadDotEnv(path string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if k == "" {
			continue
		}
		if _, exists := os.LookupEnv(k); !exists {
			_ = os.Setenv(k, v)
		}
	}
	return nil
}
