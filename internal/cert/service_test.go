package cert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

func selfSigned(t *testing.T, names []string, notAfter time.Time) ([]byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: names[0]},
		DNSNames:     names,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM
}

func TestParseCertificate(t *testing.T) {
	certPEM, keyPEM := selfSigned(t, []string{"app1.example.com", "*.example.org"}, time.Now().Add(30*24*time.Hour))
	p, err := Parse(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	if p.Fingerprint == "" || len(p.SANs) != 2 || p.SANs[0] != "app1.example.com" {
		t.Fatalf("unexpected parsed: %+v", p)
	}
	if !p.NotAfter.After(time.Now()) {
		t.Fatal("unexpected expiry")
	}
}

func TestParseRejectsExpiredAndMismatch(t *testing.T) {
	certPEM, keyPEM := selfSigned(t, []string{"expired.example.com"}, time.Now().Add(-time.Hour))
	if _, err := Parse(certPEM, keyPEM); err == nil {
		t.Fatal("expired certificate accepted")
	}
	certPEM2, _ := selfSigned(t, []string{"app.example.com"}, time.Now().Add(time.Hour))
	_, otherKey := selfSigned(t, []string{"other.example.com"}, time.Now().Add(time.Hour))
	if _, err := Parse(certPEM2, otherKey); err == nil {
		t.Fatal("mismatched key accepted")
	}
}

func TestExpiryThreshold(t *testing.T) {
	cases := []struct {
		days int
		want int
		ok   bool
	}{
		{31, 0, false},
		{30, 30, true},
		{20, 30, true},
		{7, 7, true},
		{1, 1, true},
		{0, 0, true},
	}
	for _, c := range cases {
		got, ok := expiryThreshold(c.days)
		if got != c.want || ok != c.ok {
			t.Errorf("expiryThreshold(%d) = %d,%v want %d,%v", c.days, got, ok, c.want, c.ok)
		}
	}
}

func TestCoveredWildcard(t *testing.T) {
	if !covered("a.example.com", []string{"*.example.com"}) {
		t.Fatal("wildcard should cover")
	}
	if covered("a.b.example.com", []string{"*.example.com"}) {
		t.Fatal("wildcard must not cover deeper subdomain")
	}
	if !covered("a.example.com", []string{"a.example.com"}) {
		t.Fatal("exact should cover")
	}
}
