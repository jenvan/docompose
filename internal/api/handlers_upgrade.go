package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"docompose/internal/auth"
)

var upgradeVersionPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?$`)

const (
	latestUpgradeManifestURL = "https://github.com/jenvan/docompose/releases/latest/download/latest.json"
	latestUpgradeAPIURL      = "https://api.github.com/repos/jenvan/docompose/releases/latest"
	latestUpgradeImageBase   = "crpi-mvl2ekt92j8iofou.cn-shenzhen.personal.cr.aliyuncs.com/jenvan/docompose"
)

type latestUpgrade struct {
	Version    string `json:"version"`
	Image      string `json:"image"`
	ReleaseURL string `json:"release_url"`
}

func fetchLatestUpgrade(ctx context.Context) (*latestUpgrade, error) {
	latest, err := fetchLatestManifest(ctx)
	if err == nil {
		return latest, nil
	}
	return fetchLatestReleaseAPI(ctx)
}

func fetchLatestManifest(ctx context.Context) (*latestUpgrade, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestUpgradeManifestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "docompose")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("latest release metadata returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	var latest latestUpgrade
	if err := json.Unmarshal(body, &latest); err != nil {
		return nil, err
	}
	if !upgradeVersionPattern.MatchString(latest.Version) {
		return nil, errors.New("latest release metadata contains an invalid version")
	}
	return &latest, nil
}

func fetchLatestReleaseAPI(ctx context.Context) (*latestUpgrade, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestUpgradeAPIURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "docompose")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("latest release API returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	var release struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return nil, err
	}
	if !upgradeVersionPattern.MatchString(release.TagName) {
		return nil, errors.New("latest release API returned an invalid version")
	}
	return &latestUpgrade{Version: release.TagName, Image: latestUpgradeImageBase + ":" + release.TagName, ReleaseURL: release.HTMLURL}, nil
}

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
	response := map[string]any{
		"current_version":   Version,
		"pending":           requested != "",
		"requested_version": requested,
	}
	if latest, err := fetchLatestUpgrade(r.Context()); err == nil {
		response["latest_version"] = latest.Version
		response["latest_image"] = latest.Image
		response["latest_release_url"] = latest.ReleaseURL
	} else {
		response["latest_error"] = "暂时无法读取 GitHub Releases 最新版本"
	}
	writeJSON(w, http.StatusOK, response)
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
