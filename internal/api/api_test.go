package api

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"docompose/internal/alerts"
	"docompose/internal/auth"
	"docompose/internal/caddy"
	"docompose/internal/cert"
	"docompose/internal/config"
	"docompose/internal/site"
	"docompose/internal/stack"
	"docompose/internal/store"
)

func setupAPI(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	hash, _ := auth.HashPassword("admin-pass-123")
	if _, err := st.CreateAdmin(t.Context(), "admin", hash); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(os.TempDir(), "doco-api-"+strconv.FormatInt(time.Now().UnixNano(), 10)+".sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/load", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/config/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	caddyManager := &caddy.Manager{Store: st, Client: caddy.NewClient(sock), Builder: caddy.Builder{AdminSocket: sock, CertsDir: filepath.Join(dir, "certs")}}
	authSvc := &auth.Service{Store: st, SessionTTL: time.Hour}
	cfg := &config.Runtime{Config: config.Config{}, SecretKey: [32]byte{1}, SessionTTL: time.Hour}
	cfg.Caddy.PanelHost = ""
	cfg.Caddy.CertsDir = filepath.Join(dir, "certs")
	cfg.Deploy.GlobalConcurrency = 1
	cfg.HTTP.SecureCookie = false
	siteSvc := &site.Service{Store: st, PanelHost: ""}
	stackSvc := &stack.Service{Store: st, Root: filepath.Join(dir, "stacks"), RevisionsRoot: filepath.Join(dir, "revisions")}
	_ = os.MkdirAll(stackSvc.Root, 0o700)
	certSvc := &cert.Service{Store: st, CertsDir: cfg.Caddy.CertsDir, Manager: caddyManager}
	dispatcher := alerts.NewDispatcher(st, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg.SecretKey)
	return &Server{
		Config: cfg, Store: st, Auth: authSvc, Sites: siteSvc, Certs: certSvc, Caddy: caddyManager,
		Alerts: dispatcher, Stacks: stackSvc, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Start: time.Now(),
	}, st
}

type client struct {
	base   string
	cookie *http.Cookie
	csrf   string
	token  string
}

func (c *client) do(t *testing.T, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, c.base+path, r)
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	rec := httptest.NewRecorder()
	// Server.Handler is stateless and can be reused.
	srvHandler.ServeHTTP(rec, req)
	return rec
}

var srvHandler http.Handler

