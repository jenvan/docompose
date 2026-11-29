package cert

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"docompose/internal/caddy"
	"docompose/internal/store"
)

type fakeCaddy struct {
	mu     sync.Mutex
	last   []byte
	server *http.Server
}

func startFakeCaddy(t *testing.T) (*fakeCaddy, string) {
	t.Helper()
	dir := t.TempDir()
	_ = dir
	sock := filepath.Join(os.TempDir(), "doco-caddy-"+strconv.FormatInt(time.Now().UnixNano(), 10)+".sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeCaddy{}
	mux := http.NewServeMux()
	mux.HandleFunc("/load", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.last = b
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/config/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	f.server = &http.Server{Handler: mux}
	go func() { _ = f.server.Serve(ln) }()
	t.Cleanup(func() { _ = f.server.Close() })
	return f, sock
}

func TestUploadRotateDeleteWithFakeCaddy(t *testing.T) {
	f, sock := startFakeCaddy(t)
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	certsDir := filepath.Join(t.TempDir(), "certs")
	manager := &caddy.Manager{Store: st, Client: caddy.NewClient(sock), Builder: caddy.Builder{AdminSocket: sock, CertsDir: certsDir}}
	svc := &Service{Store: st, CertsDir: certsDir, Manager: manager}
	ctx := context.Background()
	certPEM, keyPEM := selfSigned(t, []string{"app.example.com"}, time.Now().Add(30*24*time.Hour))
	c, err := svc.Upload(ctx, "app", certPEM, keyPEM, "ui")
	if err != nil {
		t.Fatal(err)
	}
	if c.CurrentVersion != 1 || c.Name != "app" {
		t.Fatalf("unexpected cert: %+v", c)
	}
	certPath := filepath.Join(certsDir, "1", "1", "cert.pem")
	keyPath := filepath.Join(certsDir, "1", "1", "key.pem")
	for _, p := range []string{certPath, keyPath} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %o", p, info.Mode().Perm())
		}
	}
	f.mu.Lock()
	if !strings.Contains(string(f.last), "/certs/1/1/cert.pem") {
		t.Errorf("config missing cert path: %s", f.last)
	}
	f.mu.Unlock()
	certPEM2, keyPEM2 := selfSigned(t, []string{"app.example.com", "www.example.com"}, time.Now().Add(60*24*time.Hour))
	c2, err := svc.Rotate(ctx, c.ID, certPEM2, keyPEM2, "api")
	if err != nil {
		t.Fatal(err)
	}
	if c2.CurrentVersion != 2 {
		t.Fatalf("version = %d", c2.CurrentVersion)
	}
	if _, err := os.Stat(filepath.Join(certsDir, "1", "2", "cert.pem")); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(certsDir, "1")); !os.IsNotExist(err) {
		t.Fatalf("cert dir should be removed: %v", err)
	}
	if _, err := st.GetCertificate(ctx, c.ID); err == nil {
		t.Fatal("certificate still in store")
	}
}

func TestExpiryScanNotifiesOnce(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	certPEM, keyPEM := selfSigned(t, []string{"soon.example.com"}, time.Now().Add(20*24*time.Hour))
	p, err := Parse(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	c, err := st.CreateCertificate(context.Background(), "soon", p.Fingerprint, `["soon.example.com"]`, p.Issuer, p.NotBefore, p.NotAfter, "ui")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []int
	svc := &Service{Store: st, Notify: func(ctx context.Context, c store.Certificate, threshold, days, covered int) {
		mu.Lock()
		got = append(got, threshold)
		mu.Unlock()
	}}
	svc.scanExpiry(context.Background())
	svc.scanExpiry(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0] != 30 {
		t.Fatalf("notifications = %+v, want [30]", got)
	}
	c2, _ := st.GetCertificate(context.Background(), c.ID)
	if c2.LastNotifiedThreshold == nil || *c2.LastNotifiedThreshold != 30 {
		t.Fatalf("threshold = %+v", c2.LastNotifiedThreshold)
	}
}

func TestParseEncryptedKeyRejected(t *testing.T) {
	certPEM, _ := selfSigned(t, []string{"a.example.com"}, time.Now().Add(time.Hour))
	enc := pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte("x")})
	if _, err := Parse(certPEM, enc); err == nil {
		t.Fatal("encrypted key accepted")
	}
}

var _ = ecdsa.GenerateKey
var _ = elliptic.P256
var _ = x509.CreateCertificate
var _ = pkix.Name{}
var _ = big.NewInt
var _ = rand.Reader
