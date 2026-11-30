package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"docompose/internal/auth"
	"docompose/internal/cert"
	"docompose/internal/store"

	"github.com/yeka/zip"
)

type certView struct {
	store.Certificate
	SANs         []string `json:"sans"`
	CoveredSites int      `json:"covered_sites"`
	Status       string   `json:"status"`
}

func (s *Server) certView(c store.Certificate, sites []store.Site) certView {
	var sans []string
	_ = json.Unmarshal([]byte(c.SANs), &sans)
	if sans == nil {
		sans = []string{}
	}
	status := "active"
	now := time.Now()
	if !c.NotAfter.After(now) {
		status = "expired"
	} else if c.NotAfter.Sub(now) <= 30*24*time.Hour {
		status = "expiring"
	}
	return certView{Certificate: c, SANs: sans, CoveredSites: cert.CoveredSites(c, sites), Status: status}
}

func (s *Server) handleListCertificates(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	certs, err := s.Store.ListCertificates(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_certificates_failed", err.Error())
		return
	}
	sites, _ := s.Store.ListSites(r.Context())
	out := make([]certView, 0, len(certs))
	for _, c := range certs {
		out = append(out, s.certView(c, sites))
	}
	writeJSON(w, http.StatusOK, map[string]any{"certificates": out})
}

func (s *Server) handleGetCertificate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid certificate id")
		return
	}
	c, err := s.Store.GetCertificate(r.Context(), id)
	if err != nil {
		writeCertError(w, err)
		return
	}
	sites, _ := s.Store.ListSites(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"certificate": s.certView(*c, sites)})
}

func (s *Server) handleRenameCertificate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid certificate id")
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	c, err := s.Certs.Rename(r.Context(), id, in.Name)
	if err != nil {
		writeCertError(w, err)
		return
	}
	sites, _ := s.Store.ListSites(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"certificate": s.certView(*c, sites)})
}

func (s *Server) handleGetCertificatePEM(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid certificate id")
		return
	}
	c, data, err := s.Certs.CertPEM(r.Context(), id)
	if err != nil {
		writeCertError(w, err)
		return
	}
	name := strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(c.Name)
	if name == "" {
		name = fmt.Sprintf("certificate-%d", id)
	}
	disposition := "inline"
	if r.URL.Query().Get("download") == "1" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", disposition, name+".pem"))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func (s *Server) handleExportCertificatePrivate(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid certificate id")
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
	if len(in.Passphrase) < 8 {
		writeError(w, http.StatusBadRequest, "weak_passphrase", "zip passphrase must be at least 8 characters")
		return
	}
	if err := s.Auth.VerifySensitiveAction(r.Context(), u.ID, in.Password, strings.TrimSpace(in.TOTPCode)); err != nil {
		if errors.Is(err, auth.ErrTOTPRequired) {
			writeError(w, http.StatusForbidden, "totp_required", "TOTP must be enabled for private key export")
		} else if errors.Is(err, auth.ErrInvalidTOTP) {
			writeError(w, http.StatusForbidden, "invalid_totp", "invalid TOTP code")
		} else {
			writeError(w, http.StatusForbidden, "invalid_password", "password is incorrect")
		}
		return
	}
	c, certPEM, keyPEM, err := s.Certs.KeyPair(r.Context(), id)
	if err != nil {
		writeCertError(w, err)
		return
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, file := range []struct {
		name string
		data []byte
	}{{"cert.pem", certPEM}, {"key.pem", keyPEM}} {
		fw, err := zw.Encrypt(file.name, in.Passphrase, zip.AES256Encryption)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "zip_failed", err.Error())
			return
		}
		if _, err := fw.Write(file.data); err != nil {
			writeError(w, http.StatusInternalServerError, "zip_failed", err.Error())
			return
		}
	}
	if err := zw.Close(); err != nil {
		writeError(w, http.StatusInternalServerError, "zip_failed", err.Error())
		return
	}
	name := strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(c.Name)
	if name == "" {
		name = fmt.Sprintf("certificate-%d", id)
	}
	s.Logger.Warn("private certificate exported", "certificate_id", c.ID, "user", u.Username, "request_id", requestIDFrom(r.Context()))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name+"-private.zip"))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) handleUploadCertificate(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	name, certPEM, keyPEM, err := readCertUpload(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_upload", err.Error())
		return
	}
	source := "ui"
	if user.ViaToken {
		source = "api"
	}
	c, err := s.Certs.Upload(r.Context(), name, certPEM, keyPEM, source)
	if err != nil {
		writeCertError(w, err)
		return
	}
	sites, _ := s.Store.ListSites(r.Context())
	writeJSON(w, http.StatusCreated, map[string]any{"certificate": s.certView(*c, sites)})
}

func (s *Server) handleRotateCertificate(w http.ResponseWriter, r *http.Request) {
	user, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid certificate id")
		return
	}
	_, certPEM, keyPEM, err := readCertUpload(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_upload", err.Error())
		return
	}
	source := "ui"
	if user.ViaToken {
		source = "api"
	}
	c, err := s.Certs.Rotate(r.Context(), id, certPEM, keyPEM, source)
	if err != nil {
		writeCertError(w, err)
		return
	}
	sites, _ := s.Store.ListSites(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"certificate": s.certView(*c, sites)})
}

func (s *Server) handleDeleteCertificate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid certificate id")
		return
	}
	if err := s.Certs.Delete(r.Context(), id); err != nil {
		writeCertError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func readCertUpload(w http.ResponseWriter, r *http.Request) (string, []byte, []byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 6<<20)
	if err := r.ParseMultipartForm(6 << 20); err != nil {
		return "", nil, nil, errors.New("multipart form required")
	}
	name := r.FormValue("name")
	certPEM, err := readFormFile(r, "cert", "certificate")
	if err != nil {
		return "", nil, nil, err
	}
	keyPEM, err := readFormFile(r, "key", "private_key")
	if err != nil {
		return "", nil, nil, err
	}
	return name, certPEM, keyPEM, nil
}

func readFormFile(r *http.Request, names ...string) ([]byte, error) {
	for _, name := range names {
		f, _, err := r.FormFile(name)
		if err != nil {
			continue
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
		if err != nil {
			return nil, err
		}
		if len(data) > 1<<20 {
			return nil, errors.New("file exceeds 1 MiB")
		}
		return data, nil
	}
	return nil, errors.New("missing cert/key file")
}

func writeCertError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "certificate_not_found", "certificate not found")
	case errors.Is(err, cert.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_certificate", err.Error())
	case errors.Is(err, cert.ErrDuplicate), errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "certificate_conflict", err.Error())
	default:
		writeError(w, http.StatusBadGateway, "certificate_failed", err.Error())
	}
}
