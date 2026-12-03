# Authz-политики

Authz объединяет условия через `OR` и проверяет их одним SQL-запросом.

```go
policy := authz.New("view-document").
    Allow(authz.Public("documents", "is_public")).
    Allow(authz.Owner("documents", "owner_id")).
    Allow(authz.Member("document_members", "document_id", "user_id")).
    Allow(authz.GroupMember("document_groups", "document_id", "group_id"))

app.Get("/documents/{id}", showDocument,
    auth.Optional(),
    authz.Require(db, policy),
)
```

## Public resource

`Public` обязательно проверяет строку ресурса:

```go
authz.Public("documents", "is_public")
// SELECT 1 FROM documents WHERE id = $1 AND is_public = TRUE
```

Для нестандартного id column:

```go
authz.Public("documents", "document_id", "is_public")
```

!!! danger
    `Public()` без таблицы больше не разрешает доступ и считается ошибкой
    конфигурации. Это fail-closed поведение исправляет прежний сценарий, при
    котором любой ресурс становился публичным.

Если route действительно открыт без проверки ресурса, используйте явно:

```go
authz.Everyone()
```

## Остальные условия

```go
authz.Owner("documents", "owner_id")
authz.Member("document_members", "document_id", "user_id")
authz.GroupMember("document_groups", "document_id", "group_id")
```

`GroupMember` использует conventional таблицу `group_members(group_id,user_id)`.
Для другой схемы доступен `GroupMemberVia`.

Anonymous request без Public/Everyone получает 401; authenticated пользователь
без доступа — 403.
