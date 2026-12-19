package api

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"docompose/internal/alerts"
	"docompose/internal/auth"
	"docompose/internal/caddy"
	"docompose/internal/cert"
	"docompose/internal/certjob"
	"docompose/internal/config"
	"docompose/internal/logs"
	"docompose/internal/site"
	"docompose/internal/stack"
	"docompose/internal/store"
	"docompose/internal/terminal"

	"github.com/gorilla/websocket"
	"github.com/skip2/go-qrcode"
)

type Server struct {
	Config    *config.Runtime
	Store     *store.Store
	Auth      *auth.Service
	Sites     *site.Service
	Certs     *cert.Service
	CertJobs  *certjob.Service
	Caddy     *caddy.Manager
	CaddyCtl  *caddy.Controller
	Alerts    *alerts.Dispatcher
	Stacks    *stack.Service
	Logs      *logs.Hub
	Terminal  *terminal.Service
	Web       http.Handler
	Logger    *slog.Logger
	Start     time.Time
	rateMu    sync.Mutex
	rates     map[string]*rateBucket
	hookMu    sync.Mutex
	hookLocks map[int64]*sync.Mutex
}

type rateBucket struct {
	tokens float64
	last   time.Time
}

type ctxKey int

const userKey ctxKey = 1

func (s *Server) Handler() http.Handler {
	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", s.handleHealth)
	root.HandleFunc("GET /readyz", s.handleReady)
	root.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	root.HandleFunc("POST /api/v1/hooks/{token}", s.handleHook)

	root.Handle("GET /api/v1/auth/session", s.requireAuth(http.HandlerFunc(s.handleSession)))
	root.Handle("POST /api/v1/auth/logout", s.requireAuth(http.HandlerFunc(s.handleLogout)))
	root.Handle("POST /api/v1/auth/password", s.requireAuth(http.HandlerFunc(s.handlePassword)))
	root.Handle("GET /api/v1/auth/totp", s.requireAuth(http.HandlerFunc(s.handleTOTPStatus)))
	root.Handle("POST /api/v1/auth/totp/setup", s.requireAuth(http.HandlerFunc(s.handleTOTPSetup)))
	root.Handle("POST /api/v1/auth/totp/enable", s.requireAuth(http.HandlerFunc(s.handleTOTPEnable)))
	root.Handle("POST /api/v1/auth/totp/disable", s.requireAuth(http.HandlerFunc(s.handleTOTPDisable)))

	protected := http.NewServeMux()
	protected.HandleFunc("GET /api/v1/dashboard", s.handleDashboard)
	protected.HandleFunc("GET /api/v1/sites", s.handleListSites)
	protected.HandleFunc("POST /api/v1/sites", s.handleCreateSite)
	protected.HandleFunc("PUT /api/v1/sites/order", s.handleReorderSites)
	protected.HandleFunc("GET /api/v1/sites/{id}", s.handleGetSite)
	protected.HandleFunc("PUT /api/v1/sites/{id}", s.handleUpdateSite)
	protected.HandleFunc("DELETE /api/v1/sites/{id}", s.handleDeleteSite)
	protected.HandleFunc("GET /api/v1/certificates", s.handleListCertificates)
	protected.HandleFunc("POST /api/v1/certificates", s.handleUploadCertificate)
	protected.HandleFunc("GET /api/v1/certificates/{id}", s.handleGetCertificate)
	protected.HandleFunc("GET /api/v1/certificates/{id}/pem", s.handleGetCertificatePEM)
	protected.HandleFunc("POST /api/v1/certificates/{id}/export", s.handleExportCertificatePrivate)
	protected.HandleFunc("PATCH /api/v1/certificates/{id}", s.handleRenameCertificate)
	protected.HandleFunc("PUT /api/v1/certificates/{id}", s.handleRotateCertificate)
	protected.HandleFunc("DELETE /api/v1/certificates/{id}", s.handleDeleteCertificate)
	protected.HandleFunc("GET /api/v1/certificate-jobs", s.handleListCertJobs)
	protected.HandleFunc("POST /api/v1/certificate-jobs", s.handleCreateCertJob)
	protected.HandleFunc("PUT /api/v1/certificate-jobs/{id}", s.handleUpdateCertJob)
	protected.HandleFunc("DELETE /api/v1/certificate-jobs/{id}", s.handleDeleteCertJob)
	protected.HandleFunc("POST /api/v1/certificate-jobs/{id}/run", s.handleRunCertJob)
	protected.HandleFunc("GET /api/v1/stacks", s.handleListStacks)
	protected.HandleFunc("POST /api/v1/stacks", s.handleCreateStack)
	protected.HandleFunc("POST /api/v1/stacks/scan", s.handleScanStacks)
	protected.HandleFunc("PUT /api/v1/stacks/order", s.handleReorderStacks)
	protected.HandleFunc("GET /api/v1/stacks/{id}", s.handleGetStack)
	protected.HandleFunc("PUT /api/v1/stacks/{id}", s.handleUpdateStack)
	protected.HandleFunc("DELETE /api/v1/stacks/{id}", s.handleDeleteStack)
	protected.HandleFunc("GET /api/v1/stacks/{id}/revisions", s.handleListRevisions)
	protected.HandleFunc("GET /api/v1/stacks/{id}/revisions/{revision}/diff", s.handleRevisionDiff)
	protected.HandleFunc("GET /api/v1/stacks/{id}/deployments", s.handleListDeployments)
	protected.HandleFunc("GET /api/v1/stacks/{id}/deployments/{deployment}/diff", s.handleDeploymentDiff)
	protected.HandleFunc("POST /api/v1/stacks/{id}/deployments/{deployment}/cancel", s.handleCancelDeployment)
	protected.HandleFunc("POST /api/v1/stacks/{id}/deploy", s.handleDeployStack)
	protected.HandleFunc("POST /api/v1/stacks/{id}/down", s.handleDownStack)
	protected.HandleFunc("POST /api/v1/stacks/{id}/start", s.handleStartStack)
	protected.HandleFunc("POST /api/v1/stacks/{id}/services/{service}/{action}", s.handleServiceAction)
	protected.HandleFunc("POST /api/v1/stacks/{id}/services/{service}/scale", s.handleScaleService)
	protected.HandleFunc("POST /api/v1/stacks/{id}/stop", s.handleStopStack)
	protected.HandleFunc("POST /api/v1/stacks/{id}/rollback", s.handleRollbackStack)
	protected.HandleFunc("GET /api/v1/stacks/{id}/files", s.handleStackFiles)
	protected.HandleFunc("GET /api/v1/stacks/{id}/files/{name}", s.handleStackFile)
	protected.HandleFunc("PUT /api/v1/stacks/{id}/files/{name}", s.handleUpdateStackFile)
	protected.HandleFunc("GET /api/v1/stacks/{id}/services", s.handleStackServices)
	protected.HandleFunc("GET /api/v1/stacks/{id}/logs", s.handleStackLogs)
	protected.HandleFunc("GET /api/v1/stacks/{id}/services/{service}/terminal", s.handleStackTerminal)
	protected.HandleFunc("GET /api/v1/tokens", s.handleListTokens)
	protected.HandleFunc("POST /api/v1/tokens", s.handleCreateToken)
	protected.HandleFunc("POST /api/v1/tokens/{id}/pause", s.handlePauseToken)
	protected.HandleFunc("POST /api/v1/tokens/{id}/resume", s.handleResumeToken)
	protected.HandleFunc("DELETE /api/v1/tokens/{id}", s.handleDeleteToken)
	protected.HandleFunc("GET /api/v1/alerts", s.handleGetAlerts)
	protected.HandleFunc("PUT /api/v1/alerts", s.handleUpdateAlerts)
	protected.HandleFunc("POST /api/v1/alerts/test", s.handleTestAlert)
	protected.HandleFunc("GET /api/v1/system", s.handleSystem)
	protected.HandleFunc("GET /api/v1/system/upgrade", s.handleGetUpgrade)
	protected.HandleFunc("POST /api/v1/system/upgrade", s.handleRequestUpgrade)
	protected.HandleFunc("GET /api/v1/audit", s.handleListAudit)
	protected.HandleFunc("GET /api/v1/hook-executors", s.handleListHookExecutors)
	protected.HandleFunc("POST /api/v1/hook-executors", s.handleCreateHookExecutor)
	protected.HandleFunc("PUT /api/v1/hook-executors/{id}", s.handleUpdateHookExecutor)
	protected.HandleFunc("DELETE /api/v1/hook-executors/{id}", s.handleDeleteHookExecutor)
	protected.HandleFunc("GET /api/v1/hook-webhooks", s.handleListHookWebhooks)
	protected.HandleFunc("POST /api/v1/hook-webhooks", s.handleCreateHookWebhook)
	protected.HandleFunc("PUT /api/v1/hook-webhooks/{id}", s.handleUpdateHookWebhook)
	protected.HandleFunc("DELETE /api/v1/hook-webhooks/{id}", s.handleDeleteHookWebhook)
	protected.HandleFunc("POST /api/v1/hook-webhooks/{id}/regenerate", s.handleRegenerateHookWebhook)
	protected.HandleFunc("GET /api/v1/hook-webhooks/{id}/runs", s.handleListHookWebhookRuns)
	protected.HandleFunc("GET /api/v1/hook-runs", s.handleListHookRuns)
	protected.HandleFunc("GET /api/v1/system/caddy/certificates", s.handleCaddyCertificates)
	protected.HandleFunc("GET /api/v1/openapi.json", s.handleOpenAPI)
	protected.HandleFunc("POST /api/v1/system/backup/export", s.handleExportBackup)
	protected.HandleFunc("GET /api/v1/system/caddy/config", s.handleCaddyConfig)
	protected.HandleFunc("POST /api/v1/system/caddy/push", s.handleCaddyPush)
	protected.HandleFunc("POST /api/v1/system/caddy/start", s.handleCaddyStart)
	protected.HandleFunc("POST /api/v1/system/caddy/stop", s.handleCaddyStop)
	protected.HandleFunc("PUT /api/v1/system/panel-host", s.handlePanelHost)
	root.Handle("/api/v1/", s.requireAuth(protected))
	docs := s.requireAuth(s.requireAdminRole(swaggerUIHandler()))
	root.Handle("/api/docs", docs)
	root.Handle("/api/docs/", docs)
	root.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
	})
	if s.Web != nil {
		root.Handle("/", s.Web)
	} else {
		root.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	}
	return s.requestID(s.recoverer(s.securityHeaders(s.requestLog(root))))
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.allowRequest(r) {
			writeError(w, http.StatusTooManyRequests, "rate_limited", "request rate limit exceeded")
			return
		}
		user, err := s.Auth.Authenticate(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "login required")
			return
		}
		if err := s.Auth.CheckCSRF(r, user); err != nil {
			writeError(w, http.StatusForbidden, "csrf", "invalid csrf token")
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, user)))
			return
		}
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), userKey, user)))
		result := "success"
		if sw.status >= 400 {
			result = "failure"
		}
		s.audit(r, user.Username, user.ViaToken, r.Method+" "+r.URL.Path, r.URL.Path, result, map[string]any{"status": sw.status})
	})
}

