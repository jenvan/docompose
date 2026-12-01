package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"docompose/internal/alerts"
	"docompose/internal/api"
	"docompose/internal/auth"
	"docompose/internal/caddy"
	"docompose/internal/cert"
	"docompose/internal/certjob"
	"docompose/internal/compose"
	"docompose/internal/config"
	"docompose/internal/health"
	"docompose/internal/logs"
	"docompose/internal/site"
	"docompose/internal/stack"
	"docompose/internal/store"
	"docompose/internal/terminal"
	"docompose/internal/web"
)

var version = "dev"

type optionalURL struct {
	value string
}

func (o *optionalURL) String() string   { return o.value }
func (o *optionalURL) IsBoolFlag() bool { return true }
func (o *optionalURL) Set(v string) error {
	if v == "true" || v == "" {
		o.value = "http://127.0.0.1:5173"
		return nil
	}
	o.value = v
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "docompose:", err)
		os.Exit(1)
	}
}

func run() error {
	syscall.Umask(0o077)
	if len(os.Args) > 1 && os.Args[1] == "restore" {
		return runRestore(os.Args[2:])
	}
	var (
		configPath string
		webDir     string
		webDev     optionalURL
	)
	flag.StringVar(&configPath, "config", "", "path to config.yaml")
	flag.StringVar(&webDir, "web-dir", "", "explicit static web directory")
	flag.Var(&webDev, "web-dev", "development Vite URL; use --web-dev or --web-dev=http://127.0.0.1:5173")
	showVersion := flag.Bool("version", false, "print version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	api.Version = version

	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	for _, dir := range []string{cfg.Data.Dir, cfg.Stacks.Root, cfg.Caddy.CertsDir, filepath.Dir(cfg.Data.DBPath)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}

	st, err := store.Open(cfg.Data.DBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer st.Close()

	if n, recoverErr := st.RecoverInterrupted(context.Background()); recoverErr != nil {
		logger.Warn("recover interrupted deployments failed", "error", recoverErr)
	} else if n > 0 {
		logger.Warn("marked interrupted deployments as failed", "count", n)
	}

	if host, ok, err := st.GetSetting(context.Background(), "panel_host"); err != nil {
		return err
	} else if ok {
		cfg.Caddy.PanelHost = host
	}
	authSvc := &auth.Service{Store: st, SecureCookie: cfg.HTTP.SecureCookie, SessionTTL: cfg.SessionTTL, SecretKey: cfg.SecretKey}
	if err := seedAdmin(cfg, st, logger); err != nil {
		return err
	}
	if err := resetAdminIfRequested(cfg, st, logger); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	caddyClient := caddy.NewClient(cfg.Caddy.AdminSocket)
	caddyManager := &caddy.Manager{
		Store: st,
		Builder: caddy.Builder{
			AdminSocket:   cfg.Caddy.AdminSocket,
			PanelHost:     cfg.Caddy.PanelHost,
			PanelUpstream: cfg.Caddy.PanelUpstream,
			CertsDir:      cfg.Caddy.CertsDir,
		},
		Client: caddyClient,
	}
	dispatcher := alerts.NewDispatcher(st, logger, cfg.SecretKey)
	certSvc := &cert.Service{Store: st, CertsDir: cfg.Caddy.CertsDir, Manager: caddyManager, Alerts: dispatcher, Logger: logger}
	certSvc.Notify = func(ctx context.Context, c store.Certificate, threshold, days, covered int) {
		dispatcher.EmitCertificateExpiring(ctx, c, threshold, days, covered)
	}
	siteSvc := &site.Service{Store: st, Manager: caddyManager, Alerts: dispatcher, PanelHost: cfg.Caddy.PanelHost, StacksRoot: cfg.Stacks.Root, Logger: logger}
	var engine compose.Engine
	if eng, engineErr := compose.NewDockerEngine(cfg.Docker.Host, cfg.Caddy.ContainerName, logger); engineErr != nil {
		logger.Warn("compose engine unavailable", "error", engineErr)
	} else {
		engine = eng
	}
	stackSvc := &stack.Service{
		Store: st, Root: cfg.Stacks.Root, RevisionsRoot: filepath.Join(cfg.Data.Dir, "revisions"),
		Engine: engine, Caddy: caddyManager, Alerts: dispatcher,
		Sem: make(chan struct{}, cfg.Deploy.GlobalConcurrency), Logger: logger,
	}

	var caddyCtl *caddy.Controller
	if ctl, ctlErr := caddy.NewController(cfg.Docker.Host, cfg.Caddy.ContainerName); ctlErr != nil {
		logger.Warn("caddy controller unavailable", "error", ctlErr)
	} else {
		caddyCtl = ctl
		certSvc.RestartCaddy = ctl.Restart
	}

	certJobSvc := &certjob.Service{
		Store: st, Certs: certSvc, Key: cfg.SecretKey, Logger: logger,
		DataDir: cfg.Data.Dir, HostDataDir: cfg.HostDataDir, Image: cfg.Lego.Image,
	}

	var logHub *logs.Hub
	var terminalSvc *terminal.Service
	if dockerEngine, ok := engine.(*compose.DockerEngine); ok {
		certJobSvc.Docker = dockerEngine.Docker()
		logHub = logs.NewHub(&logs.DockerSource{Client: dockerEngine.Docker()}, logger)
		terminalSvc = &terminal.Service{Docker: dockerEngine.Docker(), Timeout: 15 * time.Minute}
		healthWatcher := &health.Watcher{Store: st, Alerts: dispatcher, Source: &health.DockerSource{Client: dockerEngine.Docker()}, Logger: logger}
		go healthWatcher.Run(ctx)
		certWatcher := &caddy.CertWatcher{Docker: dockerEngine.Docker(), Container: cfg.Caddy.ContainerName, Alerts: dispatcher, Logger: logger}
		go certWatcher.Run(ctx)
		go ensureCaddyNetworks(ctx, st, dockerEngine, logger)
	}

	webHandler, err := web.New(webDev.value, webDir)
	if err != nil {
		return fmt.Errorf("web: %w", err)
	}
	certJobSvc.Start(ctx)
	apiServer := &api.Server{
		Config: cfg, Store: st, Auth: authSvc, Sites: siteSvc, Certs: certSvc, CertJobs: certJobSvc,
		Caddy: caddyManager, CaddyCtl: caddyCtl, Alerts: dispatcher, Stacks: stackSvc, Logs: logHub, Terminal: terminalSvc, Web: webHandler,
		Logger: logger, Start: time.Now(),
	}

	go certSvc.ExpiryLoop(ctx, time.Hour)
	go ensureCaddy(ctx, caddyManager, logger)
	go reconcileCaddy(ctx, caddyManager, logger)

	httpServer := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           apiServer.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		logger.Info("docompose starting", "addr", cfg.HTTP.Addr, "version", version, "panel_host", cfg.Caddy.PanelHost)
		errCh <- httpServer.ListenAndServe()
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case s := <-sig:
		logger.Info("shutting down", "signal", s.String())
	}
	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	return httpServer.Shutdown(shutdownCtx)
}

func seedAdmin(cfg *config.Runtime, st *store.Store, logger *slog.Logger) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	n, err := st.CountAdmins(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		if cfg.AdminPassword != "" {
			logger.Info("admin already initialized; DOCOMPOSE_ADMIN_PASSWORD ignored")
		}
		return nil
	}
	generated := false
	if cfg.AdminPassword == "" {
		pw, err := auth.NewToken(18)
		if err != nil {
			return err
		}
		cfg.AdminPassword = pw
		generated = true
	}
	hash, err := auth.HashPassword(cfg.AdminPassword)
	if err != nil {
		return fmt.Errorf("admin password: %w", err)
	}
	u, err := st.CreateAdmin(ctx, cfg.AdminUsername, hash)
	if err != nil {
		return fmt.Errorf("create admin: %w", err)
	}
	if generated {
		logger.Warn("admin initialized with generated password; change it after login", "username", u.Username, "password", cfg.AdminPassword)
	} else {
		logger.Info("admin initialized", "username", u.Username)
	}
	return nil
}

