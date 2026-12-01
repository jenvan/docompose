package api

import (
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type caddyCertificate struct {
	Domains   []string  `json:"domains"`
	Issuer    string    `json:"issuer"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
	Status    string    `json:"status"`
	Path      string    `json:"path"`
}

func (s *Server) handleCaddyCertificates(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	roots := []string{
		filepath.Join(s.Config.Caddy.DataDir, "caddy", "certificates"),
		filepath.Join(s.Config.Caddy.DataDir, "certificates"),
	}
	out := []caddyCertificate{}
	for _, root := range roots {
		_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.IsDir() {
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(info.Name()), ".crt") && !strings.HasSuffix(strings.ToLower(info.Name()), ".pem") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			block, _ := pem.Decode(b)
			if block == nil {
				return nil
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil
			}
			status := "active"
			if cert.NotAfter.Before(time.Now()) {
				status = "expired"
			} else if cert.NotAfter.Before(time.Now().Add(30 * 24 * time.Hour)) {
				status = "expiring"
			}
			out = append(out, caddyCertificate{
				Domains: cert.DNSNames, Issuer: cert.Issuer.String(),
				NotBefore: cert.NotBefore, NotAfter: cert.NotAfter, Status: status, Path: path,
			})
			return nil
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"certificates": out})
}