func (s *Server) audit(r *http.Request, actor string, viaToken bool, action, target, result string, details map[string]any) {
	b, _ := json.Marshal(details)
	_ = s.Store.AddAudit(r.Context(), actor, viaToken, action, target, result, apiClientIP(r), requestIDFrom(r.Context()), string(b))
}

func apiClientIP(r *http.Request) string {
	if x := r.Header.Get("X-Forwarded-For"); x != "" {
		return strings.TrimSpace(strings.Split(x, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func (s *Server) allowRequest(r *http.Request) bool {
	key := r.RemoteAddr
	if x := r.Header.Get("X-Forwarded-For"); x != "" {
		key = strings.TrimSpace(strings.Split(x, ",")[0])
	}
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	if s.rates == nil {
		s.rates = map[string]*rateBucket{}
	}
	now := time.Now()
	b := s.rates[key]
	if b == nil {
		b = &rateBucket{tokens: 60, last: now}
		s.rates[key] = b
	}
	b.tokens += now.Sub(b.last).Seconds()
	if b.tokens > 60 {
		b.tokens = 60
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func userFrom(r *http.Request) *auth.User {
	u, _ := r.Context().Value(userKey).(*auth.User)
	return u
}

func (s *Server) allowedStack(u *auth.User, name string) bool {
	if u == nil {
		return false
	}
	if u.Role == "admin" || len(u.StackScope) == 0 {
		return true
	}
	for _, v := range u.StackScope {
		if v == name {
			return true
		}
	}
	return false
}

func (s *Server) requireStackAccess(w http.ResponseWriter, r *http.Request, id int64) (*store.Stack, bool) {
	st, err := s.Store.GetStack(r.Context(), id)
	if err != nil {
		writeStackError(w, err)
		return nil, false
	}
	if !s.allowedStack(userFrom(r), st.Name) {
		writeError(w, http.StatusForbidden, "forbidden", "token is not scoped to this stack")
		return nil, false
	}
	return st, true
}

func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	u := userFrom(r)
	if u == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "login required")
		return nil, false
	}
	if u.Role != "admin" {
		writeError(w, http.StatusForbidden, "forbidden", "admin role required")
		return nil, false
	}
	return u, true
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeRawJSON(w, http.StatusOK, map[string]any{"status": "ok", "time": time.Now().UTC()})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Store.Ping(); err != nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", err.Error())
		return
	}
	caddyStatus := "unknown"
	if err := s.Caddy.Status(ctx); err == nil {
		caddyStatus = "online"
	} else {
		caddyStatus = "offline"
	}
	writeRawJSON(w, http.StatusOK, map[string]any{"status": "ready", "database": "ok", "caddy": caddyStatus})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	user, err := s.Auth.LoginWithTOTP(w, r, strings.TrimSpace(in.Username), in.Password, in.TOTPCode)
	if err != nil {
		s.audit(r, strings.TrimSpace(in.Username), false, "login", "auth", "failure", map[string]any{"code": "invalid_credentials"})
		switch {
		case errors.Is(err, auth.ErrRateLimited):
			writeError(w, http.StatusTooManyRequests, "rate_limited", "too many login attempts, try again later")
		case errors.Is(err, auth.ErrTOTPRequired):
			writeJSON(w, http.StatusOK, map[string]any{"totp_required": true})
		case errors.Is(err, auth.ErrInvalidTOTP):
			writeError(w, http.StatusUnauthorized, "invalid_totp", "invalid TOTP code")
		default:
			writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		}
		return
	}
	s.audit(r, user.Username, user.ViaToken, "login", "auth", "success", nil)
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "csrf_token": user.CSRF})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "csrf_token": u.CSRF})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.Auth.Logout(w, r, userFrom(r))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if err := s.Auth.ChangePassword(r, userFrom(r), in.OldPassword, in.NewPassword); err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeError(w, http.StatusBadRequest, "invalid_old_password", "old password is incorrect")
			return
		}
		writeError(w, http.StatusBadRequest, "password_change_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTOTPStatus(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	admin, err := s.Store.GetAdminByID(r.Context(), u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "totp_status_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": admin.TOTPEnabled})
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var in struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	secret, uri, err := s.Auth.BeginTOTP(r.Context(), u.ID, in.Password)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeError(w, http.StatusBadRequest, "invalid_password", "password is incorrect")
			return
		}
		writeError(w, http.StatusBadRequest, "totp_setup_failed", err.Error())
		return
	}
	png, err := qrcode.Encode(uri, qrcode.Medium, 240)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "totp_qr_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secret": secret, "otpauth_uri": uri, "qr_png_base64": base64.StdEncoding.EncodeToString(png)})
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var in struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if err := s.Auth.EnableTOTP(r.Context(), u.ID, u.SessionID, strings.TrimSpace(in.Code)); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_totp", "invalid TOTP code")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var in struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if err := s.Auth.DisableTOTP(r.Context(), u.ID, in.Password, strings.TrimSpace(in.Code)); err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeError(w, http.StatusBadRequest, "invalid_password", "password is incorrect")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_totp", "invalid TOTP code")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	counts, err := s.Store.DashboardCounts(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "dashboard_failed", err.Error())
		return
	}
	caddyStatus := "offline"
	caddyCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.Caddy.Status(caddyCtx); err == nil {
		caddyStatus = "online"
	}
	certs, _ := s.Store.ListCertificates(ctx)
	sites, _ := s.Store.ListSites(ctx)
	stacks, _ := s.Store.ListStacks(ctx)
	recent, _ := s.Store.ListDeployments(ctx, 0, 5)
	stackNames := map[int64]string{}
	for _, st := range stacks {
		stackNames[st.ID] = st.Name
	}
	type deploymentView struct {
		store.Deployment
		StackName string `json:"stack_name"`
	}
	recentView := make([]deploymentView, 0, len(recent))
	for _, d := range recent {
		recentView = append(recentView, deploymentView{Deployment: d, StackName: stackNames[d.StackID]})
	}
	attention := []map[string]any{}
	for _, c := range certs {
		days := int(math.Ceil(time.Until(c.NotAfter).Hours() / 24))
		if c.NotAfter.Before(time.Now()) {
			attention = append(attention, map[string]any{
				"type": "certificate", "severity": "critical", "title": "证书已过期",
				"detail": fmt.Sprintf("%s 已过期", c.Name), "target": "/system/certificates",
			})
			continue
		}
		if days <= 30 {
			severity := "warning"
			if days <= 7 {
				severity = "critical"
			}
			attention = append(attention, map[string]any{
				"type": "certificate", "severity": severity, "title": "证书临期",
				"detail": fmt.Sprintf("%s 将在 %d 天后到期", c.Name, days), "target": "/system/certificates",
			})
		}
	}
	for _, st := range stacks {
		if st.Status == "degraded" || st.Status == "failed" {
			attention = append(attention, map[string]any{
				"type": "stack", "severity": "critical", "title": "Stack 异常",
				"detail": st.Name + " 状态为 " + st.Status, "target": "/stacks/" + st.Name,
			})
		}
	}
	if caddyStatus != "online" {
		attention = append(attention, map[string]any{
			"type": "caddy", "severity": "warning", "title": "Caddy 不可达",
			"detail": "无法连接 Caddy Admin socket，站点配置暂未生效", "target": "/system/settings",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"counts":             counts,
		"sites":              sites,
		"caddy":              map[string]any{"status": caddyStatus, "panel_host": s.Config.Caddy.PanelHost},
		"engine_available":   s.Stacks.Engine != nil,
		"queue":              0,
		"attention":          attention,
		"recent_deployments": recentView,
		"certificates": map[string]any{
			"total": counts.Certificates, "expiring": counts.CertsExpiring, "expired": counts.CertsExpired,
		},
		"generated_at": time.Now().UTC(),
	})
}

