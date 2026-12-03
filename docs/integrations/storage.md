# S3-compatible Storage

ORDIN работает с MinIO, SeaweedFS, AWS S3, Garage и совместимыми backend-ами.

```go
storage := ordin.MustS3Storage(ordin.S3ConfigFromEnv("S3"))
app := ordin.New(ordin.WithStorage(storage))
```

## Upload/download

```go
err := storage.PutBytes(ctx, "reports/a.json", data,
    ordin.WithContentType("application/json"),
    ordin.WithCacheControl("private, max-age=60"),
)

reader, err := storage.Get(ctx, key)
data, err := storage.GetBytes(ctx, key)
exists, err := storage.Exists(ctx, key)
err = storage.Delete(ctx, key)
```

Для крупных объектов используйте streaming `Get`, а не `GetBytes`, чтобы не
загружать весь объект в память.

## Presigned GET

```go
url, err := storage.URL(ctx, key, 15*time.Minute)
```

## Presigned PUT

```go
url, err := storage.PresignPut(ctx, key, 15*time.Minute,
    ordin.WithContentType("application/zip"),
)
```

Клиент выполняет PUT напрямую в S3. Если Content-Type включён в подпись, клиент
обязан отправить тот же header. После upload приложение обычно вызывает
`Exists/Stat`, проверяет бизнес-ограничения и сохраняет key в PostgreSQL.

Object keys нормализуются и не могут выходить через `../`.