func resetAdminIfRequested(cfg *config.Runtime, st *store.Store, logger *slog.Logger) error {
	if !cfg.AdminReset {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	n, err := st.CountAdmins(ctx)
	if err != nil || n == 0 {
		return err
	}
	admin, err := st.GetAdminByUsername(ctx, cfg.AdminUsername)
	if err != nil {
		return nil
	}
	if cfg.AdminPassword != "" {
		hash, err := auth.HashPassword(cfg.AdminPassword)
		if err != nil {
			return err
		}
		if err := st.UpdateAdminPassword(ctx, admin.ID, hash); err != nil {
			return err
		}
	}
	if err := st.ClearAdminTOTP(ctx, admin.ID); err != nil {
		return err
	}
	if err := st.RevokeAllSessions(ctx, admin.ID); err != nil {
		return err
	}
	logger.Warn("admin reset applied: TOTP cleared and sessions revoked; remove DOCOMPOSE_ADMIN_RESET from .env", "username", admin.Username, "password_changed", cfg.AdminPassword != "")
	return nil
}

func ensureCaddyNetworks(ctx context.Context, st *store.Store, engine *compose.DockerEngine, logger *slog.Logger) {
	attachAll := func() bool {
		stacks, err := st.ListStacks(ctx)
		if err != nil {
			return false
		}
		ok := true
		for _, stack := range stacks {
			if err := engine.AttachCaddy(ctx, stack.Name); err != nil {
				ok = false
				logger.Warn("attach caddy to stack network failed", "stack", stack.Name, "error", err)
			}
		}
		return ok
	}
	for attempt := 0; attempt < 20; attempt++ {
		time.Sleep(2 * time.Second)
		if attachAll() {
			break
		}
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			attachAll()
		}
	}
}

func reconcileCaddy(ctx context.Context, manager *caddy.Manager, logger *slog.Logger) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reconcileCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := manager.Reconcile(reconcileCtx)
			cancel()
			if err != nil {
				logger.Warn("caddy config reconcile failed", "error", err)
			}
		}
	}
}

func ensureCaddy(ctx context.Context, manager *caddy.Manager, logger *slog.Logger) {
	for {
		pushCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := manager.Push(pushCtx)
		cancel()
		if err == nil {
			logger.Info("caddy configuration pushed")
			return
		}
		logger.Warn("caddy not ready; will retry", "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}