func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	caddyStatus := "offline"
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Caddy.Status(ctx); err == nil {
		caddyStatus = "online"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":               Version,
		"uptime_seconds":        int(time.Since(s.Start).Seconds()),
		"panel_host":            s.Caddy.PanelHost(),
		"panel_upstream":        s.Config.Caddy.PanelUpstream,
		"caddy_socket":          s.Config.Caddy.AdminSocket,
		"caddy_status":          caddyStatus,
		"engine_available":      s.Stacks.Engine != nil,
		"data_dir":              s.Config.Data.Dir,
		"db_path":               s.Config.Data.DBPath,
		"stacks_root":           s.Config.Stacks.Root,
		"certs_dir":             s.Config.Caddy.CertsDir,
		"host_root":             s.Config.HostRoot,
		"host_data_dir":         s.Config.HostDataDir,
		"host_stacks_root":      s.Config.HostStacksRoot,
		"host_caddy_root":       s.Config.HostCaddyRoot,
		"host_caddy_admin":      s.Config.HostCaddyAdmin,
		"host_caddy_certs":      s.Config.HostCaddyCerts,
		"global_concurrency":    s.Config.Deploy.GlobalConcurrency,
		"auto_rollback_default": s.Config.Deploy.AutoRollbackDefault,
	})
}

