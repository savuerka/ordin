# ORDIN

Минималистичный Laravel-like фреймворк на Go: роутинг, middleware, PostgreSQL, auth/authz, views и интеграционные сервисы.

📚 **Документация:** https://savuerka.github.io/ordin/  
📦 **Go API:** https://pkg.go.dev/github.com/savuerka/ordin

> ORDIN развивается до v1: проверяйте migration notes перед обновлением minor-версии.

## Возможности

- `GET`, `POST`, `PUT`, `PATCH`, `DELETE`
- параметры маршрутов: `/users/{id}`
- группы маршрутов: callback-style `Group` и fluent-style `Route`
- global и route-level middleware
- `Context`: `Param`, `ParamInt`, `Query`, `BindJSON`, `Ctx`, `JSON`, `Text`
- короткие ответы: `OK`, `Created`, `BadRequest`, `Unauthorized`, `Forbidden`, `NotFound`, `NoContent`
- PostgreSQL через `pgx` stdlib
- query builder: `Table`, `Where`, `OrderBy`, `Limit`, `Get`, `First`, `Insert`, `Update`, `Delete`
- generic typed query: `ordin.Query[T](db, "table").All(ctx)`
- CRUD routes через `Resource`
- простые SQL-миграции из папки
- HTML views через `c.View(...)`
- Blade-like шаблоны `.ordin.html`: `@extends`, `@section`, `@yield`, `@include`, `@if`, `@foreach`, `{{ value }}`
- S3-compatible storage: MinIO, SeaweedFS S3, AWS S3 и похожие backend-ы
- RabbitMQ queue backend через AMQP 0.9.1
- Redis cache/client abstraction
- SFTP upload transport с SHA-256 checksum verification после загрузки
- in-process scheduler для периодических задач
- sequential pipelines для задач отгрузки файлов, ETL и фоновых workflow
- auth: bcrypt, сессии в БД с ротацией токенов, middleware `Required`/`Optional`
- authz: композируемые политики доступа, проверка одним SQL-запросом
- presigned PUT: прямая загрузка клиент → S3 без проксирования
- валидация структур, CSRF, rate limit по IP (Redis), security-заголовки
- graceful shutdown с закрытием сервисов, request-id + структурные логи (slog)

## Подключение

Требуется Go **1.26.11+**.

```bash
go get github.com/savuerka/ordin
```

Новый короткий импорт:

```go
import "github.com/savuerka/ordin"
```

Старый импорт продолжает работать:

```go
import "github.com/savuerka/ordin/framework"
```

## Минимальный сервер

```go
package main

import "github.com/savuerka/ordin"

func main() {
    app := ordin.New(ordin.Dev())

    app.Get("/", ordin.Text("Hello"))

    app.Get("/users/{id}", func(c *ordin.Context) error {
        return c.OK(map[string]string{"id": c.Param("id")})
    })

    _ = app.Run()
}
```

`Run()` без аргументов слушает `:8080`. Можно передать адрес явно:

```go
_ = app.Run(":3000")
```

## Middleware

```go
func Auth() ordin.Middleware {
    return func(next ordin.HandlerFunc) ordin.HandlerFunc {
        return func(c *ordin.Context) error {
            if c.Header("Authorization") == "" {
                return c.Unauthorized("unauthorized")
            }
            return next(c)
        }
    }
}

admin := app.Route("/admin", Auth())
admin.Get("/dashboard", Dashboard)
```

Callback-style группы тоже поддерживаются:

```go
app.Group("/admin", func(r *ordin.Router) {
    r.Get("/dashboard", Dashboard)
}, Auth())
```

## Resource routes

```go
api := app.Route("/api")
api.Resource("/users", ordin.Resource{
    Index: users.Index,
    Show:  users.Show,
    Store: users.Store,
})
```

Это зарегистрирует:

```text
GET  /api/users
GET  /api/users/{id}
POST /api/users
```

Если указать `Update` и `Delete`, будут добавлены:

