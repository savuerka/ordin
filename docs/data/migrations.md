# Миграции

SQL-файлы выполняются в лексическом порядке:

```text
migrations/
  001_create_users.sql
  002_add_user_status.sql
```

```go
if err := ordin.NewMigrator(db).Run(ctx, "migrations"); err != nil {
    return err
}
```

Или при старте:

```go
ordin.MustMigrate(db, "migrations")
```

## Гарантии

- PostgreSQL advisory lock не позволяет нескольким replicas мигрировать одновременно;
- SQL и запись в таблицу `migrations` фиксируются одной транзакцией;
- SHA-256 checksum защищает уже применённые файлы от незаметного изменения;
- поддерживаются PostgreSQL dumps с `COPY ... FROM stdin`;
- старые tracking rows без checksum автоматически обновляются.

!!! warning
    Не редактируйте применённую миграцию. Создайте новый SQL-файл. При изменении
    старого файла migrator завершится с `checksum changed`.

## Deployment

Миграции можно запускать:

1. отдельным release job перед rollout — предпочтительный production вариант;
2. одной выделенной replica;
3. на старте всех replicas — advisory lock сериализует выполнение, но остальные
   instances будут ждать lock.
