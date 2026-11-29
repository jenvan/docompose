package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaultsAndEnvOverrides(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("caddy:\n  panel_host: admin.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCOMPOSE_CONFIG", cfgPath)
	t.Setenv("APP_SECRET_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DOCOMPOSE_HTTP_ADDR", "127.0.0.1:18080")
	t.Setenv("DOCOMPOSE_DATA_DIR", filepath.Join(dir, "data"))
	t.Setenv("DOCOMPOSE_STACKS_ROOT", filepath.Join(dir, "stacks"))
	t.Setenv("DOCOMPOSE_CERTS_DIR", filepath.Join(dir, "certs"))
	t.Setenv("CADDY_ADMIN_SOCKET", filepath.Join(dir, "caddy.sock"))
	t.Setenv("DOCOMPOSE_PANEL_HOST", "panel.example.com")
	t.Setenv("DOCOMPOSE_CADDY_CONTAINER", "edge-caddy")
	t.Setenv("DOCOMPOSE_ADMIN_PASSWORD", "admin-pass-123")

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Caddy.PanelHost != "panel.example.com" {
		t.Fatalf("panel host = %q", cfg.Caddy.PanelHost)
	}
	if cfg.HTTP.Addr != "127.0.0.1:18080" {
		t.Fatalf("addr = %q", cfg.HTTP.Addr)
	}
	if cfg.Data.DBPath != filepath.Join(dir, "data", "docompose.db") {
		t.Fatalf("db path = %q", cfg.Data.DBPath)
	}
	if cfg.Caddy.ContainerName != "edge-caddy" {
		t.Fatalf("caddy container = %q", cfg.Caddy.ContainerName)
	}
	if cfg.AdminUsername != "admin" || cfg.AdminPassword != "admin-pass-123" {
		t.Fatalf("admin seed = %q/%q", cfg.AdminUsername, cfg.AdminPassword)
	}
	if cfg.SecretKey == [32]byte{} {
		t.Fatal("secret key not derived")
	}
}

func TestLoadRejectsShortSecret(t *testing.T) {
	t.Setenv("APP_SECRET_KEY", "short")
	t.Setenv("DOCOMPOSE_DATA_DIR", t.TempDir())
	t.Setenv("DOCOMPOSE_STACKS_ROOT", t.TempDir())
	t.Setenv("DOCOMPOSE_CERTS_DIR", t.TempDir())
	t.Setenv("CADDY_ADMIN_SOCKET", filepath.Join(t.TempDir(), "caddy.sock"))
	if _, err := Load(""); err == nil {
		t.Fatal("expected error")
	}
}

func TestLoadRejectsWildcardPanelHost(t *testing.T) {
	t.Setenv("APP_SECRET_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DOCOMPOSE_DATA_DIR", t.TempDir())
	t.Setenv("DOCOMPOSE_STACKS_ROOT", t.TempDir())
	t.Setenv("DOCOMPOSE_CERTS_DIR", t.TempDir())
	t.Setenv("CADDY_ADMIN_SOCKET", filepath.Join(t.TempDir(), "caddy.sock"))
	t.Setenv("DOCOMPOSE_PANEL_HOST", "*.example.com")
	if _, err := Load(""); err == nil {
		t.Fatal("expected wildcard panel host rejection")
	}
}

func TestLoadStrictUnknownKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("caddy:\n  unknown: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCOMPOSE_CONFIG", path)
	t.Setenv("APP_SECRET_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DOCOMPOSE_DATA_DIR", filepath.Join(dir, "data"))
	t.Setenv("DOCOMPOSE_STACKS_ROOT", filepath.Join(dir, "stacks"))
	t.Setenv("DOCOMPOSE_CERTS_DIR", filepath.Join(dir, "certs"))
	t.Setenv("CADDY_ADMIN_SOCKET", filepath.Join(dir, "caddy.sock"))
	if _, err := Load(""); err == nil {
		t.Fatal("expected unknown key rejection")
	}
}
