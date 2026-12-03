# Эксплуатация

## Graceful shutdown

`app.Run()` обрабатывает SIGINT/SIGTERM, прекращает приём новых запросов,
ожидает active requests и закрывает registered closers в обратном порядке.

```go
app := ordin.New(
    ordin.WithShutdownTimeout(15*time.Second),
    ordin.WithCloser(db),
    ordin.WithRedis(redisCache),
    ordin.WithQueue(queue),
)
```

HTTP defaults: ReadHeader 10s, Read 30s, Write 60s, Idle 120s.

## Logging

```go
logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
    Level: slog.LevelInfo,
}))
slog.SetDefault(logger)
```

`ordin.RequestID()` принимает корректный входящий `X-Request-ID` или генерирует
новый. Error envelope и logs используют один request id.

## Health checks

Разделяйте:

- liveness — процесс работает;
- readiness — PostgreSQL/обязательные dependencies доступны.

Не включайте credentials или raw driver errors в health response.

## CI проекта

CI запускает:

- gofmt;
- go vet;
- staticcheck;
- govulncheck;
- unit tests с race detector;
- Docker integration tests с race detector;
- отдельный GitHub Pages deployment документации.

Локальная проверка:

```bash
gofmt -w .
go vet ./...
staticcheck ./...
govulncheck ./...
go test -race ./...
docker compose up -d --wait
go test -race -tags integration ./...
```
