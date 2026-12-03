# Auth и сессии

## Подключение

```go
import "github.com/savuerka/ordin/auth"

auth.MustMigrate(db)

app := ordin.New(
    ordin.WithAuth(db,
        auth.WithSecureCookie(),
        auth.WithSessionTTL(30*24*time.Hour),
        auth.WithTokenGracePeriod(30*time.Second),
    ),
)
```

Auth использует bcrypt и хранит в БД только SHA-256 hash session token.
При ротации старый token hash остаётся валиден короткий grace period (30 секунд
по умолчанию), поэтому параллельные browser requests не выбивают друг друга.
Session cookie: `HttpOnly`, `SameSite=Lax`, path `/`; в production включайте
`Secure`.

## Готовые handlers

```go
app.Post("/register", auth.RegisterHandler)
app.Post("/login", auth.LoginHandler)
app.Post("/logout", auth.LogoutHandler, auth.Required())

api := app.Route("/api", auth.Required())
api.Get("/me", func(c *ordin.Context) error {
    return c.OK(auth.CurrentUser(c))
})
```

`auth.Optional()` пропускает anonymous request, но помещает пользователя в
Context при валидной сессии.

## Ошибки backend

Middleware использует `AuthenticateE`: отсутствующая/просроченная сессия даёт
401, а отказ PostgreSQL — 500 internal error. Backend outage не маскируется под
«не авторизован».

Для собственного Store реализуйте интерфейс `auth.Store`.

## Proxy headers

По умолчанию session audit IP берётся только из `RemoteAddr`. Если trusted
reverse proxy перезаписывает `X-Forwarded-For`, включите явно:

```go
auth.WithTrustedProxyHeaders()
```

Не включайте эту опцию при прямом доступе клиентов к приложению.
