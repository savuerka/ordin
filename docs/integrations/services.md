# RabbitMQ, SFTP, scheduler и pipelines

## RabbitMQ

```go
queue := ordin.MustRabbitQueue(ordin.RabbitMQConfigFromEnv("RABBITMQ"))
app := ordin.New(ordin.WithQueue(queue))

err := queue.PublishJSON(ctx, "emails", payload)
err = queue.Consume(ctx, "emails", func(ctx context.Context, job ordin.Job) error {
    var payload EmailJob
    if err := job.DecodeJSON(&payload); err != nil {
        return err
    }
    return sendEmail(ctx, payload)
})
```

Для финансово критичных сообщений учитывайте, что текущий backend пока не
включает publisher confirms/reconnect policy автоматически.

## SFTP

```go
client := ordin.MustSFTPClient(ordin.SFTPConfigFromEnv("SFTP"))
result, err := client.Upload(ctx, localPath, "/incoming/file.zip",
    ordin.WithSFTPMkdirAll(),
    ordin.WithSFTPMode(0o640),
)
```

Host key verification обязательна, если явно не включён небезопасный режим.
После upload по умолчанию выполняется SHA-256 verification.

## Scheduler

```go
scheduler := ordin.NewScheduler()
scheduler.Every("cleanup", time.Hour, cleanup, ordin.Singleton())
go scheduler.Start(ctx)
```

Scheduler in-process: в нескольких replicas запускайте его только в одном
worker либо используйте distributed lock.

## Pipelines

```go
pipeline := ordin.NewPipeline("shipment").
    Use("prepare", prepare).
    Use("upload", upload,
        ordin.WithStepRetries(3, time.Second),
        ordin.WithStepTimeout(time.Minute),
    )

result, err := pipeline.Run(ctx, ordin.Data{"file": path})
```

Каждая попытка записывается в `PipelineContext.Events`.
