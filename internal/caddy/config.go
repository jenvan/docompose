package caddy

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"docompose/internal/store"
)

type CertPath struct {
	Cert string
	Key  string
}

type Builder struct {
	AdminSocket   string
	PanelHost     string
	PanelUpstream string
	CertsDir      string
}

func (b Builder) Build(sites []store.Site, certs []store.Certificate, certPaths map[int64]CertPath) ([]byte, error) {
	adminListen := b.AdminSocket
	if strings.HasPrefix(adminListen, "/") {
		adminListen = "unix/" + adminListen
	}

	httpRoutes := []any{}
	httpsRoutes := []any{}
	internalHosts := []string{}

	if b.PanelHost != "" {
		hosts := []string{strings.ToLower(b.PanelHost)}
		httpRoutes = append(httpRoutes, redirectRoute(hosts, "https"))
		httpsRoutes = append(httpsRoutes, proxyRoute(hosts, []string{b.PanelUpstream}, nil, nil, store.DefaultSiteOptions(), false))
	}
	exactSites := []store.Site{}
	wildcardSites := []store.Site{}
	for _, site := range sites {
		if !site.Enabled {
			continue
		}
		if site.Kind == "wildcard" {
			wildcardSites = append(wildcardSites, site)
		} else {
			exactSites = append(exactSites, site)
		}
	}
	sort.Slice(wildcardSites, func(i, j int) bool {
		return wildcardWeight(wildcardSites[i]) > wildcardWeight(wildcardSites[j])
	})
	for _, site := range append(exactSites, wildcardSites...) {
		opts := store.ParseSiteOptions(site.Options)
		hosts := make([]string, 0, len(site.Domains))
		for _, d := range site.Domains {
			hosts = append(hosts, strings.ToLower(d.Domain))
		}
		if len(hosts) == 0 {
			continue
		}
		upstreams := []string{site.Upstream}
		upstreams = append(upstreams, opts.Upstreams...)
		if site.UpstreamType == "host" {
			for i := range upstreams {
				upstreams[i] = hostUpstream(upstreams[i])
			}
		}
		allow, deny := opts.IPAllow, opts.IPDeny
		if len(allow) > 0 {
			// allow-list: proxy only allowed ranges, then deny the rest of this host.
			routes := []any{}
			if len(deny) > 0 {
				routes = append(routes, denyRoute(hosts, deny))
			}
			routes = append(routes, proxyRoute(hosts, upstreams, allow, nil, opts, false))
			routes = append(routes, denyRoute(hosts, nil))
			if opts.TLSMode == "off" {
				httpRoutes = append(httpRoutes, routes...)
			} else if opts.HTTPRedirect {
				httpRoutes = append(httpRoutes, redirectRoute(hosts, "https"))
				httpsRoutes = append(httpsRoutes, routes...)
			} else {
				httpRoutes = append(httpRoutes, routes...)
				httpsRoutes = append(httpsRoutes, routes...)
			}
		} else {
			routes := []any{}
			if len(deny) > 0 {
				routes = append(routes, denyRoute(hosts, deny))
			}
			routes = append(routes, proxyRoute(hosts, upstreams, nil, nil, opts, false))
			if opts.TLSMode == "off" {
				httpRoutes = append(httpRoutes, routes...)
			} else if opts.HTTPRedirect {
				httpRoutes = append(httpRoutes, redirectRoute(hosts, "https"))
				httpsRoutes = append(httpsRoutes, routes...)
			} else {
				httpRoutes = append(httpRoutes, routes...)
				httpsRoutes = append(httpsRoutes, routes...)
			}
		}
		if opts.WWWRedirect && site.Kind != "wildcard" {
			if www := wwwHost(hosts); www != "" {
				scheme := "https"
				if opts.TLSMode == "off" {
					scheme = "http"
				}
				httpRoutes = append(httpRoutes, redirectRoute([]string{www}, scheme))
				if opts.TLSMode != "off" {
					httpsRoutes = append(httpsRoutes, redirectRoute([]string{www}, "https"))
				}
			}
		}
		if opts.TLSMode == "internal" {
			internalHosts = append(internalHosts, hosts...)
		}
	}
	httpRoutes = append(httpRoutes, notFoundRoute())
	httpsRoutes = append(httpsRoutes, notFoundRoute())

	apps := map[string]any{
		"http": map[string]any{
			"servers": map[string]any{
				"http": map[string]any{
					"listen": []string{":80"},
					"routes": httpRoutes,
				},
				"https": map[string]any{
					"listen": []string{":443"},
					"routes": httpsRoutes,
				},
			},
		},
	}
	tlsApp := map[string]any{}
	if len(certPaths) > 0 {
		files := make([]any, 0, len(certPaths))
		for _, c := range certs {
			p, ok := certPaths[c.ID]
			if !ok || p.Cert == "" || p.Key == "" {
				continue
			}
			files = append(files, map[string]any{"certificate": p.Cert, "key": p.Key})
		}
		if len(files) > 0 {
			tlsApp["certificates"] = map[string]any{"load_files": files}
		}
	}
	if len(internalHosts) > 0 {
		tlsApp["automation"] = map[string]any{
			"policies": []any{map[string]any{
				"subjects": uniqueStrings(internalHosts),
				"issuers":  []any{map[string]any{"module": "internal"}},
			}},
		}
	}
	if len(tlsApp) > 0 {
		apps["tls"] = tlsApp
	}
	cfg := map[string]any{
		"admin": map[string]any{"listen": adminListen},
		"apps":  apps,
	}
	return json.MarshalIndent(cfg, "", "  ")
}

