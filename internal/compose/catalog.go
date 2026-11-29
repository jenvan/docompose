package compose

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// ServicePort is a container/listener port declared by a Compose service.
type ServicePort struct {
	Target    int    `json:"target"`
	Published int    `json:"published,omitempty"`
	Protocol  string `json:"protocol"`
}

// ServiceInfo is the declared part of a Compose service, without Docker state.
type ServiceInfo struct {
	Name      string        `json:"name"`
	Image     string        `json:"image"`
	Ports     []ServicePort `json:"ports"`
	Expose    []int         `json:"expose,omitempty"`
	Profiles  []string      `json:"profiles,omitempty"`
	DependsOn []string      `json:"depends_on,omitempty"`
}

type catalogDoc struct {
	Services map[string]catalogService `yaml:"services"`
}

type catalogService struct {
	Image     string   `yaml:"image"`
	Ports     []any    `yaml:"ports"`
	Expose    []any    `yaml:"expose"`
	Profiles  []string `yaml:"profiles"`
	DependsOn any      `yaml:"depends_on"`
}

// Catalog parses a compose.yaml without contacting Docker.
func Catalog(composeFile string) ([]ServiceInfo, error) {
	raw, err := os.ReadFile(composeFile)
	if err != nil {
		return nil, err
	}
	var doc catalogDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse compose: %w", err)
	}
	out := make([]ServiceInfo, 0, len(doc.Services))
	for name, svc := range doc.Services {
		info := ServiceInfo{Name: name, Image: strings.TrimSpace(svc.Image), Profiles: svc.Profiles}
		info.DependsOn = dependsOn(svc.DependsOn)
		for _, p := range svc.Ports {
			if port, ok := parsePort(p); ok {
				info.Ports = append(info.Ports, port)
			}
		}
		for _, p := range svc.Expose {
			if n, ok := portNumber(p); ok {
				info.Expose = append(info.Expose, n)
			}
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func dependsOn(v any) []string {
	switch t := v.(type) {
	case []any:
		out := []string{}
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case map[string]any:
		out := []string{}
		for k := range t {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	default:
		return nil
	}
}

func parsePort(v any) (ServicePort, bool) {
	switch t := v.(type) {
	case int:
		return ServicePort{Target: t, Protocol: "tcp"}, t > 0
	case string:
		return parsePortString(t)
	case map[string]any:
		p := ServicePort{Protocol: "tcp"}
		if n, ok := portNumber(t["target"]); ok {
			p.Target = n
		}
		if n, ok := portNumber(t["published"]); ok {
			p.Published = n
		}
		if s, ok := t["protocol"].(string); ok && s != "" {
			p.Protocol = s
		}
		return p, p.Target > 0
	default:
		return ServicePort{}, false
	}
}

func parsePortString(s string) (ServicePort, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return ServicePort{}, false
	}
	protocol := "tcp"
	if i := strings.LastIndex(s, "/"); i >= 0 {
		protocol = s[i+1:]
		s = s[:i]
	}
	// Docker short syntax supports [host:]published:target and target.
	parts := strings.Split(s, ":")
	target := parts[len(parts)-1]
	if target == "" {
		return ServicePort{}, false
	}
	n, err := strconv.Atoi(target)
	if err != nil || n <= 0 || n > 65535 {
		return ServicePort{}, false
	}
	p := ServicePort{Target: n, Protocol: protocol}
	if len(parts) >= 2 {
		if pub, err := strconv.Atoi(parts[len(parts)-2]); err == nil {
			p.Published = pub
		}
	}
	return p, true
}

func portNumber(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, t > 0 && t <= 65535
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		return n, err == nil && n > 0 && n <= 65535
	default:
		return 0, false
	}
}
