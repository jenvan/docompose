package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"docompose/internal/auth"
)

var upgradeVersionPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?$`)

func (s *Server) upgradeRequestPath() string {
	return filepath.Join(s.Config.Data.Dir, ".upgrade-request")
}

func (s *Server) handleGetUpgrade(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	requested := ""
	if raw, err := os.ReadFile(s.upgradeRequestPath()); err == nil {
		requested = strings.TrimSpace(string(raw))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"current_version":   Version,
		"pending":           requested != "",
		"requested_version": requested,
	})
}

func (s *Server) handleRequestUpgrade(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		Version  string `json:"version"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	version := strings.TrimSpace(in.Version)
	if !upgradeVersionPattern.MatchString(version) {
		writeError(w, http.StatusBadRequest, "invalid_version", "version must look like v0.2.56")
		return
	}
	if err := s.Auth.VerifySensitiveAction(r.Context(), u.ID, in.Password, strings.TrimSpace(in.TOTPCode)); err != nil {
		switch {
		case errors.Is(err, auth.ErrTOTPRequired):
			writeError(w, http.StatusForbidden, "totp_required", "TOTP must be enabled before requesting an upgrade")
		case errors.Is(err, auth.ErrInvalidTOTP):
			writeError(w, http.StatusForbidden, "invalid_totp", "invalid TOTP code")
		default:
			writeError(w, http.StatusForbidden, "invalid_password", "password is incorrect")
		}
		return
	}
	path := s.upgradeRequestPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		writeError(w, http.StatusInternalServerError, "upgrade_request_failed", err.Error())
		return
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			writeError(w, http.StatusConflict, "upgrade_pending", "an upgrade request is already pending")
			return
		}
		writeError(w, http.StatusInternalServerError, "upgrade_request_failed", err.Error())
		return
	}
	_, writeErr := fmt.Fprintf(file, "%s\n", version)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(path)
		writeError(w, http.StatusInternalServerError, "upgrade_request_failed", "failed to write upgrade request")
		return
	}
	s.audit(r, u.Username, u.ViaToken, "upgrade.request", "system", "success", map[string]any{"version": version})
	writeJSON(w, http.StatusAccepted, map[string]any{"version": version, "pending": true})
}
