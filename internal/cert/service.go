package cert

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"docompose/internal/alerts"
	"docompose/internal/caddy"
	"docompose/internal/store"
)

var ErrInvalid = errors.New("invalid certificate")
var ErrDuplicate = errors.New("certificate conflict")

type Parsed struct {
	CertPEM     []byte
	KeyPEM      []byte
	Fingerprint string
	SANs        []string
	Issuer      string
	NotBefore   time.Time
	NotAfter    time.Time
}

type Service struct {
	Store        *store.Store
	CertsDir     string
	Manager      *caddy.Manager
	Alerts       *alerts.Dispatcher
	Logger       *slog.Logger
	RestartCaddy func(context.Context) error
	Notify       func(ctx context.Context, c store.Certificate, threshold, days int, covered int)
}

func Parse(certPEM, keyPEM []byte) (*Parsed, error) {
	if len(certPEM) == 0 || len(keyPEM) == 0 {
		return nil, fmt.Errorf("%w: cert and key are required", ErrInvalid)
	}
	if len(certPEM) > 1<<20 || len(keyPEM) > 1<<20 {
		return nil, fmt.Errorf("%w: file too large", ErrInvalid)
	}
	if block, _ := pem.Decode(keyPEM); block == nil {
		return nil, fmt.Errorf("%w: invalid private key PEM", ErrInvalid)
	} else if block.Type == "ENCRYPTED PRIVATE KEY" || block.Headers["Proc-Type"] != "" {
		return nil, fmt.Errorf("%w: encrypted private keys are not supported", ErrInvalid)
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("%w: cert/key mismatch: %v", ErrInvalid, err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("%w: parse leaf: %v", ErrInvalid, err)
	}
	if !leaf.NotAfter.After(time.Now()) {
		return nil, fmt.Errorf("%w: certificate already expired", ErrInvalid)
	}
	sans := make([]string, 0, len(leaf.DNSNames)+1)
	seen := map[string]bool{}
	for _, d := range leaf.DNSNames {
		d = strings.ToLower(strings.TrimSpace(d))
		if d != "" && !seen[d] {
			seen[d] = true
			sans = append(sans, d)
		}
	}
	if len(sans) == 0 && leaf.Subject.CommonName != "" {
		sans = append(sans, strings.ToLower(leaf.Subject.CommonName))
	}
	if len(sans) == 0 {
		return nil, fmt.Errorf("%w: certificate has no DNS SAN/CN", ErrInvalid)
	}
	sum := sha256.Sum256(leaf.Raw)
	return &Parsed{
		CertPEM:     certPEM,
		KeyPEM:      keyPEM,
		Fingerprint: hex.EncodeToString(sum[:]),
		SANs:        sans,
		Issuer:      leaf.Issuer.String(),
		NotBefore:   leaf.NotBefore,
		NotAfter:    leaf.NotAfter,
	}, nil
}

func (s *Service) Upload(ctx context.Context, name string, certPEM, keyPEM []byte, source string) (*store.Certificate, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalid)
	}
	parsed, err := Parse(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	if _, err := s.Store.GetCertificateByName(ctx, name); err == nil {
		return nil, fmt.Errorf("%w: name already exists", ErrDuplicate)
	}
	if _, err := s.Store.GetCertificateByFingerprint(ctx, parsed.Fingerprint); err == nil {
		return nil, fmt.Errorf("%w: certificate already exists", ErrDuplicate)
	}
	existing, err := s.Store.ListCertificates(ctx)
	if err != nil {
		return nil, err
	}
	if conflicts(parsed.SANs, existing) {
		return nil, fmt.Errorf("%w: exact domain already covered by another manual certificate", ErrDuplicate)
	}
	sansJSON, _ := json.Marshal(parsed.SANs)
	c, err := s.Store.CreateCertificate(ctx, name, parsed.Fingerprint, string(sansJSON), parsed.Issuer, parsed.NotBefore, parsed.NotAfter, source)
	if err != nil {
		return nil, err
	}
	if err := s.writeVersion(c.ID, c.CurrentVersion, parsed.CertPEM, parsed.KeyPEM); err != nil {
		_ = s.Store.DeleteCertificate(ctx, c.ID)
		return nil, err
	}
	if err := s.Manager.Push(ctx); err != nil {
		_ = s.Store.DeleteCertificate(ctx, c.ID)
		_ = s.removeVersion(c.ID, c.CurrentVersion)
		s.pushAlert(ctx, err)
		return nil, fmt.Errorf("caddy push: %w", err)
	}
	s.scheduleRestart()
	return c, nil
}