func (b Builder) CertificatePath(c store.Certificate) CertPath {
	base := filepath.Join(b.CertsDir, fmt.Sprintf("%d", c.ID), fmt.Sprintf("%d", c.CurrentVersion))
	return CertPath{Cert: filepath.Join(base, "cert.pem"), Key: filepath.Join(base, "key.pem")}
}

func proxyRoute(hosts []string, upstreams, allow, deny []string, opts store.SiteOptions, flush bool) map[string]any {
	handlers := []any{}
	if len(opts.BasicAuth) > 0 {
		accounts := map[string]any{}
		for _, u := range opts.BasicAuth {
			if u.Username != "" && u.PasswordHash != "" {
				accounts[u.Username] = u.PasswordHash
			}
		}
		if len(accounts) > 0 {
			handlers = append(handlers, map[string]any{"handler": "authentication", "providers": map[string]any{"http_basic": map[string]any{"accounts": accounts}}})
		}
	}
	if opts.ForwardAuth != "" {
		handlers = append(handlers, map[string]any{"handler": "forward_auth", "uri": opts.ForwardAuth, "copy_headers": []any{"Remote-User", "Remote-Groups", "Remote-Email"}})
	}
	if len(opts.RequestHeaders) > 0 {
		set := map[string][]string{}
		for k, v := range opts.RequestHeaders {
			set[k] = []string{v}
		}
		handlers = append(handlers, map[string]any{"handler": "headers", "request": map[string]any{"set": set}})
	}
	if opts.MaxBodyBytes > 0 {
		handlers = append(handlers, map[string]any{"handler": "request_body", "max_size": opts.MaxBodyBytes})
	}
	if opts.Compression == "gzip" || opts.Compression == "zstd" {
		handlers = append(handlers, map[string]any{"handler": "encode", "encodings": map[string]any{opts.Compression: map[string]any{}}})
	}
	if opts.SecurityHeaders || opts.HSTS {
		set := map[string][]string{}
		if opts.SecurityHeaders {
			set["X-Content-Type-Options"] = []string{"nosniff"}
			set["X-Frame-Options"] = []string{"SAMEORIGIN"}
			set["Referrer-Policy"] = []string{"strict-origin-when-cross-origin"}
		}
		if opts.HSTS && opts.TLSMode != "off" {
			set["Strict-Transport-Security"] = []string{"max-age=31536000"}
		}
		if len(set) > 0 {
			handlers = append(handlers, map[string]any{"handler": "headers", "response": map[string]any{"set": set}})
		}
	}
	if len(opts.ResponseHeaders) > 0 {
		set := map[string][]string{}
		for k, v := range opts.ResponseHeaders {
			set[k] = []string{v}
		}
		handlers = append(handlers, map[string]any{"handler": "headers", "response": map[string]any{"set": set}})
	}
	ups := make([]any, 0, len(upstreams))
	for _, u := range upstreams {
		if u != "" {
			ups = append(ups, map[string]any{"dial": u})
		}
	}
	handler := map[string]any{
		"handler":   "reverse_proxy",
		"upstreams": ups,
	}
	if opts.LoadBalance != "" && opts.LoadBalance != "round_robin" {
		handler["load_balancing"] = map[string]any{"selection_policy": map[string]any{"policy": opts.LoadBalance}}
	}
	if opts.Streaming || flush {
		handler["flush_interval"] = -1
	}
	transport := map[string]any{"protocol": "http"}
	if opts.ConnectTimeout != "" {
		transport["dial_timeout"] = opts.ConnectTimeout
	}
	if opts.ResponseHeaderTimeout != "" {
		transport["response_header_timeout"] = opts.ResponseHeaderTimeout
	}
	if len(transport) > 1 {
		handler["transport"] = transport
	}
	handlers = append(handlers, handler)
	match := map[string]any{"host": hosts}
	if len(allow) > 0 {
		match["remote_ip"] = map[string]any{"ranges": allow}
	}
	return map[string]any{
		"match":  []any{match},
		"handle": handlers,
	}
}

