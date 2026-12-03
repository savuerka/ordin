# Начало работы

## Требования

- Go **1.26.11+**;
- PostgreSQL для DB/auth/migrations;
- опционально Docker для integration services.

## Установка

```bash
go mod init example.com/myapp
go get github.com/savuerka/ordin@latest
```

## Приложение

```go
package main

import (
    "log"

    "github.com/savuerka/ordin"
)

func main() {
    app := ordin.New(
        ordin.Dev(),
        ordin.WithShutdownTimeout(15*time.Second),
    )

    app.Get("/health", ordin.JSON(ordin.Data{"status": "ok"}))

    if err := app.Run(":8080"); err != nil {
        log.Fatal(err)
    }
}
```

`ordin.Dev()` включает request-id и structured request logging. Panic recovery
включён по умолчанию во всех окружениях; отключение — `ordin.WithoutRecover()`.

## Подключение PostgreSQL

```go
db := ordin.MustPostgres(os.Getenv("DATABASE_URL"))
defer db.Close()

app := ordin.New(
    ordin.Dev(),
    ordin.WithCloser(db),
)
```

Ресурсы, добавленные через `WithCloser`, закрываются при graceful shutdown в
обратном порядке регистрации.

## Docker-сервисы проекта

Репозиторий содержит `docker-compose.yml` с PostgreSQL, Redis и S3-compatible
SeaweedFS:

```bash
docker compose up -d --wait
go test -race -tags integration ./...
```

## Production checklist

1. Не используйте `ordin.Dev()` только ради логов — настройте собственный `slog.Handler`.
2. Включите `auth.WithSecureCookie()` при HTTPS.
3. Не доверяйте `X-Forwarded-For`, пока явно не настроен trusted proxy.
4. Храните DSN и credentials только в secrets/environment.
5. Запускайте `govulncheck ./...` и integration tests перед релизом.