func (s *Service) Rotate(ctx context.Context, id int64, certPEM, keyPEM []byte, source string) (*store.Certificate, error) {
	old, err := s.Store.GetCertificate(ctx, id)
	if err != nil {
		return nil, err
	}
	parsed, err := Parse(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	existing, err := s.Store.ListCertificates(ctx)
	if err != nil {
		return nil, err
	}
	filtered := make([]store.Certificate, 0, len(existing))
	for _, c := range existing {
		if c.ID != id {
			filtered = append(filtered, c)
		}
	}
	if conflicts(parsed.SANs, filtered) {
		return nil, fmt.Errorf("%w: exact domain already covered by another manual certificate", ErrDuplicate)
	}
	sansJSON, _ := json.Marshal(parsed.SANs)
	version := old.CurrentVersion + 1
	if err := s.writeVersion(id, version, parsed.CertPEM, parsed.KeyPEM); err != nil {
		return nil, err
	}
	updated, err := s.Store.UpdateCertificate(ctx, id, old.Name, parsed.Fingerprint, string(sansJSON), parsed.Issuer, parsed.NotBefore, parsed.NotAfter, source, version)
	if err != nil {
		_ = s.removeVersion(id, version)
		return nil, err
	}
	if err := s.Manager.Push(ctx); err != nil {
		_, _ = s.Store.UpdateCertificate(ctx, id, old.Name, old.Fingerprint, old.SANs, old.Issuer, old.NotBefore, old.NotAfter, old.Source, old.CurrentVersion)
		_ = s.removeVersion(id, version)
		s.pushAlert(ctx, err)
		return nil, fmt.Errorf("caddy push: %w", err)
	}
	s.scheduleRestart()
	return updated, nil
}

func (s *Service) Rename(ctx context.Context, id int64, name string) (*store.Certificate, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalid)
	}
	old, err := s.Store.GetCertificate(ctx, id)
	if err != nil {
		return nil, err
	}
	if old.Name == name {
		return old, nil
	}
	if existing, err := s.Store.GetCertificateByName(ctx, name); err == nil && existing.ID != id {
		return nil, fmt.Errorf("%w: name already exists", ErrDuplicate)
	}
	if err := s.Store.RenameCertificate(ctx, id, name); err != nil {
		return nil, err
	}
	return s.Store.GetCertificate(ctx, id)
}

