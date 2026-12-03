//go:build integration

package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/savuerka/ordin/framework"
)

func TestIntegrationPerIP(t *testing.T) {
	redis, err := framework.NewRedisCache(framework.RedisConfig{
		Addr: "localhost:16379",
	})
	if err != nil {
		t.Skipf("redis not available: %v", err)
	}
	defer redis.Close()

	app := framework.New()
	app.Get("/limited", func(c *framework.Context) error {
		return c.Text(200, "ok")
	}, PerIP(redis, 3, time.Minute))

	hit := func() int {
		req := httptest.NewRequest(http.MethodGet, "/limited", nil)
		req.RemoteAddr = "203.0.113.7:1234"
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		return rec.Code
	}

	for i := 0; i < 3; i++ {
		if code := hit(); code != http.StatusOK {
			t.Fatalf("request %d: expected 200, got %d", i+1, code)
		}
	}
	if code := hit(); code != http.StatusTooManyRequests {
		t.Fatalf("4th request must be limited, got %d", code)
	}

	// Another IP is unaffected.
	req := httptest.NewRequest(http.MethodGet, "/limited", nil)
	req.RemoteAddr = "198.51.100.9:1234"
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("other IP must pass, got %d", rec.Code)
	}
}
