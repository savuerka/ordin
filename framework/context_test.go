package framework

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBindJSONRejectsMultipleValues(t *testing.T) {
	app := New()
	app.Post("/bind", func(c *Context) error {
		var body map[string]any
		if err := c.BindJSON(&body); err != nil {
			return c.BadRequest("invalid JSON body")
		}
		return c.OK(body)
	})

	req := httptest.NewRequest(http.MethodPost, "/bind", strings.NewReader(`{"a":1} {"b":2}`))
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestBindJSONLimitRejectsOversizedBody(t *testing.T) {
	app := New()
	app.Post("/bind", func(c *Context) error {
		var body map[string]any
		if err := c.BindJSONLimit(&body, 16); err != nil {
			return c.BadRequest("request body is too large")
		}
		return c.OK(body)
	})

	req := httptest.NewRequest(http.MethodPost, "/bind", strings.NewReader(`{"value":"this is too long"}`))
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}
