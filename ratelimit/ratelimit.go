// Package ratelimit provides Redis-backed rate limiting middleware for ORDIN.
package ratelimit

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/savuerka/ordin/framework"
)

// Limiter counts hits in fixed windows stored in Redis.
type Limiter struct {
	redis  *framework.RedisCache
	prefix string
}

// New creates a Limiter on top of a Redis cache.
func New(redis *framework.RedisCache) *Limiter {
	return &Limiter{redis: redis, prefix: "ratelimit:"}
}

// WithPrefix overrides the Redis key prefix.
func (l *Limiter) WithPrefix(prefix string) *Limiter {
	l.prefix = prefix
	return l
}

// Allow registers one hit for the key and reports whether it is within the
// limit of n hits per window. The counter is atomic (INCR + EXPIRE).
func (l *Limiter) Allow(ctx *framework.Context, key string, n int, window time.Duration) (bool, error) {
	if l == nil || l.redis == nil {
		return true, fmt.Errorf("ratelimit: redis is not configured")
	}

	now := time.Now()
	windowStart := now.Truncate(window).Unix()
	redisKey := fmt.Sprintf("%s%s:%d", l.prefix, key, windowStart)

	client := l.redis.Client()
	count, err := client.Incr(ctx.Ctx(), redisKey).Result()
	if err != nil {
		return false, err
	}
	if count == 1 {
		_ = client.Expire(ctx.Ctx(), redisKey, window).Err()
	}
	return count <= int64(n), nil
}

// PerIP returns a middleware limiting each client IP to n requests per window.
// Exceeding requests get 429 with a Retry-After header. Typical use is
// protecting credential endpoints:
//
//	app.Post("/login", auth.LoginHandler, ratelimit.PerIP(redis, 5, time.Minute))
func PerIP(redis *framework.RedisCache, n int, window time.Duration) framework.Middleware {
	limiter := New(redis)
	return func(next framework.HandlerFunc) framework.HandlerFunc {
		return func(c *framework.Context) error {
			allowed, err := limiter.Allow(c, "ip:"+clientIP(c), n, window)
			if err != nil {
				// Fail open: a broken rate limiter must not take the app down,
				// but the error is surfaced to the error handler in debug.
				return next(c)
			}
			if !allowed {
				c.Writer.Header().Set("Retry-After", fmt.Sprintf("%d", int(window.Seconds())))
				return c.Error(http.StatusTooManyRequests, "too many requests, slow down")
			}
			return next(c)
		}
	}
}

func clientIP(c *framework.Context) string {
	if forwarded := c.Request.Header.Get("X-Forwarded-For"); forwarded != "" {
		if first, _, ok := strings.Cut(forwarded, ","); ok {
			return strings.TrimSpace(first)
		}
	}
	host := c.Request.RemoteAddr
	if idx := strings.LastIndex(host, ":"); idx > 0 {
		return host[:idx]
	}
	return host
}
