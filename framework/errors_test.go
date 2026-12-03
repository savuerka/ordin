package framework

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func errorBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response is not JSON: %q", rec.Body.String())
	}
	return body
}

func TestPublicErrorCodesAndStatuses(t *testing.T) {
	cases := []struct {
		code   ErrorCode
		status int
	}{
		{CodeBadRequest, 400},
		{CodeUnauthorized, 401},
		{CodeForbidden, 403},
		{CodeNotFound, 404},
		{CodeConflict, 409},
		{CodeUnprocessableEntity, 422},
		{CodeInternal, 500},
		{CodeServiceUnavailable, 503},
		{CodeTooManyRequests, 429},
	}
	for _, tc := range cases {
		err := Public("msg", tc.code)
		if err.Status != tc.status {
			t.Errorf("%s: status %d, want %d", tc.code, err.Status, tc.status)
		}
	}
}

func TestErrorEnvelopeShape(t *testing.T) {
	app := New()
	app.Use(RequestID())
	app.Get("/x", func(c *Context) error {
		return c.BadRequest("invalid id")
	})

	rec := serve(t, app.Router, http.MethodGet, "/x")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status: %d", rec.Code)
	}
	body := errorBody(t, rec)
	if body["error"] != "invalid id" || body["code"] != "bad_request" {
		t.Fatalf("envelope: %v", body)
	}
	if body["request_id"] == "" || body["request_id"] != rec.Header().Get("X-Request-ID") {
		t.Fatalf("request_id must be in the envelope and match the header: %v", body)
	}
}

func TestStringHelpersBackwardCompatible(t *testing.T) {
	app := New()
	app.Get("/bad", func(c *Context) error { return c.BadRequest("nope") })
	app.Get("/unauth", func(c *Context) error { return c.Unauthorized("who are you") })
	app.Get("/missing", func(c *Context) error { return c.NotFound("no such thing") })
	app.Get("/conflict", func(c *Context) error { return c.Conflict("already exists") })

	for path, want := range map[string]struct {
		status int
		code   string
	}{
		"/bad":      {400, "bad_request"},
		"/unauth":   {401, "unauthorized"},
		"/missing":  {404, "not_found"},
		"/conflict": {409, "conflict"},
	} {
		rec := serve(t, app.Router, http.MethodGet, path)
		body := errorBody(t, rec)
		if rec.Code != want.status || body["code"] != want.code {
			t.Errorf("%s: got %d/%v, want %d/%s", path, rec.Code, body["code"], want.status, want.code)
		}
		if body["error"] == "" {
			t.Errorf("%s: public message must be preserved", path)
		}
	}
}

func TestBadRequestWithHTTPErrorPassthrough(t *testing.T) {
	app := New()
	app.Get("/x", func(c *Context) error {
		return c.BadRequest(Public("email is taken", CodeConflict).With("field", "email"))
	})

	rec := serve(t, app.Router, http.MethodGet, "/x")
	body := errorBody(t, rec)
	if rec.Code != http.StatusConflict || body["code"] != "conflict" || body["field"] != "email" {
		t.Fatalf("*HTTPError must pass through as given: %d %v", rec.Code, body)
	}
}

func TestInternalErrorDoesNotLeak(t *testing.T) {
	var logBuf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	defer slog.SetDefault(previous)

	app := New() // production mode: no Dev()
	app.Get("/db", func(c *Context) error {
		return fmt.Errorf("pgx: connect db-pass=hunter2 host=10.0.0.5 table=users: %w", errors.New("timeout"))
	})

	rec := serve(t, app.Router, http.MethodGet, "/db")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status: %d", rec.Code)
	}
	body := errorBody(t, rec)
	if body["error"] != "internal server error" || body["code"] != "internal_error" {
		t.Fatalf("envelope: %v", body)
	}
	raw := rec.Body.String()
	for _, forbidden := range []string{"hunter2", "pgx", "users", "10.0.0.5"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("internal detail %q leaked: %s", forbidden, raw)
		}
	}

	logs := logBuf.String()
	if !strings.Contains(logs, "hunter2") || !strings.Contains(logs, "stack=") {
		t.Fatalf("internal log must contain the full cause and stack trace: %s", logs)
	}
}

func TestValidationErrorEnvelope(t *testing.T) {
	type payload struct {
		Email string
		Name  string
	}
	app := New()
	app.Get("/x", func(c *Context) error {
		err := c.Validate(payload{Email: "nope", Name: "A"}, Rules{
			"Email": "required,email",
			"Name":  "required,min=2",
		})
		return c.BadRequest(err)
	})

	rec := serve(t, app.Router, http.MethodGet, "/x")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("validation must map to 422, got %d", rec.Code)
	}
	body := errorBody(t, rec)
	if body["code"] != "unprocessable_entity" || body["error"] != "validation failed" {
		t.Fatalf("envelope: %v", body)
	}
	fields, ok := body["fields"].(map[string]any)
	if !ok {
		t.Fatalf("fields map missing: %v", body)
	}
	if fields["Email"] != "email" || fields["Name"] != "min=2" {
		t.Fatalf("unexpected fields: %v", fields)
	}
}

func TestRecoverDefaultOn(t *testing.T) {
	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	defer slog.SetDefault(prev)

	app := New()
	app.Use(RequestID())
	app.Get("/panic", func(c *Context) error {
		panic("something exploded")
	})

	rec := serve(t, app.Router, http.MethodGet, "/panic")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic must yield 500, got %d", rec.Code)
	}
	body := errorBody(t, rec)
	if body["code"] != "internal_error" {
		t.Fatalf("envelope: %v", body)
	}
	if strings.Contains(rec.Body.String(), "exploded") {
		t.Fatal("panic text must not leak to the client")
	}

	logs := logBuf.String()
	if !strings.Contains(logs, "panic recovered") || !strings.Contains(logs, "stack=") {
		t.Fatalf("log must contain panic + stack trace: %s", logs)
	}
	if !strings.Contains(logs, "request_id=") {
		t.Fatalf("log must contain request_id: %s", logs)
	}

	// The connection is not broken: the next request works.
	rec = serve(t, app.Router, http.MethodGet, "/panic")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("server must keep serving after a panic, got %d", rec.Code)
	}
}

func TestWithoutRecover(t *testing.T) {
	app := New(WithoutRecover())
	app.Get("/panic", func(c *Context) error {
		panic("unhandled")
	})

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("WithoutRecover must let panics propagate")
		}
	}()
	serve(t, app.Router, http.MethodGet, "/panic")
}

func TestNotFoundUsesErrorEnvelope(t *testing.T) {
	app := New()
	app.Use(RequestID())

	rec := serve(t, app.Router, http.MethodGet, "/missing")
	body := errorBody(t, rec)
	if rec.Code != http.StatusNotFound || body["code"] != "not_found" || body["error"] != "not found" {
		t.Fatalf("unexpected 404 envelope: status=%d body=%v", rec.Code, body)
	}
	requestID, ok := body["request_id"].(string)
	if !ok || requestID == "" {
		t.Fatalf("404 envelope must contain request_id: %v", body)
	}
}

func TestInternalHelperUnwrap(t *testing.T) {
	cause := errors.New("root cause")
	err := Internal(cause)
	if !errors.Is(err, cause) {
		t.Fatal("Internal must wrap the cause for errors.Is")
	}
	if err.Message != "internal server error" || err.Code != CodeInternal {
		t.Fatalf("unexpected public part: %+v", err)
	}
}
