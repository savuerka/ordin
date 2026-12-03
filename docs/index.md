# ORDIN

**ORDIN** — компактный Laravel-like фреймворк для Go поверх стандартного `net/http`.
Он объединяет роутинг, middleware, PostgreSQL query builder, HTML views, сессионную
authentication, authorization policies и интеграции с S3, Redis, RabbitMQ и SFTP.

[Начать работу](getting-started.md){ .md-button .md-button--primary }
[GitHub](https://github.com/savuerka/ordin){ .md-button }

## Основные возможности

- маршруты `GET/POST/PUT/PATCH/DELETE`, группы и параметры `{id}`;
- единый `Context` с JSON/text/view responses;
- безопасный error envelope: `error`, `code`, `request_id`;
- PostgreSQL query builder, typed repositories и миграции;
- bcrypt-пароли и database-backed sessions;
- authz-политики `Public`, `Owner`, `Member`, `GroupMember` одним SQL-запросом;
- CSRF, Redis rate limiting и security headers;
- S3-compatible storage и presigned PUT;
- RabbitMQ, Redis, SFTP, scheduler и pipelines;
- graceful shutdown, request-id и `log/slog`;
- unit, race и Docker integration tests.

## Минимальный пример

```go
package main

import (
    "github.com/savuerka/ordin"
)

func main() {
    app := ordin.New(ordin.Dev())

    app.Get("/", func(c *ordin.Context) error {
        return c.OK(ordin.Data{"message": "Hello from ORDIN"})
    })

    if err := app.Run(":8080"); err != nil {
        panic(err)
    }
}
```

```bash
go run .
curl http://localhost:8080/
```

## Когда ORDIN подходит

ORDIN удобен для небольших и средних API, внутренних сервисов, CRUD-приложений,
интеграционных сервисов и проектов, где нужен единый набор простых primitives без
крупной dependency-injection платформы.

## Когда выбрать другое решение

- если нужен зрелый ORM со сложным change tracking;
- если требуется полностью совместимая реализация Laravel;
- если API и экосистема должны быть стабильны на уровне `v1` уже сегодня;
- если критична производительность radix-tree router на десятках тысяч маршрутов;
- если нужен распределённый scheduler/workflow engine — используйте Temporal,
  Asynq или отдельную очередь задач.
