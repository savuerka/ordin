# Миграция версий

## Следующая версия после v0.3.0

### Authz Public

Небезопасный вариант:

```go
authz.Public()
```

нужно заменить на resource-aware condition:

```go
authz.Public("documents", "is_public")
```

Если доступ действительно unconditional:

```go
authz.Everyone()
```

### Query mutations

Update/Delete без WHERE теперь возвращают `ErrUnsafeMutation`:

```go
db.Table("sessions").AllowAll().Delete(ctx)
```

Используйте `AllowAll()` только для намеренной full-table операции.

### Proxy headers

`X-Forwarded-For` больше не считается доверенным автоматически. За trusted proxy
включите соответствующую option:

```go
auth.WithTrustedProxyHeaders()
ratelimit.TrustProxyHeaders()
```

### Go toolchain

Минимальная поддерживаемая версия повышена до Go 1.26; CI и security baseline
используют Go 1.26.11.

## v0.3.0

- `c.Error(status, message)` заменён на `c.Error(error)`;
- helpers принимают `any`;
- строки остаются public messages;
- обычный `error` становится `500 internal_error`;
- panic recovery включён по умолчанию.
