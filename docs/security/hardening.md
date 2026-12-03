# CSRF, rate limit и заголовки

## CSRF

```go
app.Use(auth.CSRF(auth.WithSecureCSRFCookie()))
```

На GET/HEAD/OPTIONS middleware выдаёт cookie `ordin_csrf` и response header
`X-CSRF-Token`. Mutating requests должны вернуть то же значение в header.

## Rate limiting

```go
app.Post("/login", auth.LoginHandler,
    ratelimit.PerIP(redisCache, 5, time.Minute),
)
```

Counter обновляется атомарным Redis Lua script (`INCR` + `PEXPIRE`). При отказе
Redis limiter fail-open и пишет warning в `slog`.

По умолчанию `X-Forwarded-For` игнорируется во избежание spoofing. За trusted
reverse proxy:

```go
ratelimit.PerIP(redisCache, 5, time.Minute,
    ratelimit.TrustProxyHeaders(),
)
```

## Security headers

```go
app.Use(secure.Headers(
    secure.WithHSTS("max-age=31536000; includeSubDomains"),
))
```

Default headers:

- `X-Content-Type-Options: nosniff`;
- `X-Frame-Options: DENY`;
- `Referrer-Policy: strict-origin-when-cross-origin`;
- `Content-Security-Policy: default-src 'self'`.

HSTS включайте только после полноценного перехода домена на HTTPS.