func (s *Service) CertPEM(ctx context.Context, id int64) (*store.Certificate, []byte, error) {
	c, err := s.Store.GetCertificate(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	path := filepath.Join(s.CertsDir, fmt.Sprintf("%d", c.ID), fmt.Sprintf("%d", c.CurrentVersion), "cert.pem")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return c, data, nil
}

func (s *Service) KeyPair(ctx context.Context, id int64) (*store.Certificate, []byte, []byte, error) {
	c, err := s.Store.GetCertificate(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	base := filepath.Join(s.CertsDir, fmt.Sprintf("%d", c.ID), fmt.Sprintf("%d", c.CurrentVersion))
	certPEM, err := os.ReadFile(filepath.Join(base, "cert.pem"))
	if err != nil {
		return nil, nil, nil, err
	}
	keyPEM, err := os.ReadFile(filepath.Join(base, "key.pem"))
	if err != nil {
		return nil, nil, nil, err
	}
	return c, certPEM, keyPEM, nil
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	c, err := s.Store.GetCertificate(ctx, id)
	if err != nil {
		return err
	}
	if err := s.Manager.PushExcluding(ctx, id); err != nil {
		s.pushAlert(ctx, err)
		return fmt.Errorf("caddy push: %w", err)
	}
	if err := s.Store.DeleteCertificate(ctx, id); err != nil {
		return err
	}
	_ = os.RemoveAll(filepath.Join(s.CertsDir, fmt.Sprintf("%d", c.ID)))
	s.scheduleRestart()
	return nil
}

func (s *Service) scheduleRestart() {
	if s.RestartCaddy == nil {
		if s.Logger != nil {
			s.Logger.Warn("caddy restart skipped: controller unavailable")
		}
		return
	}
	go func() {
		time.Sleep(750 * time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.RestartCaddy(ctx); err != nil {
			if s.Logger != nil {
				s.Logger.Warn("caddy restart failed after certificate change", "error", err)
			}
			return
		}
		if s.Logger != nil {
			s.Logger.Info("caddy restarted after certificate change")
		}
	}()
}

func (s *Service) pushAlert(ctx context.Context, err error) {
	if s.Alerts != nil {
		_ = s.Alerts.Emit(ctx, alerts.Event{Type: alerts.EventCaddyPushFailed, DedupeKey: "global", Data: map[string]any{"error": err.Error()}})
	}
}

func (s *Service) writeVersion(id int64, version int, certPEM, keyPEM []byte) error {
	dir := filepath.Join(s.CertsDir, fmt.Sprintf("%d", id), fmt.Sprintf("%d", version))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), certPEM, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "key.pem"), keyPEM, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	return nil
}

func (s *Service) removeVersion(id int64, version int) error {
	return os.RemoveAll(filepath.Join(s.CertsDir, fmt.Sprintf("%d", id), fmt.Sprintf("%d", version)))
}

func conflicts(sans []string, existing []store.Certificate) bool {
	for _, c := range existing {
		var have []string
		_ = json.Unmarshal([]byte(c.SANs), &have)
		for _, a := range sans {
			if strings.HasPrefix(a, "*.") {
				continue
			}
			for _, b := range have {
				if a == b {
					return true
				}
			}
		}
	}
	return false
}

func CoveredSites(c store.Certificate, sites []store.Site) int {
	var sans []string
	_ = json.Unmarshal([]byte(c.SANs), &sans)
	count := 0
	for _, s := range sites {
		for _, d := range s.Domains {
			if covered(d.Domain, sans) {
				count++
				break
			}
		}
	}
	return count
}

func covered(domain string, sans []string) bool {
	domain = strings.ToLower(domain)
	for _, san := range sans {
		san = strings.ToLower(san)
		if san == domain {
			return true
		}
		if strings.HasPrefix(san, "*.") {
			suffix := san[1:]
			if strings.HasSuffix(domain, suffix) && strings.Count(domain, ".") == strings.Count(suffix, ".") {
				return true
			}
		}
	}
	return false
}

func (s *Service) ExpiryLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Hour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	s.scanExpiry(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.scanExpiry(ctx)
		}
	}
}

func (s *Service) scanExpiry(ctx context.Context) {
	certs, err := s.Store.ListCertificatesForExpiry(ctx)
	if err != nil {
		return
	}
	sites, _ := s.Store.ListSites(ctx)
	nowS := time.Now()
	for _, c := range certs {
		days := 0
		if c.NotAfter.After(nowS) {
			days = int(math.Ceil(c.NotAfter.Sub(nowS).Hours() / 24))
		}
		threshold, ok := expiryThreshold(days)
		if !ok {
			continue
		}
		if c.LastNotifiedThreshold != nil && *c.LastNotifiedThreshold <= threshold {
			continue
		}
		if s.Notify != nil {
			s.Notify(ctx, c, threshold, days, CoveredSites(c, sites))
		}
		_ = s.Store.MarkCertificateNotified(ctx, c.ID, threshold)
	}
}

func expiryThreshold(days int) (int, bool) {
	if days <= 0 {
		return 0, true
	}
	for _, t := range []int{1, 7, 30} {
		if days <= t {
			return t, true
		}
	}
	return 0, false
}
