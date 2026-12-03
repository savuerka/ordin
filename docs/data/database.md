# PostgreSQL и Query Builder

## Подключение

```go
db, err := ordin.ConnectPostgres(os.Getenv("DATABASE_URL"))
if err != nil {
    return err
}
defer db.Close()
```

## Query Builder

```go
var users []User
err := db.Table("users").
    Select("id", "email", "created_at").
    Where("is_active = ?", true).
    OrderBy("created_at DESC").
    Limit(50).
    Get(ctx, &users)
```

`?` автоматически преобразуются в PostgreSQL placeholders `$1`, `$2`, ...,
не затрагивая quoted strings, comments и dollar-quoted blocks.

```go
var user User
err := db.Table("users").Where("id = ?", id).First(ctx, &user)
if errors.Is(err, sql.ErrNoRows) {
    // not found
}
```

## Typed query

```go
users, err := ordin.Query[User](db, "users").
    Where("is_active = ?", true).
    OrderBy("id DESC").
    All(ctx)
```

## Model tags

```go
type User struct {
    ID        int64     `db:"id,omitempty" json:"id"`
    Email     string    `db:"email" json:"email"`
    CreatedAt time.Time `db:"created_at,omitempty" json:"created_at"`
}
```

Поля без `db` tag не участвуют в Insert. `omitempty` пропускает zero value.

## Безопасные mutations

Update/Delete без `WHERE` блокируются:

```go
err := db.Table("users").Delete(ctx)
// errors.Is(err, ordin.ErrUnsafeMutation) == true
```

Полная операция требует явного подтверждения:

```go
db.Table("sessions").AllowAll().Delete(ctx)
```

Имена таблиц и update-колонок валидируются как SQL identifiers. `Where`, `Select`
и `OrderBy` остаются SQL fragments для разработчика — не передавайте туда
пользовательский ввод.

## Транзакции

Для сложной бизнес-операции используйте underlying `database/sql`:

```go
tx, err := db.SQL().BeginTx(ctx, nil)
```

QueryBuilder пока не привязывается к `*sql.Tx`; для transaction-heavy домена
рекомендуется выделить repository поверх `db.SQL()`.