func decodeData[T any](t *testing.T, rec *httptest.ResponseRecorder, out *T) {
	t.Helper()
	var env struct {
		Data T `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v body=%s", err, rec.Body.String())
	}
	*out = env.Data
}

func TestAPIHappyPathAndCSRF(t *testing.T) {
	srv, _ := setupAPI(t)
	srvHandler = srv.Handler()
	ts := httptest.NewServer(srvHandler)
	defer ts.Close()
	c := &client{base: ts.URL}
	rec := c.do(t, "POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-pass-123"})
	if rec.Code != 200 {
		t.Fatalf("login status = %d body=%s", rec.Code, rec.Body.String())
	}
	var login struct {
		CSRF string `json:"csrf_token"`
	}
	decodeData(t, rec, &login)
	if login.CSRF == "" {
		t.Fatal("missing csrf")
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Fatal("missing request id header")
	}
	c.csrf = login.CSRF
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == auth.SessionCookie {
			c.cookie = cookie
		}
	}
	if c.cookie == nil {
		t.Fatal("missing session cookie")
	}
	if rec := c.do(t, "POST", "/api/v1/sites", map[string]any{"name": "main", "primary_domain": "app.example.com", "upstream": "app:8080"}); rec.Code != 201 {
		t.Fatalf("site create = %d %s", rec.Code, rec.Body.String())
	}
	if rec := c.do(t, "GET", "/api/v1/sites", nil); rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte("app.example.com")) {
		t.Fatalf("site list = %d %s", rec.Code, rec.Body.String())
	}
	if rec := c.do(t, "GET", "/api/v1/dashboard", nil); rec.Code != 200 {
		t.Fatalf("dashboard = %d %s", rec.Code, rec.Body.String())
	}
	missing := c.do(t, "GET", "/api/v1/stacks/999999", nil)
	if missing.Code != 404 || missing.Header().Get("X-Request-ID") == "" {
		t.Fatalf("missing stack = %d headers=%v body=%s", missing.Code, missing.Header(), missing.Body.String())
	}
	var errEnv struct {
		Data  any `json:"data"`
		Error struct {
			Code    string         `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(missing.Body.Bytes(), &errEnv); err != nil || errEnv.Data != nil || errEnv.Error.Code != "stack_not_found" || errEnv.Error.Details == nil {
		t.Fatalf("error envelope = %v %s", err, missing.Body.String())
	}
	// Missing CSRF must be rejected for unsafe methods.
	old := c.csrf
	c.csrf = ""
	if rec := c.do(t, "POST", "/api/v1/sites", map[string]any{"name": "bad", "primary_domain": "bad.example.com", "upstream": "bad:80"}); rec.Code != 403 {
		t.Fatalf("csrf status = %d", rec.Code)
	}
	c.csrf = old
	if rec := c.do(t, "GET", "/api/v1/auth/session", nil); rec.Code != 200 {
		t.Fatalf("session = %d", rec.Code)
	}
}

func testCertPEM(t *testing.T) ([]byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "app.example.com"},
		DNSNames: []string{"app.example.com"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(30 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

func TestCertificateUploadAPI(t *testing.T) {
	srv, _ := setupAPI(t)
	srvHandler = srv.Handler()
	ts := httptest.NewServer(srvHandler)
	defer ts.Close()
	c := &client{base: ts.URL}
	login := c.do(t, "POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-pass-123"})
	var lr struct {
		CSRF string `json:"csrf_token"`
	}
	decodeData(t, login, &lr)
	c.csrf = lr.CSRF
	for _, cookie := range login.Result().Cookies() {
		if cookie.Name == auth.SessionCookie {
			c.cookie = cookie
		}
	}
	certPEM, keyPEM := testCertPEM(t)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("name", "app")
	cw, _ := mw.CreateFormFile("cert", "cert.pem")
	_, _ = cw.Write(certPEM)
	kw, _ := mw.CreateFormFile("key", "key.pem")
	_, _ = kw.Write(keyPEM)
	_ = mw.Close()
	req := httptest.NewRequest("POST", ts.URL+"/api/v1/certificates", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-CSRF-Token", c.csrf)
	req.AddCookie(c.cookie)
	rec := httptest.NewRecorder()
	srvHandler.ServeHTTP(rec, req)
	if rec.Code != 201 {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
	}
	list := c.do(t, "GET", "/api/v1/certificates", nil)
	if list.Code != 200 || !bytes.Contains(list.Body.Bytes(), []byte("app.example.com")) {
		t.Fatalf("list = %d %s", list.Code, list.Body.String())
	}
	var listBody struct {
		Certificates []struct {
			ID int64 `json:"id"`
		} `json:"certificates"`
	}
	decodeData(t, list, &listBody)
	if len(listBody.Certificates) == 0 {
		t.Fatalf("list parse: %s", list.Body.String())
	}
	id := listBody.Certificates[0].ID
	rename := c.do(t, "PATCH", "/api/v1/certificates/"+strconv.FormatInt(id, 10), map[string]string{"name": "renamed-app"})
	if rename.Code != 200 || !bytes.Contains(rename.Body.Bytes(), []byte("renamed-app")) {
		t.Fatalf("rename = %d %s", rename.Code, rename.Body.String())
	}
	pemResp := c.do(t, "GET", "/api/v1/certificates/"+strconv.FormatInt(id, 10)+"/pem", nil)
	if pemResp.Code != 200 || !bytes.Contains(pemResp.Body.Bytes(), []byte("BEGIN CERTIFICATE")) {
		t.Fatalf("pem = %d %s", pemResp.Code, pemResp.Body.String())
	}
	if !strings.Contains(pemResp.Header().Get("Content-Type"), "application/x-pem-file") {
		t.Fatalf("pem content type = %q", pemResp.Header().Get("Content-Type"))
	}
}

func TestViewerTokenCannotWrite(t *testing.T) {
	srv, _ := setupAPI(t)
	srvHandler = srv.Handler()
	ts := httptest.NewServer(srvHandler)
	defer ts.Close()
	c := &client{base: ts.URL}
	rec := c.do(t, "POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-pass-123"})
	var login struct {
		CSRF string `json:"csrf_token"`
	}
	decodeData(t, rec, &login)
	c.csrf = login.CSRF
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == auth.SessionCookie {
			c.cookie = cookie
		}
	}
	rec = c.do(t, "POST", "/api/v1/tokens", map[string]any{"name": "viewer", "role": "viewer"})
	if rec.Code != 201 {
		t.Fatalf("token create = %d %s", rec.Code, rec.Body.String())
	}
	var tokenResp struct {
		Token string `json:"token"`
	}
	decodeData(t, rec, &tokenResp)
	c.cookie = nil
	c.csrf = ""
	c.token = tokenResp.Token
	if rec := c.do(t, "GET", "/api/v1/sites", nil); rec.Code != 200 {
		t.Fatalf("viewer read = %d", rec.Code)
	}
	if rec := c.do(t, "POST", "/api/v1/sites", map[string]any{"name": "denied", "primary_domain": "denied.example.com", "upstream": "x:80"}); rec.Code != 403 {
		t.Fatalf("viewer write = %d", rec.Code)
	}
}

func TestTokenStackScope(t *testing.T) {
	srv, _ := setupAPI(t)
	srvHandler = srv.Handler()
	ts := httptest.NewServer(srvHandler)
	defer ts.Close()
	c := &client{base: ts.URL}
	rec := c.do(t, "POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-pass-123"})
	var login struct {
		CSRF string `json:"csrf_token"`
	}
	decodeData(t, rec, &login)
	c.csrf = login.CSRF
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == auth.SessionCookie {
			c.cookie = cookie
		}
	}
	for _, name := range []string{"a", "b"} {
		if rec := c.do(t, "POST", "/api/v1/stacks", map[string]any{"name": name, "compose": "services:\n  web:\n    image: nginx:alpine\n"}); rec.Code != 201 {
			t.Fatalf("create %s = %d %s", name, rec.Code, rec.Body.String())
		}
	}
	rec = c.do(t, "POST", "/api/v1/tokens", map[string]any{"name": "scoped", "role": "viewer", "stack_scope": []string{"a"}})
	var tok struct {
		Token string `json:"token"`
	}
	decodeData(t, rec, &tok)
	c.cookie = nil
	c.csrf = ""
	c.token = tok.Token
	rec = c.do(t, "GET", "/api/v1/stacks", nil)
	if rec.Code != 200 || bytes.Contains(rec.Body.Bytes(), []byte(`"name":"b"`)) || !bytes.Contains(rec.Body.Bytes(), []byte(`"name":"a"`)) {
		t.Fatalf("scoped list = %d %s", rec.Code, rec.Body.String())
	}
	// Find b id via admin session is not available; use a raw request to b path guessed from DB is avoided.
}

