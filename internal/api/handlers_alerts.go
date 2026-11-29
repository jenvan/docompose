package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"docompose/internal/alerts"
)

func (s *Server) handleGetAlerts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	cfg, err := s.Store.GetAlertWebhookConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "alerts_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url":                cfg.URL,
		"enabled":            cfg.Enabled,
		"timeout_ms":         cfg.TimeoutMS,
		"cooldown_seconds":   cfg.CooldownSeconds,
		"headers_configured": cfg.HeadersEnc != "",
		"hmac_configured":    cfg.HMACSecretEnc != "",
	})
}

func (s *Server) handleUpdateAlerts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var in struct {
		URL             *string            `json:"url"`
		Enabled         *bool              `json:"enabled"`
		Headers         *map[string]string `json:"headers"`
		HMACSecret      *string            `json:"hmac_secret"`
		TimeoutMS       *int               `json:"timeout_ms"`
		CooldownSeconds *int               `json:"cooldown_seconds"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	cfg, err := s.Store.GetAlertWebhookConfig(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "alerts_failed", err.Error())
		return
	}
	if in.URL != nil {
		cfg.URL = strings.TrimSpace(*in.URL)
	}
	if cfg.URL != "" {
		u, err := url.Parse(cfg.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			writeError(w, http.StatusBadRequest, "invalid_url", "webhook url must be http(s)")
			return
		}
	}
	if in.Enabled != nil {
		cfg.Enabled = *in.Enabled
	}
	if cfg.Enabled && cfg.URL == "" {
		writeError(w, http.StatusBadRequest, "validation", "url is required when enabled")
		return
	}
	if in.Headers != nil {
		raw, _ := json.Marshal(*in.Headers)
		cfg.HeadersEnc, err = alerts.EncryptString(s.Config.SecretKey, string(raw))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "encrypt_failed", err.Error())
			return
		}
	}
	if in.HMACSecret != nil {
		cfg.HMACSecretEnc, err = alerts.EncryptString(s.Config.SecretKey, *in.HMACSecret)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "encrypt_failed", err.Error())
			return
		}
	}
	if in.TimeoutMS != nil && *in.TimeoutMS > 0 {
		cfg.TimeoutMS = *in.TimeoutMS
	}
	if cfg.TimeoutMS <= 0 {
		cfg.TimeoutMS = 10000
	}
	if in.CooldownSeconds != nil && *in.CooldownSeconds >= 0 {
		cfg.CooldownSeconds = *in.CooldownSeconds
	}
	if cfg.CooldownSeconds < 0 {
		cfg.CooldownSeconds = 300
	}
	if err := s.Store.UpsertAlertWebhookConfig(r.Context(), *cfg); err != nil {
		writeError(w, http.StatusInternalServerError, "alerts_save_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleTestAlert(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	cfg, err := s.Store.GetAlertWebhookConfig(r.Context())
	if err != nil || cfg.URL == "" {
		writeError(w, http.StatusBadRequest, "not_configured", "webhook url is not configured")
		return
	}
	if err := s.Alerts.Test(r.Context()); err != nil {
		writeError(w, http.StatusBadGateway, "webhook_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}