```text
PUT    /api/users/{id}
DELETE /api/users/{id}
```


## Views / Blade-like templates

ORDIN умеет рендерить обычные Go `html/template` файлы и Blade-like файлы с расширением `.ordin.html`.

Подключение:

```go
app := ordin.New(
    ordin.Dev(),
    ordin.WithViews("resources/views"),
)
```

Роут:

```go
app.Get("/", func(c *ordin.Context) error {
    return c.View("welcome", ordin.Data{
        "title": "ORDIN",
        "user": user,
    })
})
```

Шаблон `resources/views/welcome.ordin.html`:

```blade
@extends("layouts.app")

@section("title")
    {{ title }}
@endsection

@section("content")
    <h1>Hello, {{ user.Name }}</h1>

    @if user.IsAdmin
        <p>Admin mode</p>
    @else
        <p>User mode</p>
    @endif
@endsection
```

Layout `resources/views/layouts/app.ordin.html`:

```blade
<!doctype html>
<html>
<head>
    <title>@yield("title")</title>
</head>
<body>
    @include("partials.nav")

    <main>
        @yield("content")
    </main>
</body>
</html>
```

Поддерживается:

```blade
{{ value }}              # escaped output
{!! trustedHTML !!}      # raw HTML, использовать аккуратно
@extends("layouts.app")
@section("content") ... @endsection
@yield("content")
@include("partials.nav")
@if condition ... @else ... @endif
@foreach items as item ... @endforeach
```

Внутри это компилируется в `html/template`, поэтому обычный `{{ value }}` экранируется безопасно по умолчанию.

## Storage: MinIO / SeaweedFS / S3

ORDIN содержит небольшую абстракцию `Storage` и S3-compatible реализацию. Она подходит для MinIO, SeaweedFS S3 API, AWS S3, Garage и других совместимых backend-ов.

```go
storage := ordin.MustS3Storage(ordin.S3Config{
    Endpoint:        "localhost:9000",
    AccessKeyID:     "minioadmin",
    SecretAccessKey: "minioadmin",
    Bucket:          "ordin",
    Region:          "us-east-1",
    Secure:          false,
    CreateBucket:    true,
})

app := ordin.New(
    ordin.Dev(),
    ordin.WithStorage(storage),
)
```

В handler-е:

```go
app.Post("/upload", func(c *ordin.Context) error {
    file, header, err := c.Request.FormFile("file")
    if err != nil {
        return c.BadRequest(err.Error())
    }
    defer file.Close()

    key := "uploads/" + header.Filename
    if err := c.MustStorage().Put(c.Ctx(), key, file, header.Size, ordin.WithContentType(header.Header.Get("Content-Type"))); err != nil {
        return err
    }

    url, err := c.MustStorage().URL(c.Ctx(), key, 15*time.Minute)
    if err != nil {
        return err
    }

    return c.Created(ordin.Data{
        "key": key,
        "url": url,
    })
})
```

Можно читать конфигурацию из окружения:

```go
storage := ordin.MustS3Storage(ordin.S3ConfigFromEnv("S3"))
```

Для префикса `S3` используются переменные:

```text
S3_ENDPOINT=localhost:9000
S3_ACCESS_KEY_ID=minioadmin
S3_SECRET_ACCESS_KEY=minioadmin
S3_BUCKET=ordin
S3_REGION=us-east-1
S3_SECURE=false
S3_CREATE_BUCKET=true
```

Для SeaweedFS обычно достаточно поменять endpoint, например:

```text
S3_ENDPOINT=localhost:8333
```

В `examples/basic` storage включается явно через `S3_ENABLED=true`. Без этого demo-route `/demo/upload` вернёт `503`, чтобы приложение не падало, если MinIO/SeaweedFS не запущен.

## Queues: RabbitMQ

ORDIN содержит небольшую абстракцию `Queue` и RabbitMQ backend.

