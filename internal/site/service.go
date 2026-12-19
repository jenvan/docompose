package site

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"docompose/internal/alerts"
	"docompose/internal/caddy"
	"docompose/internal/compose"
	"docompose/internal/store"

	"golang.org/x/crypto/bcrypt"
)

var (
	ErrValidation = errors.New("validation")
	ErrConflict   = errors.New("conflict")
)

var nameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)

type Input struct {
	Name           string            `json:"name"`
	Kind           string            `json:"kind"`
	UpstreamType   string            `json:"upstream_type"`
	Upstream       string            `json:"upstream"`
	StackID        *int64            `json:"stack_id"`
	ServiceName    string            `json:"service_name"`
	ServicePort    int               `json:"service_port"`
	Options        store.SiteOptions `json:"options"`
	Enabled        bool              `json:"enabled"`
	Primary        string            `json:"primary_domain"`
	Aliases        []string          `json:"aliases"`
	BasicAuthUsers []BasicAuthInput  `json:"basic_auth_users"`
}

type BasicAuthInput struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type Service struct {
	Store      *store.Store
	Manager    *caddy.Manager
	Alerts     *alerts.Dispatcher
	PanelHost  string
	StacksRoot string
	Logger     *slog.Logger
}

func (s *Service) List(ctx context.Context) ([]store.Site, error) {
	return s.Store.ListSites(ctx)
}

func (s *Service) Get(ctx context.Context, id int64) (*store.Site, error) {
	return s.Store.GetSite(ctx, id)
}

func (s *Service) Create(ctx context.Context, in Input) (*store.Site, error) {
	in, err := s.validate(ctx, in, 0)
	if err != nil {
		return nil, err
	}
	if err := s.applyBasicAuth(ctx, 0, &in.Options, in.BasicAuthUsers); err != nil {
		return nil, err
	}
	optionsJSON, _ := json.Marshal(in.Options)
	site, err := s.Store.CreateSite(ctx, in.Name, in.Kind, in.UpstreamType, in.Upstream, in.StackID, in.ServiceName, in.ServicePort, string(optionsJSON), in.Enabled, in.Primary, in.Aliases)
	if err != nil {
		return nil, err
	}
	s.push(ctx)
	return site, nil
}

func (s *Service) Update(ctx context.Context, id int64, in Input) (*store.Site, error) {
	if _, err := s.Store.GetSite(ctx, id); err != nil {
		return nil, err
	}
	in, err := s.validate(ctx, in, id)
	if err != nil {
		return nil, err
	}
	if err := s.applyBasicAuth(ctx, id, &in.Options, in.BasicAuthUsers); err != nil {
		return nil, err
	}
	optionsJSON, _ := json.Marshal(in.Options)
	site, err := s.Store.UpdateSite(ctx, id, in.Name, in.Kind, in.UpstreamType, in.Upstream, in.StackID, in.ServiceName, in.ServicePort, string(optionsJSON), in.Enabled, in.Primary, in.Aliases)
	if err != nil {
		return nil, err
	}
	s.push(ctx)
	return site, nil
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	if _, err := s.Store.GetSite(ctx, id); err != nil {
		return err
	}
	if err := s.Store.DeleteSite(ctx, id); err != nil {
		return err
	}
	s.push(ctx)
	return nil
}

func (s *Service) Reorder(ctx context.Context, ids []int64) error {
	if err := s.Store.ReorderSites(ctx, ids); err != nil {
		return err
	}
	s.push(ctx)
	return nil
}

func (s *Service) applyBasicAuth(ctx context.Context, id int64, opts *store.SiteOptions, users []BasicAuthInput) error {
	var existing []store.BasicAuthUser
	if id > 0 {
		if old, err := s.Store.GetSite(ctx, id); err == nil {
			existing = store.ParseSiteOptions(old.Options).BasicAuth
		}
	}
	if users == nil {
		opts.BasicAuth = existing
		return nil
	}
	old := map[string]string{}
	for _, u := range existing {
		old[u.Username] = u.PasswordHash
	}
	out := []store.BasicAuthUser{}
	for _, u := range users {
		name := strings.TrimSpace(u.Username)
		if name == "" {
			continue
		}
		hash := old[name]
		if u.Password != "" {
			b, err := bcrypt.GenerateFromPassword([]byte(u.Password), bcrypt.DefaultCost)
			if err != nil {
				return err
			}
			hash = string(b)
		}
		if hash == "" {
			continue
		}
		out = append(out, store.BasicAuthUser{Username: name, PasswordHash: hash})
	}
	opts.BasicAuth = out
	return nil
}

