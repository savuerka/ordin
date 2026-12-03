//go:build integration

package framework

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func decodeHTTPError(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	return body
}

func TestIntegrationPanicRecoveryKeepsServerAlive(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previous)

	app := New(WithMiddleware(RequestID()))
	app.Get("/panic", func(c *Context) error {
		panic("integration panic secret")
	})
	app.Get("/health", func(c *Context) error {
		return c.Text(http.StatusOK, "ok")
	})

	server := httptest.NewServer(app)
	defer server.Close()

	client := server.Client()
	resp, err := client.Get(server.URL + "/panic")
	if err != nil {
		t.Fatalf("panic request must return an HTTP response: %v", err)
	}
	body := decodeHTTPError(t, resp)
	if resp.StatusCode != http.StatusInternalServerError || body["code"] != "internal_error" {
		t.Fatalf("panic response: status=%d body=%v", resp.StatusCode, body)
	}
	if strings.Contains(fmt.Sprint(body), "integration panic secret") {
		t.Fatalf("panic detail leaked to client: %v", body)
	}

	// A second request through the same client proves the server/connection
	// lifecycle survived the recovered panic.
	resp, err = client.Get(server.URL + "/health")
	if err != nil {
		t.Fatalf("server stopped after panic: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health after panic: %d", resp.StatusCode)
	}

	logText := logs.String()
	for _, required := range []string{"panic recovered", "stack=", "request_id="} {
		if !strings.Contains(logText, required) {
			t.Fatalf("panic log missing %q: %s", required, logText)
		}
	}
}

func TestIntegrationClosedDBErrorDoesNotLeak(t *testing.T) {
	db := integrationDB(t)
	dsn := db.DSN()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	app := New(WithMiddleware(RequestID()))
	app.Get("/users", func(c *Context) error {
		_, err := db.Exec(c.Ctx(), "SELECT * FROM secret_customer_accounts")
		if err != nil {
			return fmt.Errorf("query secret_customer_accounts using %s: %w", dsn, err)
		}
		return c.NoContent()
	})

	server := httptest.NewServer(app)
	defer server.Close()

	resp, err := server.Client().Get(server.URL + "/users")
	if err != nil {
		t.Fatal(err)
	}
	body := decodeHTTPError(t, resp)
	if resp.StatusCode != http.StatusInternalServerError || body["code"] != "internal_error" {
		t.Fatalf("database response: status=%d body=%v", resp.StatusCode, body)
	}

	raw := fmt.Sprint(body)
	for _, forbidden := range []string{"secret_customer_accounts", dsn, "postgres://", "database is closed"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("database detail %q leaked to client: %v", forbidden, body)
		}
	}
}
