package web

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSPAFallbackAndReservedPrefixes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>app</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.js"), []byte("console.log(1)"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := New("", dir)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path   string
		accept string
		status int
		body   string
	}{
		{"/", "text/html", 200, "app"},
		{"/stacks/foo", "text/html", 200, "app"},
		{"/app.js", "*/*", 200, "console.log"},
		{"/missing.js", "*/*", 404, ""},
		{"/api/v1/unknown", "text/html", 404, "not found"},
		{"/healthz", "text/html", 404, "not found"},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", c.path, nil)
		if c.accept != "" {
			req.Header.Set("Accept", c.accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.status {
			t.Errorf("%s status = %d, want %d", c.path, rec.Code, c.status)
		}
		if c.body != "" && !strings.Contains(rec.Body.String(), c.body) {
			t.Errorf("%s body = %q, want contains %q", c.path, rec.Body.String(), c.body)
		}
	}
}
