// Package ratelimit provides Redis-backed rate limiting middleware for ORDIN.
package ratelimit

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	redis "github.com/redis/go-redis/v9"
	"github.com/savuerka/ordin/framework"
)

var fixedWindowScript = redis.NewScript(`
local current = redis.call('INCR', KEYS[1])
if current == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return current
`)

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
// limit of n hits per window. INCR and PEXPIRE run atomically in Redis through
// a Lua script, so a process crash cannot leave a permanent counter key.
func (l *Limiter) Allow(ctx *framework.Context, key string, n int, window time.Duration) (bool, error) {
	if l == nil || l.redis == nil || l.redis.Client() == nil {
		return false, errors.New("ratelimit: redis is not configured")
	}
	if n <= 0 {
		return false, errors.New("ratelimit: limit must be positive")
	}
	if window <= 0 {
		return false, errors.New("ratelimit: window must be positive")
	}

	now := time.Now()
	windowStart := now.Truncate(window).UnixNano()
	redisKey := fmt.Sprintf("%s%s:%d", l.prefix, key, windowStart)
	count, err := fixedWindowScript.Run(ctx.Ctx(), l.redis.Client(), []string{redisKey}, window.Milliseconds()).Int64()
	if err != nil {
		return false, err
	}
	return count <= int64(n), nil
}

// IPOptions configures the PerIP middleware.
type IPOptions struct {
	TrustProxyHeaders bool
}

// IPOption updates IPOptions.
type IPOption func(*IPOptions)

// TrustProxyHeaders makes PerIP use the first X-Forwarded-For value. Enable it
// only when the application is behind a trusted reverse proxy that overwrites
// this header; otherwise clients can spoof their IP address.
func TrustProxyHeaders() IPOption {
	return func(options *IPOptions) {
		options.TrustProxyHeaders = true
	}
}

// PerIP returns a middleware limiting each client IP to n requests per window.
// Exceeding requests get 429 with a Retry-After header. Redis failures fail
// open to preserve application availability and are logged through slog.
func PerIP(redisCache *framework.RedisCache, n int, window time.Duration, options ...IPOption) framework.Middleware {
	cfg := IPOptions{}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}
	limiter := New(redisCache)
	return func(next framework.HandlerFunc) framework.HandlerFunc {
		return func(c *framework.Context) error {
			allowed, err := limiter.Allow(c, "ip:"+clientIP(c, cfg.TrustProxyHeaders), n, window)
			if err != nil {
				slog.Warn("rate limiter unavailable; request allowed", "error", err, "path", c.Request.URL.Path)
				return next(c)
			}
			if !allowed {
				c.Writer.Header().Set("Retry-After", fmt.Sprintf("%d", int(window.Seconds())))
				return c.TooManyRequests("too many requests, slow down")
			}
			return next(c)
		}
	}
}

func clientIP(c *framework.Context, trustProxyHeaders bool) string {
	if trustProxyHeaders {
		if forwarded := c.Request.Header.Get("X-Forwarded-For"); forwarded != "" {
			first, _, _ := strings.Cut(forwarded, ",")
			if first = strings.TrimSpace(first); first != "" {
				return first
			}
		}
	}
	if host, _, err := net.SplitHostPort(c.Request.RemoteAddr); err == nil {
		return host
	}
	return c.Request.RemoteAddr
}