func TestTokenPauseResumeDelete(t *testing.T) {
	srv, _ := setupAPI(t)
	srvHandler = srv.Handler()
	ts := httptest.NewServer(srvHandler)
	defer ts.Close()
	admin := &client{base: ts.URL}
	rec := admin.do(t, "POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-pass-123"})
	var login struct {
		CSRF string `json:"csrf_token"`
	}
	decodeData(t, rec, &login)
	admin.csrf = login.CSRF
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == auth.SessionCookie {
			admin.cookie = cookie
		}
	}
	rec = admin.do(t, "POST", "/api/v1/tokens", map[string]any{"name": "ci", "role": "deployer"})
	if rec.Code != 201 {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Token    string `json:"token"`
		APIToken struct {
			ID int64 `json:"id"`
		} `json:"api_token"`
	}
	decodeData(t, rec, &created)
	ci := &client{base: ts.URL, token: created.Token}
	if rec := ci.do(t, "GET", "/api/v1/stacks", nil); rec.Code != 200 {
		t.Fatalf("token auth = %d", rec.Code)
	}
	if rec := admin.do(t, "POST", "/api/v1/tokens/"+strconv.FormatInt(created.APIToken.ID, 10)+"/pause", nil); rec.Code != 204 {
		t.Fatalf("pause = %d %s", rec.Code, rec.Body.String())
	}
	if rec := ci.do(t, "GET", "/api/v1/stacks", nil); rec.Code != 401 {
		t.Fatalf("paused auth = %d", rec.Code)
	}
	if rec := admin.do(t, "POST", "/api/v1/tokens/"+strconv.FormatInt(created.APIToken.ID, 10)+"/resume", nil); rec.Code != 204 {
		t.Fatalf("resume = %d", rec.Code)
	}
	if rec := ci.do(t, "GET", "/api/v1/stacks", nil); rec.Code != 200 {
		t.Fatalf("resumed auth = %d", rec.Code)
	}
	if rec := admin.do(t, "DELETE", "/api/v1/tokens/"+strconv.FormatInt(created.APIToken.ID, 10), nil); rec.Code != 204 {
		t.Fatalf("delete = %d", rec.Code)
	}
	if rec := ci.do(t, "GET", "/api/v1/stacks", nil); rec.Code != 401 {
		t.Fatalf("deleted auth = %d", rec.Code)
	}
}

