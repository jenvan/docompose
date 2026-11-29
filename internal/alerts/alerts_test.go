package alerts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"docompose/internal/store"
)

func TestWebhookSignatureAndCooldown(t *testing.T) {
	var mu sync.Mutex
	var count int
	var body []byte
	var sig string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		count++
		body = b
		sig = r.Header.Get("X-Docompose-Signature")
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	key := sha256.Sum256([]byte("0123456789abcdef0123456789abcdef"))
	headers, _ := EncryptString(key, `{"X-Custom":"yes"}`)
	secret, _ := EncryptString(key, "secret")
	if err := st.UpsertAlertWebhookConfig(context.Background(), store.AlertWebhookConfig{
		URL: srv.URL, Enabled: true, HeadersEnc: headers, HMACSecretEnc: secret, TimeoutMS: 3000, CooldownSeconds: 60,
	}); err != nil {
		t.Fatal(err)
	}
	d := NewDispatcher(st, nil, key)
	ev := Event{Type: EventDeploySucceeded, DedupeKey: "stack:1", Data: map[string]any{"stack": "web"}}
	if err := d.Emit(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	// Same dedupe key is suppressed by cooldown.
	if err := d.Emit(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
	mu.Unlock()
	var got Event
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Type != EventDeploySucceeded || got.ID == "" {
		t.Fatalf("unexpected event: %+v", got)
	}
	mac := hmac.New(sha256.New, []byte("secret"))
	_, _ = mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if sig != want {
		t.Fatalf("signature = %q, want %q", sig, want)
	}
}

func TestEmitCertificateExpiring(t *testing.T) {
	var got Event
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.UpsertAlertWebhookConfig(context.Background(), store.AlertWebhookConfig{URL: srv.URL, Enabled: true, TimeoutMS: 2000, CooldownSeconds: 0}); err != nil {
		t.Fatal(err)
	}
	d := NewDispatcher(st, nil, [32]byte{})
	now := time.Now().Add(6 * 24 * time.Hour)
	d.EmitCertificateExpiring(context.Background(), store.Certificate{ID: 9, Name: "wild", SANs: `["*.example.com"]`, NotAfter: now}, 7, 6, 3)
	if got.Type != EventCertificateExpiring {
		t.Fatalf("type = %q", got.Type)
	}
	if got.Data["certificate_id"].(float64) != 9 || got.Data["threshold"].(float64) != 7 || got.Data["covered_sites"].(float64) != 3 {
		t.Fatalf("data = %+v", got.Data)
	}
}