```go
queue := ordin.MustRabbitQueue(ordin.RabbitMQConfig{
    URL: "amqp://guest:guest@localhost:5672/",
})
defer queue.Close()

app := ordin.New(
    ordin.Dev(),
    ordin.WithQueue(queue),
)
```

Публикация job/message из handler-а:

```go
app.Post("/emails/welcome", func(c *ordin.Context) error {
    err := c.MustQueue().PublishJSON(c.Ctx(), "emails", ordin.Data{
        "type":  "welcome",
        "email": "user@example.com",
    })
    if err != nil {
        return err
    }

    return c.Created(ordin.Data{"queued": true})
})
```

Worker:

```go
func main() {
    queue := ordin.MustRabbitQueue(ordin.RabbitMQConfigFromEnv("RABBITMQ"))
    defer queue.Close()

    err := queue.Consume(context.Background(), "emails", func(ctx context.Context, job ordin.Job) error {
        var payload struct {
            Type  string `json:"type"`
            Email string `json:"email"`
        }

        if err := job.DecodeJSON(&payload); err != nil {
            return err
        }

        // send email, generate report, resize image, etc.
        return nil
    }, ordin.WithPrefetch(5))

    if err != nil {
        panic(err)
    }
}
```

Переменная окружения по умолчанию:

```text
RABBITMQ_URL=amqp://guest:guest@localhost:5672/
```

В `examples/basic` очередь включается явно через `RABBITMQ_ENABLED=true`. Без этого demo-route `/demo/jobs/welcome` вернёт `503`, чтобы базовый пример запускался без RabbitMQ.



## Redis cache

ORDIN содержит небольшую `Cache`-абстракцию и Redis backend через `github.com/redis/go-redis/v9`.

```go
cache := ordin.MustRedisCache(ordin.RedisConfig{
    Addr:   "localhost:6379",
    DB:     0,
    Prefix: "ordin:",
})
defer cache.Close()

app := ordin.New(
    ordin.Dev(),
    ordin.WithRedis(cache),
)
```

В handler-е:

```go
app.Post("/cache", func(c *ordin.Context) error {
    if err := c.MustCache().Set(c.Ctx(), "demo:key", "value", 5*time.Minute); err != nil {
        return err
    }

    value, err := c.MustCache().Get(c.Ctx(), "demo:key")
    if err != nil {
        return err
    }

    return c.OK(ordin.Data{"value": value})
})
```

Можно получить низкоуровневый go-redis client:

```go
client := c.MustRedis().Client()
```

Переменные окружения:

```text
REDIS_ADDR=localhost:6379
REDIS_USERNAME=
REDIS_PASSWORD=
REDIS_DB=0
REDIS_PREFIX=ordin:
REDIS_TLS=false
```

В `examples/basic` Redis включается явно через `REDIS_ENABLED=true`.

## SFTP file transport с checksum verification

SFTP-слой нужен для отгрузки файлов на удалённый хост. После загрузки ORDIN по умолчанию перечитывает удалённый файл и сравнивает SHA-256 контрольную сумму.

```go
sftpClient := ordin.MustSFTPClient(ordin.SFTPConfig{
    Host:                  "localhost",
    Port:                  2222,
    Username:              "ordin",
    Password:              "ordin",
    InsecureIgnoreHostKey: true, // только для локальной разработки
})
defer sftpClient.Close()

app := ordin.New(
    ordin.Dev(),
    ordin.WithSFTP(sftpClient),
)
```

Загрузка файла:

```go
result, err := c.MustSFTP().Upload(
    c.Ctx(),
    "/tmp/report.csv",
    "/upload/reports/report.csv",
    ordin.WithSFTPMkdirAll(),
)
if err != nil {
    return err
}

return c.Created(result)
```

`result.Verified == true` означает, что remote SHA-256 совпал с локальным SHA-256.

Для production лучше использовать `SFTP_KNOWN_HOSTS_PATH`, а не `SFTP_INSECURE_IGNORE_HOST_KEY=true`.

Переменные окружения:

