package web

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

//go:embed dist
var embedded embed.FS

type Handler struct {
	dev      *httputil.ReverseProxy
	dir      string
	fs       fs.FS
	index    []byte
	reserved []string
}

func New(devURL, dir string) (*Handler, error) {
	h := &Handler{
		reserved: []string{"/api", "/api/", "/ws", "/webhooks", "/healthz", "/readyz", "/.well-known"},
	}
	if devURL != "" {
		u, err := url.Parse(devURL)
		if err != nil {
			return nil, err
		}
		h.dev = httputil.NewSingleHostReverseProxy(u)
		return h, nil
	}
	if dir != "" {
		if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
			return nil, err
		}
		h.dir = dir
	} else if builtWebDir("web") {
		h.dir = "web"
	} else {
		sub, err := fs.Sub(embedded, "dist")
		if err != nil {
			return nil, err
		}
		h.fs = sub
	}
	if h.fs != nil {
		h.index, _ = fs.ReadFile(h.fs, "index.html")
	} else {
		h.index, _ = os.ReadFile(filepath.Join(h.dir, "index.html"))
	}
	return h, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.isReserved(r.URL.Path) {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	if h.dev != nil {
		h.dev.ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if p == "" {
		h.serveIndex(w, r)
		return
	}
	if h.exists(p) {
		if h.dir != "" {
			http.FileServer(http.Dir(h.dir)).ServeHTTP(w, r)
		} else {
			http.ServeFileFS(w, r, h.fs, p)
		}
		return
	}
	if path.Ext(p) != "" {
		http.NotFound(w, r)
		return
	}
	if acceptsHTML(r) {
		h.serveIndex(w, r)
		return
	}
	http.NotFound(w, r)
}

func builtWebDir(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil {
		return false
	}
	return !strings.Contains(string(data), "/src/main.ts")
}

func (h *Handler) exists(p string) bool {
	if h.fs != nil {
		st, err := fs.Stat(h.fs, p)
		return err == nil && !st.IsDir()
	}
	st, err := os.Stat(filepath.Join(h.dir, filepath.FromSlash(p)))
	return err == nil && !st.IsDir()
}

func (h *Handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(h.index)
}

func (h *Handler) isReserved(p string) bool {
	for _, prefix := range h.reserved {
		if p == prefix || strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func acceptsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "not_found", "message": msg}})
}
