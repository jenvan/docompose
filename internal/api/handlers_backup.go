package api

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"docompose/internal/auth"

	"filippo.io/age"
)

func (s *Server) handleExportBackup(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		Password   string `json:"password"`
		TOTPCode   string `json:"totp_code"`
		Passphrase string `json:"passphrase"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if len(in.Passphrase) < 12 {
		writeError(w, http.StatusBadRequest, "weak_passphrase", "backup passphrase must be at least 12 characters")
		return
	}
	if err := s.Auth.VerifySensitiveAction(r.Context(), u.ID, in.Password, strings.TrimSpace(in.TOTPCode)); err != nil {
		switch {
		case errors.Is(err, auth.ErrTOTPRequired):
			writeError(w, http.StatusForbidden, "totp_required", "TOTP must be enabled for backup export")
		case errors.Is(err, auth.ErrInvalidTOTP):
			writeError(w, http.StatusForbidden, "invalid_totp", "invalid TOTP code")
		default:
			writeError(w, http.StatusForbidden, "invalid_password", "password is incorrect")
		}
		return
	}

	dbBackup, err := os.CreateTemp("", "docompose-backup-*.db")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "backup_failed", err.Error())
		return
	}
	dbPath := dbBackup.Name()
	_ = dbBackup.Close()
	_ = os.Remove(dbPath)
	defer os.Remove(dbPath)
	if err := s.Store.Backup(dbPath); err != nil {
		writeError(w, http.StatusInternalServerError, "backup_failed", err.Error())
		return
	}

	out, err := os.CreateTemp("", "docompose-backup-*.tar.gz.age")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "backup_failed", err.Error())
		return
	}
	outPath := out.Name()
	if err := writeEncryptedBackup(r.Context(), out, s, dbPath, in.Passphrase); err != nil {
		_ = out.Close()
		_ = os.Remove(outPath)
		writeError(w, http.StatusInternalServerError, "backup_failed", err.Error())
		return
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(outPath)
		writeError(w, http.StatusInternalServerError, "backup_failed", err.Error())
		return
	}
	defer os.Remove(outPath)
	f, err := os.Open(outPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "backup_failed", err.Error())
		return
	}
	defer f.Close()
	name := "docompose-backup-" + time.Now().UTC().Format("20060102-150405") + ".tar.gz.age"
	s.Logger.Warn("encrypted backup exported", "user", u.Username, "request_id", requestIDFrom(r.Context()))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, time.Now(), f)
}

func writeEncryptedBackup(ctx context.Context, dst io.Writer, s *Server, dbPath, passphrase string) error {
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return err
	}
	ageWriter, err := age.Encrypt(dst, recipient)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(ageWriter)
	tw := tar.NewWriter(gz)
	closeAll := func() error {
		if err := tw.Close(); err != nil {
			return err
		}
		if err := gz.Close(); err != nil {
			return err
		}
		return ageWriter.Close()
	}
	cfg := s.Config
	manifest := map[string]any{
		"format": "docompose-backup", "version": 1,
		"created_at": time.Now().UTC().Format(time.RFC3339),
	}
	mb, _ := json.MarshalIndent(manifest, "", "  ")
	if err := writeTarBytes(tw, "manifest.json", mb); err != nil {
		_ = closeAll()
		return err
	}
	if err := addTree(ctx, tw, "data", cfg.Data.Dir, func(path string) bool {
		base := filepath.Base(path)
		if base == "docompose.db" || base == "docompose.db-wal" || base == "docompose.db-shm" {
			return false
		}
		return true
	}); err != nil {
		_ = closeAll()
		return err
	}
	if err := addFile(tw, "data/docompose.db", dbPath); err != nil {
		_ = closeAll()
		return err
	}
	if err := addTree(ctx, tw, "stacks", cfg.Stacks.Root, nil); err != nil {
		_ = closeAll()
		return err
	}
	if err := addTree(ctx, tw, "caddy/certs", cfg.Caddy.CertsDir, nil); err != nil {
		_ = closeAll()
		return err
	}
	if err := addTree(ctx, tw, "caddy/data", cfg.Caddy.DataDir, nil); err != nil {
		_ = closeAll()
		return err
	}
	if err := addTree(ctx, tw, "caddy/config", cfg.Caddy.ConfigDir, nil); err != nil {
		_ = closeAll()
		return err
	}
	for _, name := range []string{"compose.yaml", ".env", "config.yaml"} {
		path := filepath.Join(cfg.WorkingDir, name)
		if _, err := os.Stat(path); err == nil {
			if err := addFile(tw, name, path); err != nil {
				_ = closeAll()
				return err
			}
		}
	}
	return closeAll()
}

func addTree(ctx context.Context, tw *tar.Writer, prefix, root string, include func(string) bool) error {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return nil
	}
	return filepath.Walk(root, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if fi.IsDir() {
			return nil
		}
		if include != nil && !include(path) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		return addFile(tw, filepath.ToSlash(filepath.Join(prefix, rel)), path)
	})
}

func addFile(tw *tar.Writer, name, path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	hdr := &tar.Header{Name: name, Mode: 0o600, Size: fi.Size(), ModTime: fi.ModTime()}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

func writeTarBytes(tw *tar.Writer, name string, data []byte) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data))}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}