func TestHookAcceptsJSONAndFormPayloads(t *testing.T) {
	payload := `{"ref":"refs/heads/main","after":"abc123","repository":{"full_name":"jenvan/puretun"}}`
	jsonReq := httptest.NewRequest(http.MethodPost, "/api/v1/hooks/test", strings.NewReader(payload))
	jsonReq.Header.Set("Content-Type", "application/json")
	jsonBody, err := hookPayloadBody(jsonReq, []byte(payload))
	if err != nil {
		t.Fatalf("json payload: %v", err)
	}
	ref, commit, branch, repo := parseHookPayload(jsonBody)
	if ref != "refs/heads/main" || commit != "abc123" || branch != "main" || repo != "jenvan/puretun" {
		t.Fatalf("json parsed ref=%q commit=%q branch=%q repo=%q", ref, commit, branch, repo)
	}
	form := url.Values{"payload": {payload}}.Encode()
	formReq := httptest.NewRequest(http.MethodPost, "/api/v1/hooks/test", strings.NewReader(form))
	formReq.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	formBody, err := hookPayloadBody(formReq, []byte(form))
	if err != nil {
		t.Fatalf("form payload: %v", err)
	}
	ref, commit, branch, repo = parseHookPayload(formBody)
	if ref != "refs/heads/main" || commit != "abc123" || branch != "main" || repo != "jenvan/puretun" {
		t.Fatalf("form parsed ref=%q commit=%q branch=%q repo=%q", ref, commit, branch, repo)
	}
}

func TestExtractOverrideParams(t *testing.T) {
	e := &store.HookExecutor{ParamsSchema: `[{"key":"TAG","type":"string","from":""},{"key":"BRANCH","type":"string","from":"ref"},{"key":"GIT_SSH_KEY_B64","type":"string"}]`}
	body := []byte(`{"TAG":"latest","ref":"main","GIT_SSH_KEY_B64":"secret"}`)
	out, err := extractOverrideParams(e, body, []string{"TAG", "BRANCH", "GIT_SSH_KEY_B64", "UNKNOWN"})
	if err != nil {
		t.Fatal(err)
	}
	if out["TAG"] != "latest" || out["BRANCH"] != "main" {
		t.Fatalf("unexpected overrides: %#v", out)
	}
	if _, ok := out["GIT_SSH_KEY_B64"]; ok {
		t.Fatal("sensitive parameter must not be overridable")
	}
	if _, ok := out["UNKNOWN"]; ok {
		t.Fatal("unknown parameter must not be overridable")
	}
}