func (s *Server) handleStackLogs(w http.ResponseWriter, r *http.Request) {
	if s.Logs == nil {
		writeError(w, http.StatusNotImplemented, "logs_unavailable", "Docker log source is not available")
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	st, ok := s.requireStackAccess(w, r, id)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "stream_unsupported", "streaming not supported")
		return
	}
	tail := r.URL.Query().Get("tail")
	if tail == "" {
		tail = "200"
	}
	stream, err := s.Logs.Get(r.Context(), st.Name, tail)
	if err != nil {
		writeError(w, http.StatusNotImplemented, "logs_unavailable", err.Error())
		return
	}
	after := int64(0)
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		_, _ = fmt.Sscanf(v, "%d", &after)
	}
	history, ch, unsubscribe := stream.Subscribe(after)
	defer unsubscribe()
	defer s.Logs.Release(st.Name, stream)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	for _, line := range history {
		if err := logs.SSE(w, line); err != nil {
			return
		}
	}
	flusher.Flush()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = io.WriteString(w, ": ping\n\n")
			flusher.Flush()
		case line := <-ch:
			if err := logs.SSE(w, line); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) handleStackTerminal(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.Terminal == nil {
		writeError(w, http.StatusNotImplemented, "terminal_unavailable", "Docker terminal is not available")
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid stack id")
		return
	}
	st, ok := s.requireStackAccess(w, r, id)
	if !ok {
		return
	}
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		u, err := url.Parse(origin)
		return err == nil && u.Host == r.Host
	}}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	if err := s.Terminal.Attach(r.Context(), st.Name, r.PathValue("service"), ws); err != nil {
		_ = ws.WriteMessage(websocket.TextMessage, []byte("\r\n[terminal error] "+err.Error()+"\r\n"))
	}
}

