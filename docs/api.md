# API Reference

Полный Go API публикуется через pkg.go.dev:

- [github.com/savuerka/ordin](https://pkg.go.dev/github.com/savuerka/ordin)
- [auth](https://pkg.go.dev/github.com/savuerka/ordin/auth)
- [authz](https://pkg.go.dev/github.com/savuerka/ordin/authz)
- [ratelimit](https://pkg.go.dev/github.com/savuerka/ordin/ratelimit)
- [secure](https://pkg.go.dev/github.com/savuerka/ordin/secure)
- [validate](https://pkg.go.dev/github.com/savuerka/ordin/validate)

## Stable entry point

Прикладной код должен импортировать root package:

```go
import "github.com/savuerka/ordin"
```

Пакет `framework` содержит core implementation и пока является публичным из-за
архитектуры subpackages. Для лучшей semver-совместимости не используйте его
напрямую, кроме реализации расширений, где root aliases недостаточно.

## Source

Исходный код и issue tracker:
[github.com/savuerka/ordin](https://github.com/savuerka/ordin).
