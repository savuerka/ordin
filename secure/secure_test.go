package secure

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/savuerka/ordin/framework"
)

func TestHeadersDefaults(t *testing.T) {
	app := framework.New()
	app.Get("/", func(c *framework.Context) error { return c.Text(200, "ok") }, Headers())

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	expected := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "strict-origin-when-cross-origin",
		"Content-Security-Policy": "default-src 'self'",
	}
	for header, want := range expected {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS must be off by default")
	}
}

func TestHeadersOptions(t *testing.T) {
	app := framework.New()
	app.Get("/", func(c *framework.Context) error { return c.Text(200, "ok") },
		Headers(WithHSTS("max-age=31536000"), WithFrameOptions("SAMEORIGIN"), WithCSP("")))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if got := rec.Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("HSTS = %q", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Errorf("X-Frame-Options = %q", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); got != "" {
		t.Errorf("CSP must be disabled, got %q", got)
	}
}