func (s *Server) handleCaddyStart(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.CaddyCtl == nil {
		writeError(w, http.StatusNotImplemented, "docker_unavailable", "Docker is not available")
		return
	}
	if err := s.CaddyCtl.Start(r.Context()); err != nil {
		writeError(w, http.StatusBadGateway, "caddy_start_failed", err.Error())
		return
	}
	if err := s.Caddy.Push(r.Context()); err != nil {
		s.emitCaddyPushFailed(r.Context(), err)
		writeError(w, http.StatusBadGateway, "caddy_push_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "running"})
}

func (s *Server) handleCaddyStop(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if s.CaddyCtl == nil {
		writeError(w, http.StatusNotImplemented, "docker_unavailable", "Docker is not available")
		return
	}
	if err := s.CaddyCtl.Stop(r.Context()); err != nil {
		writeError(w, http.StatusBadGateway, "caddy_stop_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "stopped"})
}

func (s *Server) handleCaddyConfig(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	cfg, err := s.Caddy.Preview(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "caddy_config_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": json.RawMessage(cfg)})
}

func validPanelHost(host string) bool {
	if host == "" || len(host) > 253 || net.ParseIP(host) != nil {
		return false
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func (s *Server) handlePanelHost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var in struct {
		Host string `json:"host"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	host := strings.ToLower(strings.TrimSpace(in.Host))
	if host != "" && !validPanelHost(host) {
		writeError(w, http.StatusBadRequest, "invalid_panel_host", "invalid panel host")
		return
	}
	if host != "" {
		lookupCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		_, lookupErr := net.DefaultResolver.LookupHost(lookupCtx, host)
		cancel()
		if lookupErr != nil {
			writeError(w, http.StatusBadRequest, "panel_dns_failed", "panel host does not resolve")
			return
		}
		sites, _ := s.Store.ListSites(r.Context())
		for _, site := range sites {
			for _, domain := range site.Domains {
				if strings.EqualFold(domain.Domain, host) {
					writeError(w, http.StatusConflict, "panel_host_conflict", "panel host conflicts with a site domain")
					return
				}
			}
		}
	}
	old := s.Caddy.PanelHost()
	s.Caddy.SetPanelHost(host)
	if err := s.Store.SetSetting(r.Context(), "panel_host", host); err != nil {
		s.Caddy.SetPanelHost(old)
		writeError(w, http.StatusInternalServerError, "save_panel_host_failed", err.Error())
		return
	}
	if err := s.Caddy.Push(r.Context()); err != nil {
		s.Caddy.SetPanelHost(old)
		_ = s.Store.SetSetting(r.Context(), "panel_host", old)
		_ = s.Caddy.Push(r.Context())
		writeError(w, http.StatusBadGateway, "panel_push_failed", err.Error())
		return
	}
	s.Config.Caddy.PanelHost = host
	if s.Sites != nil {
		s.Sites.PanelHost = host
	}
	url := ""
	if host != "" {
		url = "https://" + host
	}
	writeJSON(w, http.StatusOK, map[string]any{"panel_host": host, "panel_url": url})
}

func (s *Server) handleCaddyPush(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	if err := s.Caddy.Push(r.Context()); err != nil {
		s.emitCaddyPushFailed(r.Context(), err)
		writeError(w, http.StatusBadGateway, "caddy_push_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) emitCaddyPushFailed(ctx context.Context, err error) {
	if s.Alerts == nil {
		return
	}
	_ = s.Alerts.Emit(ctx, alerts.Event{Type: alerts.EventCaddyPushFailed, DedupeKey: "global", Data: map[string]any{"error": err.Error()}})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	writeRawJSON(w, status, map[string]any{"data": v, "error": nil})
}

func writeRawJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeRawJSON(w, status, map[string]any{
		"data": nil,
		"error": map[string]any{
			"code": code, "message": message, "details": map[string]any{},
		},
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid JSON body")
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_json", "body must contain one JSON object")
		return errors.New("multiple json values")
	}
	return nil
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

type requestIDKey struct{}

func requestIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(requestIDKey{}).(string)
	return v
}

func validRequestID(v string) bool {
	if len(v) < 8 || len(v) > 64 {
		return false
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func newRequestID() string {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "req_fallback"
	}
	return "req_" + hex.EncodeToString(raw)
}

func (s *Server) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if !validRequestID(id) {
			id = newRequestID()
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

func (s *Server) requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			s.Logger.Info("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "duration_ms", time.Since(start).Milliseconds(), "request_id", requestIDFrom(r.Context()))
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	return h.Hijack()
}

func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.Logger.Error("panic", "error", rec, "path", r.URL.Path)
				writeError(w, http.StatusInternalServerError, "internal", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

var Version = "dev"

func parseExpiry(v string) *time.Time {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil
	}
	return &t
}

func checksum(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}
