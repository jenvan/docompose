package caddy

import (
	"encoding/json"
	"strings"
	"testing"

	"docompose/internal/store"
)

func TestBuildIncludesPanelSitesCertsAndCatchAll(t *testing.T) {
	b := Builder{AdminSocket: "/caddy-admin/admin.sock", PanelHost: "admin.example.com", PanelUpstream: "docompose:8080", CertsDir: "/certs"}
	sites := []store.Site{{
		ID: 2, Name: "main", UpstreamType: "service", Upstream: "app1:8080", Enabled: true,
		Domains: []store.SiteDomain{{Domain: "app1.example.com", IsPrimary: true}, {Domain: "www.app1.example.com"}},
	}}
	certs := []store.Certificate{{ID: 7, CurrentVersion: 3, SANs: `["app1.example.com"]`}}
	paths := map[int64]CertPath{7: {Cert: "/certs/7/3/cert.pem", Key: "/certs/7/3/key.pem"}}
	raw, err := b.Build(sites, certs, paths)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	admin := cfg["admin"].(map[string]any)
	if admin["listen"] != "unix//caddy-admin/admin.sock" {
		t.Fatalf("admin listen = %v", admin["listen"])
	}
	if strings.Contains(string(raw), "ignore_loaded_certs") {
		t.Fatal("must not ignore loaded certs")
	}
	if !strings.Contains(string(raw), `"load_files"`) || !strings.Contains(string(raw), "/certs/7/3/cert.pem") {
		t.Fatalf("missing manual cert load: %s", raw)
	}
	if !strings.Contains(string(raw), "app1.example.com") || !strings.Contains(string(raw), "www.app1.example.com") {
		t.Fatalf("missing site hosts: %s", raw)
	}
	if !strings.Contains(string(raw), `"status_code": 404`) {
		t.Fatalf("missing catch-all 404: %s", raw)
	}
	if !strings.Contains(string(raw), `"dial": "app1:8080"`) {
		t.Fatalf("missing upstream: %s", raw)
	}
}

func TestHostUpstreamMapping(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:8080":            "host.docker.internal:8080",
		"localhost:9000":            "host.docker.internal:9000",
		"host.docker.internal:7000": "host.docker.internal:7000",
	}
	for in, want := range cases {
		if got := hostUpstream(in); got != want {
			t.Errorf("hostUpstream(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCertificatePath(t *testing.T) {
	b := Builder{CertsDir: "/certs"}
	p := b.CertificatePath(store.Certificate{ID: 4, CurrentVersion: 2})
	if p.Cert != "/certs/4/2/cert.pem" || p.Key != "/certs/4/2/key.pem" {
		t.Fatalf("unexpected path: %+v", p)
	}
}

func TestBuildSiteOptions(t *testing.T) {
	opts := store.SiteOptions{
		TLSMode: "internal", HTTPRedirect: false, HSTS: true, Streaming: true,
		ConnectTimeout: "5s", ResponseHeaderTimeout: "30s", MaxBodyBytes: 1048576,
		Compression: "gzip", SecurityHeaders: true,
	}
	rawOpts, _ := json.Marshal(opts)
	b := Builder{AdminSocket: "/caddy-admin/admin.sock", CertsDir: "/certs"}
	sites := []store.Site{{
		ID: 2, Name: "main", UpstreamType: "service", Upstream: "app:8080", Enabled: true, Options: string(rawOpts),
		Domains: []store.SiteDomain{{Domain: "app.example.com", IsPrimary: true}},
	}}
	raw, err := b.Build(sites, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{`"automation"`, `"module": "internal"`, `"flush_interval": -1`, `"X-Content-Type-Options"`, `"dial_timeout": "5s"`, `"encodings"`, `"max_size": 1048576`} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s in %s", want, text)
		}
	}
}

func TestWildcardRoutesComeAfterExact(t *testing.T) {
	b := Builder{AdminSocket: "/caddy-admin/admin.sock", CertsDir: "/certs"}
	sites := []store.Site{
		{ID: 1, Name: "wild", Kind: "wildcard", UpstreamType: "service", Upstream: "app:80", Enabled: true, Domains: []store.SiteDomain{{Domain: "*.example.com", IsPrimary: true}}},
		{ID: 2, Name: "exact", Kind: "exact", UpstreamType: "service", Upstream: "app:80", Enabled: true, Domains: []store.SiteDomain{{Domain: "www.example.com", IsPrimary: true}}},
	}
	raw, err := b.Build(sites, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	exact := strings.Index(text, `"www.example.com"`)
	wild := strings.Index(text, `"*.example.com"`)
	if exact < 0 || wild < 0 || exact > wild {
		t.Fatalf("exact route must precede wildcard: exact=%d wild=%d\n%s", exact, wild, text)
	}
}

func TestWildcardRoutesMoreSpecificFirst(t *testing.T) {
	b := Builder{AdminSocket: "/caddy-admin/admin.sock", CertsDir: "/certs"}
	sites := []store.Site{
		{ID: 1, Name: "wide", Kind: "wildcard", UpstreamType: "service", Upstream: "app:80", Enabled: true, Domains: []store.SiteDomain{{Domain: "*.example.com", IsPrimary: true}}},
		{ID: 2, Name: "narrow", Kind: "wildcard", UpstreamType: "service", Upstream: "app:80", Enabled: true, Domains: []store.SiteDomain{{Domain: "*.foo.example.com", IsPrimary: true}}},
	}
	raw, err := b.Build(sites, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	narrow := strings.Index(text, `"*.foo.example.com"`)
	wide := strings.Index(text, `"*.example.com"`)
	if narrow < 0 || wide < 0 || narrow > wide {
		t.Fatalf("more specific wildcard must precede: narrow=%d wide=%d\n%s", narrow, wide, text)
	}
}