func (s *Service) push(ctx context.Context) {
	if s.Manager == nil {
		return
	}
	if err := s.Manager.Push(ctx); err != nil {
		if s.Logger != nil {
			s.Logger.Warn("caddy push after site change failed", "error", err)
		}
		if s.Alerts != nil {
			_ = s.Alerts.Emit(ctx, alerts.Event{Type: alerts.EventCaddyPushFailed, DedupeKey: "global", Data: map[string]any{"error": err.Error()}})
		}
	}
}

func (s *Service) validate(ctx context.Context, in Input, siteID int64) (Input, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Kind = strings.TrimSpace(in.Kind)
	if in.Kind == "" {
		in.Kind = "exact"
	}
	if in.Kind != "exact" && in.Kind != "wildcard" {
		return in, fmt.Errorf("%w: kind must be exact or wildcard", ErrValidation)
	}
	in.UpstreamType = strings.TrimSpace(in.UpstreamType)
	in.Upstream = strings.TrimSpace(in.Upstream)
	if !nameRe.MatchString(in.Name) {
		return in, fmt.Errorf("%w: invalid site name", ErrValidation)
	}
	if in.UpstreamType == "" {
		in.UpstreamType = "service"
	}
	if in.UpstreamType != "service" && in.UpstreamType != "host" {
		return in, fmt.Errorf("%w: upstream_type must be service or host", ErrValidation)
	}
	if in.Options.TLSMode == "" {
		in.Options = store.DefaultSiteOptions()
	}
	if in.Options.TLSMode != "auto" && in.Options.TLSMode != "internal" && in.Options.TLSMode != "off" {
		return in, fmt.Errorf("%w: tls_mode must be auto, internal or off", ErrValidation)
	}
	if in.Options.Compression == "" {
		in.Options.Compression = "none"
	}
	if in.Options.Compression != "none" && in.Options.Compression != "gzip" && in.Options.Compression != "zstd" {
		return in, fmt.Errorf("%w: compression must be none, gzip or zstd", ErrValidation)
	}
	for label, value := range map[string]string{"connect_timeout": in.Options.ConnectTimeout, "response_header_timeout": in.Options.ResponseHeaderTimeout} {
		if value == "" {
			continue
		}
		d, err := time.ParseDuration(value)
		if err != nil || d <= 0 || d > 168*time.Hour {
			return in, fmt.Errorf("%w: invalid %s", ErrValidation, label)
		}
	}
	if in.Options.MaxBodyBytes < 0 || in.Options.MaxBodyBytes > 1<<30 {
		return in, fmt.Errorf("%w: max_body_bytes out of range", ErrValidation)
	}
	if in.UpstreamType == "service" {
		if in.StackID == nil || *in.StackID <= 0 {
			// Legacy/API callers may still provide a raw service:port. The UI
			// always sends the structured fields; keep validation for that path.
			if in.ServiceName != "" || in.ServicePort != 0 {
				return in, fmt.Errorf("%w: stack_id is required for stack service", ErrValidation)
			}
			if !validUpstream(in.Upstream) {
				return in, fmt.Errorf("%w: upstream must be service:port without scheme/path", ErrValidation)
			}
		} else {
			if in.ServiceName == "" || in.ServicePort < 1 || in.ServicePort > 65535 {
				return in, fmt.Errorf("%w: service and port are required", ErrValidation)
			}
			st, err := s.Store.GetStack(ctx, *in.StackID)
			if err != nil {
				return in, fmt.Errorf("%w: stack not found", ErrValidation)
			}
			if err := s.validateServicePort(st.Path, in.ServiceName, in.ServicePort); err != nil {
				return in, err
			}
			in.Upstream = fmt.Sprintf("%s:%d", in.ServiceName, in.ServicePort)
		}
	} else {
		in.StackID = nil
		in.ServiceName = ""
		in.ServicePort = 0
		if !validUpstream(in.Upstream) {
			return in, fmt.Errorf("%w: upstream must be host:port without scheme/path", ErrValidation)
		}
	}
	primary := normalizeDomain(in.Primary)
	if in.Kind == "wildcard" {
		if primary == "" || !validWildcard(primary) {
			return in, fmt.Errorf("%w: wildcard primary_domain must be *.<root-domain>", ErrValidation)
		}
		root := strings.TrimPrefix(primary, "*.")
		if s.PanelHost != "" && root == strings.ToLower(s.PanelHost) {
			return in, fmt.Errorf("%w: wildcard root conflicts with panel host", ErrConflict)
		}
		aliases := []string{}
		for _, a := range in.Aliases {
			a = normalizeDomain(a)
			if a == "" {
				continue
			}
			if a != root {
				return in, fmt.Errorf("%w: wildcard site only supports its root domain %q as an optional alias", ErrValidation, root)
			}
			aliases = append(aliases, a)
		}
		if len(aliases) > 1 {
			return in, fmt.Errorf("%w: wildcard site cannot have aliases", ErrValidation)
		}
		if used, err := s.Store.DomainInUse(ctx, primary, siteID); err != nil {
			return in, err
		} else if used {
			return in, fmt.Errorf("%w: wildcard root already in use", ErrConflict)
		}
		for _, a := range aliases {
			if used, err := s.Store.DomainInUse(ctx, a, siteID); err != nil {
				return in, err
			} else if used {
				return in, fmt.Errorf("%w: wildcard root domain already in use", ErrConflict)
			}
		}
		in.Primary = primary
		in.Aliases = aliases
		return in, nil
	}
	if primary == "" || !validHost(primary) {
		return in, fmt.Errorf("%w: invalid primary_domain", ErrValidation)
	}
	if s.PanelHost != "" && primary == strings.ToLower(s.PanelHost) {
		return in, fmt.Errorf("%w: primary_domain conflicts with panel host", ErrConflict)
	}
	if used, err := s.Store.DomainInUse(ctx, primary, siteID); err != nil {
		return in, err
	} else if used {
		return in, fmt.Errorf("%w: domain already in use", ErrConflict)
	}
	seen := map[string]bool{primary: true}
	aliases := make([]string, 0, len(in.Aliases))
	for _, a := range in.Aliases {
		a = normalizeDomain(a)
		if a == "" {
			continue
		}
		if !validHost(a) {
			return in, fmt.Errorf("%w: invalid alias %q", ErrValidation, a)
		}
		if seen[a] {
			return in, fmt.Errorf("%w: duplicate alias %q", ErrValidation, a)
		}
		if s.PanelHost != "" && a == strings.ToLower(s.PanelHost) {
			return in, fmt.Errorf("%w: alias conflicts with panel host", ErrConflict)
		}
		if used, err := s.Store.DomainInUse(ctx, a, siteID); err != nil {
			return in, err
		} else if used {
			return in, fmt.Errorf("%w: domain already in use", ErrConflict)
		}
		seen[a] = true
		aliases = append(aliases, a)
	}
	in.Primary = primary
	in.Aliases = aliases
	return in, nil
}

