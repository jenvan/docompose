package compose

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCatalogParsesServicesAndPorts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "compose.yaml")
	raw := `services:
  web:
    image: nginx:alpine
    ports:
      - "127.0.0.1:8080:80"
      - "443:443/udp"
    expose:
      - "9000"
  worker:
    image: busybox
    ports:
      - target: 3000
        published: 13000
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Catalog(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "web" || got[1].Name != "worker" {
		t.Fatalf("services = %+v", got)
	}
	if got[0].Image != "nginx:alpine" || len(got[0].Ports) != 2 || got[0].Ports[0].Target != 80 || got[0].Ports[0].Published != 8080 || got[0].Ports[1].Protocol != "udp" {
		t.Fatalf("web = %+v", got[0])
	}
	if len(got[0].Expose) != 1 || got[0].Expose[0] != 9000 {
		t.Fatalf("expose = %+v", got[0].Expose)
	}
	if len(got[1].Ports) != 1 || got[1].Ports[0].Target != 3000 || got[1].Ports[0].Published != 13000 {
		t.Fatalf("worker = %+v", got[1])
	}
}
