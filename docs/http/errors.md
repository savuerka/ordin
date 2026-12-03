# Обработка ошибок

ORDIN разделяет публичное сообщение и внутреннюю причину.

## Public error

```go
return ordin.Public("invalid id", ordin.CodeBadRequest)

return ordin.Public("email is taken", ordin.CodeConflict).
    With("field", "email")
```

Клиент получает:

```json
{
  "error": "email is taken",
  "code": "conflict",
  "field": "email",
  "request_id": "ad8f..."
}
```

## Internal error

```go
return ordin.Internal(fmt.Errorf("load user: %w", err))
```

Клиент всегда видит только:

```json
{
  "error": "internal server error",
  "code": "internal_error",
  "request_id": "ad8f..."
}
```

Cause и stack trace записываются через `slog`, но не попадают в HTTP response —
в том числе при `ordin.Dev()`.

## Context helpers

```go
return c.BadRequest("invalid id")
return c.Unauthorized("login required")
return c.Forbidden("access denied")
return c.NotFound("user not found")
return c.Conflict("email exists")
return c.UnprocessableEntity(validationErr)
return c.TooManyRequests("slow down")
```

Обычный `error`, переданный в helper, считается internal. `*HTTPError` сохраняет
свой status/code/details. `*ValidationError` автоматически становится 422.

## Коды

| Code | HTTP |
|---|---:|
| `bad_request` | 400 |
| `unauthorized` | 401 |
| `forbidden` | 403 |
| `not_found` | 404 |
| `method_not_allowed` | 405 |
| `conflict` | 409 |
| `unprocessable_entity` | 422 |
| `too_many_requests` | 429 |
| `internal_error` | 500 |
| `service_unavailable` | 503 |

Ключи `error`, `code`, `request_id` зарезервированы и не могут быть заменены
через `.With(...)`.