func (s *Service) validateServicePort(stackPath, service string, port int) error {
	services, err := compose.Catalog(filepath.Join(stackPath, "compose.yaml"))
	if err != nil {
		return fmt.Errorf("%w: cannot read compose services: %v", ErrValidation, err)
	}
	var found *compose.ServiceInfo
	for i := range services {
		if services[i].Name == service {
			found = &services[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("%w: service %q not found in stack", ErrValidation, service)
	}
	if len(found.Ports) == 0 && len(found.Expose) == 0 {
		return nil
	}
	for _, p := range found.Ports {
		if p.Target == port {
			return nil
		}
	}
	for _, p := range found.Expose {
		if p == port {
			return nil
		}
	}
	return fmt.Errorf("%w: port %d is not declared by service %q", ErrValidation, port, service)
}

func validUpstream(v string) bool {
	if v == "" || strings.ContainsAny(v, " \t\r\n/") || strings.Contains(v, "://") {
		return false
	}
	host, port, err := net.SplitHostPort(v)
	if err != nil || host == "" || port == "" {
		return false
	}
	n, err := net.LookupPort("tcp", port)
	return err == nil && n > 0 && n <= 65535
}

func normalizeDomain(v string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(v), "."))
}

func validWildcard(pattern string) bool {
	if !strings.HasPrefix(pattern, "*.") || strings.Count(pattern, "*") != 1 {
		return false
	}
	root := strings.TrimPrefix(pattern, "*.")
	return validHost(root) && strings.Contains(root, ".")
}

func validHost(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	if strings.ContainsAny(host, "*/\\: ") || strings.Contains(host, "://") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
				return false
			}
		}
	}
	return true
}
