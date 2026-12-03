# Middleware

Middleware имеет тип:

```go
type Middleware func(HandlerFunc) HandlerFunc
```

Пример:

```go
func RequireHeader(name string) ordin.Middleware {
    return func(next ordin.HandlerFunc) ordin.HandlerFunc {
        return func(c *ordin.Context) error {
            if c.Header(name) == "" {
                return c.Unauthorized("missing header")
            }
            return next(c)
        }
    }
}
```

## Global и route-level

```go
app := ordin.New(
    ordin.WithMiddleware(
        ordin.RequestID(),
        ordin.Logger(),
        secure.Headers(),
    ),
)

app.Get("/private", handler, auth.Required())
```

Рекомендуется регистрировать global middleware в `ordin.New(...)` до маршрутов.
Global middleware также обрабатывает framework-generated 404/405 responses.

## Встроенные middleware

- `ordin.Recover()` — panic → `500 internal_error`; включён по умолчанию;
- `ordin.RequestID()` — принимает или генерирует `X-Request-ID`;
- `ordin.Logger()` — пишет method/path/status/duration/request-id через `slog`;
- `auth.Required()` / `auth.Optional()`;
- `auth.CSRF()`;
- `secure.Headers()`;
- `ratelimit.PerIP(...)`.

## ResponseWriter

ORDIN отслеживает status code для логов. Для современных streaming APIs можно
использовать `http.NewResponseController(c.Writer)`. Если сторонняя WebSocket
библиотека напрямую требует `http.Hijacker`, проверьте её совместимость с
wrapped `ResponseWriter`.