```text
SFTP_HOST=localhost
SFTP_PORT=2222
SFTP_USERNAME=ordin
SFTP_PASSWORD=ordin
SFTP_PRIVATE_KEY_PATH=
SFTP_PRIVATE_KEY_PASSPHRASE=
SFTP_KNOWN_HOSTS_PATH=
SFTP_INSECURE_IGNORE_HOST_KEY=false
SFTP_TIMEOUT=15s
```

В `examples/basic` SFTP включается явно через `SFTP_ENABLED=true`.

## Scheduler

Scheduler — это in-process планировщик. Он хорош для одного worker-процесса, cron-like задач разработки, регулярных отгрузок и maintenance job-ов. В нескольких репликах лучше запускать scheduler только в отдельном worker-е или защищать задачи distributed lock-ом через Redis.

```go
scheduler := ordin.NewScheduler()

scheduler.Every("ship-files", 5*time.Minute, func(ctx context.Context) error {
    // найти файлы, собрать pipeline, отгрузить
    return nil
}, ordin.RunImmediately(), ordin.WithScheduleTimeout(2*time.Minute))

_, err := scheduler.DailyAt("daily-report", "02:30", func(ctx context.Context) error {
    // daily task
    return nil
})
if err != nil {
    panic(err)
}

go func() {
    _ = scheduler.Start(context.Background())
}()

app := ordin.New(
    ordin.Dev(),
    ordin.WithScheduler(scheduler),
)
```

В handler-е можно посмотреть зарегистрированные задачи:

```go
for _, job := range c.MustScheduler().Jobs() {
    fmt.Println(job.Name, job.LastError())
}
```

## Pipelines

Pipeline — это последовательное выполнение шагов с общим `PipelineContext`, retry, timeout и возможностью продолжить выполнение при ошибке отдельного шага.

```go
pipeline := ordin.NewPipeline("file-shipment").
    Use("prepare", func(pc *ordin.PipelineContext) error {
        pc.Set("local_path", "/tmp/report.csv")
        pc.Set("remote_path", "/upload/reports/report.csv")
        return nil
    }).
    Use("upload-sftp", func(pc *ordin.PipelineContext) error {
        result, err := sftpClient.Upload(pc, pc.String("local_path"), pc.String("remote_path"))
        if err != nil {
            return err
        }
        pc.Set("upload", result)
        return nil
    }, ordin.WithStepRetries(2, time.Second), ordin.WithStepTimeout(30*time.Second)).
    Use("publish-event", func(pc *ordin.PipelineContext) error {
        return queue.PublishJSON(pc, "shipments", ordin.Data{
            "type":        "file.shipped",
            "remote_path": pc.String("remote_path"),
        })
    }, ordin.ContinueOnStepError())

result, err := pipeline.Run(context.Background(), ordin.Data{})
if err != nil {
    panic(err)
}

fmt.Println(result.Events)
```

Это основной механизм, через который удобно собирать задачи отгрузки файлов: validate → prepare → upload SFTP/S3 → verify checksum → publish event → cleanup.


## PostgreSQL ORM/query builder

```go
db, err := ordin.ConnectPostgres("postgres://postgres:postgres@localhost:5432/app?sslmode=disable")
if err != nil {
    panic(err)
}
defer db.Close()

type User struct {
    ID    int    `db:"id,omitempty" json:"id"`
    Name  string `db:"name" json:"name"`
    Email string `db:"email" json:"email"`
}

var users []User
err = db.Table("users").Where("email LIKE ?", "%@test.com").OrderBy("id DESC").Get(ctx, &users)

var user User
err = db.Table("users").Where("id = ?", 1).First(ctx, &user)

err = db.Table("users").Insert(ctx, User{Name: "Alex", Email: "alex@test.com"})
err = db.Table("users").Where("id = ?", 1).Update(ctx, map[string]any{"name": "Alex Updated"})
err = db.Table("users").Where("id = ?", 1).Delete(ctx)
```

## Typed query

