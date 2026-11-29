package caddy

import "testing"

func TestParseCaddyCertError(t *testing.T) {
	line := []byte(`{"level":"error","logger":"tls.obtain","msg":"obtaining certificate","identifier":"app.example.com","error":"acme: challenge failed"}`)
	domain, errText, ok := ParseCaddyCertError(line)
	if !ok || domain != "app.example.com" || errText == "" {
		t.Fatalf("got %q %q %v", domain, errText, ok)
	}
	if _, _, ok := ParseCaddyCertError([]byte(`{"msg":"certificate obtained successfully","identifier":"app.example.com"}`)); ok {
		t.Fatal("success line treated as error")
	}
	if _, _, ok := ParseCaddyCertError([]byte("not json")); ok {
		t.Fatal("non-json line treated as error")
	}
}