func denyRoute(hosts, ranges []string) map[string]any {
	match := map[string]any{"host": hosts}
	if len(ranges) > 0 {
		match["remote_ip"] = map[string]any{"ranges": ranges}
	}
	return map[string]any{
		"match":  []any{match},
		"handle": []any{map[string]any{"handler": "static_response", "status_code": 403}},
	}
}

func redirectRoute(hosts []string, scheme string) map[string]any {
	return map[string]any{
		"match": []any{map[string]any{"host": hosts}},
		"handle": []any{map[string]any{
			"handler":     "static_response",
			"status_code": 308,
			"headers": map[string][]string{
				"Location": {scheme + "://{http.request.host}{http.request.uri}"},
			},
		}},
	}
}

func notFoundRoute() map[string]any {
	return map[string]any{
		"handle": []any{map[string]any{"handler": "static_response", "status_code": 404}},
	}
}

func hostUpstream(upstream string) string {
	if strings.HasPrefix(upstream, "127.0.0.1:") {
		return "host.docker.internal:" + strings.TrimPrefix(upstream, "127.0.0.1:")
	}
	if strings.HasPrefix(upstream, "localhost:") {
		return "host.docker.internal:" + strings.TrimPrefix(upstream, "localhost:")
	}
	if strings.HasPrefix(upstream, "0.0.0.0:") {
		return "host.docker.internal:" + strings.TrimPrefix(upstream, "0.0.0.0:")
	}
	return upstream
}

func wildcardWeight(site store.Site) int {
	weight := 0
	for _, d := range site.Domains {
		if d.IsPrimary {
			host := strings.TrimPrefix(strings.ToLower(d.Domain), "*.")
			weight = strings.Count(host, ".")*1000 + len(host)
		}
	}
	return weight
}

func wwwHost(hosts []string) string {
	if len(hosts) == 0 {
		return ""
	}
	primary := hosts[0]
	if strings.HasPrefix(primary, "www.") {
		return strings.TrimPrefix(primary, "www.")
	}
	return "www." + primary
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range in {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}
