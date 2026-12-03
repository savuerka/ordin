package auth

import (
	"net/http"
	"testing"

	"github.com/savuerka/ordin/framework"
)

func TestCSRFGetIssuesToken(t *testing.T) {
	app := framework.New()
	app.Get("/form", func(c *framework.Context) error { return c.Text(200, "ok") }, CSRF())

	rec := doRequest(t, app, http.MethodGet, "/form", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET: %d", rec.Code)
	}
	token := rec.Header().Get("X-CSRF-Token")
	if token == "" {
		t.Fatal("GET must issue X-CSRF-Token")
	}
	var csrfCookie *http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == csrfCookieName {
			csrfCookie = cookie
		}
	}
	if csrfCookie == nil || csrfCookie.Value != token {
		t.Fatal("GET must set the CSRF cookie matching the header")
	}
}

func TestCSRFMutationRequiresToken(t *testing.T) {
	app := framework.New()
	app.Post("/submit", func(c *framework.Context) error { return c.Text(200, "ok") }, CSRF())

	// No cookie, no header -> 403.
	rec := doRequest(t, app, http.MethodPost, "/submit", "{}")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("no token: expected 403, got %d", rec.Code)
	}

	// Cookie + matching header -> 200.
	cookie := &http.Cookie{Name: csrfCookieName, Value: "tok123"}
	req := newJSONRequest(http.MethodPost, "/submit", "{}", cookie)
	req.Header.Set("X-CSRF-Token", "tok123")
	rec = run(app, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid token: expected 200, got %d", rec.Code)
	}

	// Cookie + wrong header -> 403.
	req = newJSONRequest(http.MethodPost, "/submit", "{}", cookie)
	req.Header.Set("X-CSRF-Token", "wrong")
	rec = run(app, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("wrong token: expected 403, got %d", rec.Code)
	}
}