```go
users, err := ordin.Query[User](db, "users").
    Where("email LIKE ?", "%@test.com").
    OrderBy("id DESC").
    All(ctx)

user, err := ordin.Query[User](db, "users").
    Where("id = ?", 1).
    First(ctx)
```

## Context helpers

```go
func Show(c *ordin.Context) error {
    id, err := c.ParamInt("id")
    if err != nil {
        return c.BadRequest("invalid id")
    }

    return c.OK(map[string]any{"id": id})
}
```

Generic bind:

```go
user, err := ordin.Bind[User](c)
if err != nil {
    return c.BadRequest(err.Error())
}
```

## Обработка ошибок

ORDIN разделяет ошибки на **public** (клиент видит сообщение и код) и
**internal** (клиент получает generic-ответ, причина уходит в лог).
Все ошибки отдаются единым envelope:

```json
{ "error": "invalid email", "code": "unprocessable_entity", "request_id": "a1b2...", "field": "email" }
```

```go
// Public: клиент получает {"error": "invalid id", "code": "bad_request"}
return ordin.Public("invalid id", ordin.CodeBadRequest)

// Internal: клиент получает {"error": "internal server error", "code": "internal_error"},
// а текст ошибки БД — только в лог (со stack trace и request-id для паник)
return c.Error(ordin.Internal(fmt.Errorf("pgx: %w", cause)))

// Детали для клиента
return ordin.Public("email is taken", ordin.CodeConflict).With("field", "email")
```

Короткие ответы контекста принимают и строки (всегда public, код из имени
метода), и ошибки:

```go
return c.BadRequest("invalid id")   // 400 bad_request
return c.BadRequest(err)            // *HTTPError — как задано; validate-ошибка → 422;
                                    // любая другая ошибка → 500 internal_error
return c.Conflict("email is taken") // 409 conflict
```

Коды: `bad_request`, `unauthorized`, `forbidden`, `not_found`, `conflict`,
`unprocessable_entity`, `internal_error`, `service_unavailable`,
`too_many_requests`, `method_not_allowed`.

Ошибки валидации (`c.Validate`) автоматически превращаются в 422 с картой полей:

```json
{ "error": "validation failed", "code": "unprocessable_entity", "fields": { "Email": "email", "Name": "min=2" } }
```

Panic recovery включён по умолчанию в `ordin.New()`: паника в handler
превращается в 500 `internal_error`, стектрейс и request-id пишутся в лог,
соединение не рвётся. Отключение — `ordin.WithoutRecover()`.

> **Миграция с v0.2.x**: сигнатуры `c.BadRequest`/`c.Unauthorized`/... изменились
> с `string` на `any`, `c.Error(code, msg)` заменён на `c.Error(err)`.
> Строковые вызовы работают как раньше; для кастомных статусов используйте
> `c.Error(ordin.Public("msg", ordin.CodeServiceUnavailable))`.

## Миграции

Файлы миграций лежат в папке, например:

```text
migrations/
  001_create_users.sql
  002_create_posts.sql
```

Запуск:

```go
err := ordin.NewMigrator(db).Run(context.Background(), "migrations")
```

Или коротко:

```go
ordin.MustMigrate(db, "migrations")
```

## Presigned PUT: прямая загрузка клиент → S3

Большие файлы не обязаны проходить через приложение. Двухшаговый сценарий:

```go
// Шаг 1: сервер выдаёт presigned PUT URL
app.Post("/uploads/presign", func(c *ordin.Context) error {
    key := "uploads/" + uuid.NewString() + ".zip"
    url, err := c.MustStorage().(*ordin.S3Storage).PresignPut(
        c.Ctx(), key, 15*time.Minute,
        ordin.WithContentType("application/zip"), // клиент ОБЯЗАН прислать тот же Content-Type
    )
    if err != nil {
        return err
    }
    return c.OK(map[string]string{"key": key, "url": url})
})

// Клиент делает PUT напрямую в S3: PUT <url> с телом файла.

// Шаг 2: сервер проверяет и регистрирует объект
app.Post("/uploads/complete", func(c *ordin.Context) error {
    // storage.Exists(ctx, key) / storage.URL(ctx, key, time.Hour) ...
    return c.NoContent()
})
```

