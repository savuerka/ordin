package framework

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serve(t *testing.T, r *Router, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestRouterParams(t *testing.T) {
	r := NewRouter()
	r.Get("/users/{id}/posts/{postID}", func(c *Context) error {
		return c.Text(200, c.Param("id")+":"+c.Param("postID"))
	})

	rec := serve(t, r, http.MethodGet, "/users/42/posts/7")
	if rec.Body.String() != "42:7" {
		t.Fatalf("unexpected body: %q", rec.Body.String())
	}
}

func TestRouterParamsURLDecoded(t *testing.T) {
	r := NewRouter()
	r.Get("/files/{name}", func(c *Context) error {
		return c.Text(200, c.Param("name"))
	})

	rec := serve(t, r, http.MethodGet, "/files/hello%20world.txt")
	if rec.Body.String() != "hello world.txt" {
		t.Fatalf("expected decoded param, got %q", rec.Body.String())
	}
}

func TestRouterStaticBeatsParam(t *testing.T) {
	r := NewRouter()
	// The param route is registered FIRST and must still lose to the static one.
	r.Get("/users/{id}", func(c *Context) error { return c.Text(200, "param") })
	r.Get("/users/new", func(c *Context) error { return c.Text(200, "static") })

	if got := serve(t, r, http.MethodGet, "/users/new").Body.String(); got != "static" {
		t.Fatalf("static route must win over param, got %q", got)
	}
	if got := serve(t, r, http.MethodGet, "/users/5").Body.String(); got != "param" {
		t.Fatalf("param route must still match, got %q", got)
	}
}

func TestRouterMethodNotAllowed(t *testing.T) {
	r := NewRouter()
	r.Get("/users", Text("ok"))
	r.Post("/users", Text("ok"))

	rec := serve(t, r, http.MethodDelete, "/users")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}
	allow := rec.Header().Get("Allow")
	if !strings.Contains(allow, "GET") || !strings.Contains(allow, "POST") {
		t.Fatalf("unexpected Allow header: %q", allow)
	}
}

func TestRouterNotFound(t *testing.T) {
	r := NewRouter()
	r.Get("/users", Text("ok"))

	if rec := serve(t, r, http.MethodGet, "/nope"); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

func TestRouterGroupsFluentAndCallback(t *testing.T) {
	r := NewRouter()
	api := r.Route("/api", func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			c.Set("mw", "yes")
			return next(c)
		}
	})
	api.Get("/me", func(c *Context) error { return c.Text(200, c.Value("mw").(string)) })

	r.Group("/admin", func(g *Router) {
		g.Get("/panel", Text("panel"))
	}, func(next HandlerFunc) HandlerFunc {
		return func(c *Context) error {
			c.Writer.Header().Set("X-Admin", "1")
			return next(c)
		}
	})

	rec := serve(t, r, http.MethodGet, "/api/me")
	if rec.Body.String() != "yes" {
		t.Fatalf("group middleware not applied: %q", rec.Body.String())
	}
	rec = serve(t, r, http.MethodGet, "/admin/panel")
	if rec.Body.String() != "panel" || rec.Header().Get("X-Admin") != "1" {
		t.Fatalf("callback group broken: %q %q", rec.Body.String(), rec.Header().Get("X-Admin"))
	}
}

func TestRouterMiddlewareOrder(t *testing.T) {
	r := NewRouter()
	var order []string
	mw := func(name string) Middleware {
		return func(next HandlerFunc) HandlerFunc {
			return func(c *Context) error {
				order = append(order, name)
				return next(c)
			}
		}
	}
	r.Use(mw("global"))
	r.Get("/x", Text("ok"), mw("route"))

	serve(t, r, http.MethodGet, "/x")
	if len(order) != 2 || order[0] != "global" || order[1] != "route" {
		t.Fatalf("unexpected middleware order: %v", order)
	}
}

func TestRouterErrorHiddenInProduction(t *testing.T) {
	r := NewRouter()
	r.Get("/boom", func(c *Context) error {
		return errors.New("db password is hunter2")
	})

	rec := serve(t, r, http.MethodGet, "/boom")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "hunter2") {
		t.Fatalf("internal error leaked to client: %q", rec.Body.String())
	}
}

func TestRouterInternalErrorHiddenInDev(t *testing.T) {
	app := New(Dev())
	app.Get("/boom", func(c *Context) error {
		return errors.New("detailed reason")
	})

	rec := serve(t, app.Router, http.MethodGet, "/boom")
	if strings.Contains(rec.Body.String(), "detailed reason") {
		t.Fatalf("Dev mode must not expose internal error text: %q", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "internal server error") {
		t.Fatalf("expected generic internal error: %q", rec.Body.String())
	}
}

func TestRouterNoDoubleWriteAfterHandlerError(t *testing.T) {
	r := NewRouter()
	r.Get("/partial", func(c *Context) error {
		_ = c.Text(200, "partial")
		return errors.New("late failure")
	})

	rec := serve(t, r, http.MethodGet, "/partial")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected already-written 200 to stand, got %d", rec.Code)
	}
	if rec.Body.String() != "partial" {
		t.Fatalf("body must not be overwritten: %q", rec.Body.String())
	}
}

func TestContextSetGet(t *testing.T) {
	r := NewRouter()
	r.Get("/x", func(c *Context) error {
		if _, ok := c.Get("missing"); ok {
			t.Fatal("missing key must not be found")
		}
		c.Set("user", "alice")
		return c.Text(200, c.Value("user").(string))
	})

	if got := serve(t, r, http.MethodGet, "/x").Body.String(); got != "alice" {
		t.Fatalf("Set/Get broken: %q", got)
	}
}

func TestRequestIDMiddleware(t *testing.T) {
	r := NewRouter()
	r.Get("/x", func(c *Context) error {
		return c.Text(200, RequestIDFrom(c))
	}, RequestID())

	// Generated id.
	rec := serve(t, r, http.MethodGet, "/x")
	id := rec.Header().Get("X-Request-ID")
	if id == "" || rec.Body.String() != id {
		t.Fatalf("generated id mismatch: header=%q body=%q", id, rec.Body.String())
	}

	// Incoming id is reused.
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("X-Request-ID", "my-trace-1")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Header().Get("X-Request-ID") != "my-trace-1" {
		t.Fatalf("incoming id must be reused: %q", rec.Header().Get("X-Request-ID"))
	}
}
