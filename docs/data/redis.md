# Redis

```go
redisCache := ordin.MustRedisCache(ordin.RedisConfigFromEnv("REDIS"))
app := ordin.New(ordin.WithRedis(redisCache))
```

Переменные: `REDIS_ADDR`, `REDIS_USERNAME`, `REDIS_PASSWORD`, `REDIS_DB`,
`REDIS_PREFIX`, `REDIS_TLS` и timeout settings.

## Cache API

```go
err := cache.Set(ctx, "user:42", jsonBytes, 10*time.Minute)
value, err := cache.GetBytes(ctx, "user:42")
if errors.Is(err, ordin.ErrCacheMiss) {
    // load source
}

exists, err := cache.Exists(ctx, "user:42")
err = cache.Delete(ctx, "user:42")
```

## Remember

```go
value, err := cache.RememberBytes(ctx, "report", time.Minute, func(ctx context.Context) ([]byte, error) {
    return buildReport(ctx)
})
```

`RememberBytes` пока не защищает от cache stampede. Для дорогих вычислений
добавьте distributed lock или singleflight на уровне приложения.

Underlying клиент доступен через `redisCache.Client()`.