## Auth: регистрация, сессии, middleware

Пакет `auth` — сессионная аутентификация «как в Laravel»: bcrypt-пароли, сессии
в БД (только SHA-256 хеш токена), httpOnly + SameSite=Lax cookie, ротация
токена при каждом запросе, скользящий TTL.

```go
app := ordin.New(ordin.Dev(), ordin.WithAuth(db))
auth.MustMigrate(db) // создаёт таблицы users и sessions (идемпотентно)

app.Post("/register", auth.RegisterHandler)
app.Post("/login", auth.LoginHandler)
app.Post("/logout", auth.LogoutHandler, auth.Required())

api := app.Route("/api", auth.Required())
api.Get("/me", func(c *ordin.Context) error {
    return c.OK(auth.CurrentUser(c)) // пароль никогда не попадает в JSON
})

// Optional(): анонимы проходят, но авторизованный пользователь доступен:
app.Get("/feed", feedHandler, auth.Optional())
```

## Безопасность: валидация, CSRF, rate limit, заголовки

```go
import (
    "github.com/savuerka/ordin/auth"
    "github.com/savuerka/ordin/ratelimit"
    "github.com/savuerka/ordin/secure"
    "github.com/savuerka/ordin/validate"
)

// Валидация структур
user, err := ordin.Bind[User](c)
if err := c.Validate(user, validate.Rules{
    "Email": "required,email",
    "Name":  "required,min=2,max=64",
}); err != nil {
    return c.BadRequest(err.Error())
}

// CSRF (double-submit cookie) поверх сессий
app.Use(auth.CSRF())

// Rate limit по IP поверх Redis (атомарный INCR+EXPIRE)
app.Post("/login", auth.LoginHandler, ratelimit.PerIP(redis, 5, time.Minute))

// Security-заголовки: nosniff, X-Frame-Options, CSP, опционально HSTS
app.Use(secure.Headers())
```

## Authz: политики доступа одним SQL-запросом

```go
import "github.com/savuerka/ordin/authz"

policy := authz.New("view-document").
    Allow(authz.Public("documents", "is_public")).                       // только строка с is_public=true
    Allow(authz.Owner("documents", "owner_id")).                         // владелец
    Allow(authz.Member("document_members", "document_id", "user_id")).   // участник
    Allow(authz.GroupMember("document_groups", "document_id", "group_id")) // через группу

// Все условия проверяются одним SQL (UNION), без N запросов.
// Аноним проходит только если resource удовлетворяет authz.Public(...), иначе 401/403.
app.Get("/documents/{id}", authz.Require(db, policy), ShowDocument)
```

## Graceful shutdown

`app.Run()` ловит SIGINT/SIGTERM, дожидается завершения принятых запросов
(по умолчанию 10s, настраивается `ordin.WithShutdownTimeout`), затем закрывает
сервисы, зарегистрированные через `WithQueue`/`WithCache`/`WithSFTP`/
`WithCloser`, в обратном порядке регистрации. HTTP-сервер стартует с
безопасными таймаутами (ReadHeader/Read/Write/Idle).

## Запуск примера

```bash
cd examples/basic
docker compose up -d
go mod tidy
go run .
```

Проверка:

```bash
curl http://localhost:8080/

curl -X POST http://localhost:8080/api/users \
  -H 'Content-Type: application/json' \
  -d '{"name":"Alex","email":"alex@test.com"}'

curl http://localhost:8080/api/users
```


Дополнительные demo endpoints при включённых сервисах:

```bash
curl -X POST 'http://localhost:8080/demo/cache?key=hello&value=world'

curl -F file=@README.md http://localhost:8080/demo/sftp/upload

curl http://localhost:8080/demo/scheduler/jobs

curl -F file=@README.md http://localhost:8080/demo/pipelines/shipment
```
