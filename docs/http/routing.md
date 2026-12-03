# Роутинг и Context

## Маршруты

```go
app.Get("/users", listUsers)
app.Post("/users", createUser)
app.Get("/users/{id}", showUser)
app.Put("/users/{id}", updateUser)
app.Delete("/users/{id}", deleteUser)
```

Статический маршрут имеет приоритет над параметрическим, даже если зарегистрирован позже:

```go
app.Get("/users/{id}", showUser)
app.Get("/users/new", newUserForm) // /users/new попадёт сюда
```

При совпадении path с другим HTTP method ORDIN возвращает `405` и заголовок `Allow`.
404 и 405 проходят через global middleware и используют единый error envelope.

## Группы

```go
api := app.Route("/api", auth.Required())
api.Get("/me", me)
api.Get("/projects", projects)

app.Group("/admin", func(admin *ordin.Router) {
    admin.Get("/dashboard", dashboard)
}, requireAdmin)
```

## Context

```go
func showUser(c *ordin.Context) error {
    id, err := c.ParamInt("id")
    if err != nil {
        return c.BadRequest("invalid id")
    }

    page := c.Query("page")
    token := c.Header("Authorization")
    _ = page
    _ = token

    return c.OK(ordin.Data{"id": id})
}
```

Middleware передаёт request-scoped значения через `Set/Get/Value`:

```go
c.Set("tenant_id", tenantID)
tenantID, ok := c.Get("tenant_id")
```

## JSON binding

`BindJSON` принимает ровно одно JSON-значение и ограничивает body одним MiB:

```go
var input CreateUser
if err := c.BindJSON(&input); err != nil {
    return c.BadRequest("invalid JSON body")
}
```

Для другого лимита:

```go
err := c.BindJSONLimit(&input, 4<<20) // 4 MiB
```

## Ответы

```go
return c.OK(data)                // 200
return c.Created(data)           // 201
return c.NoContent()             // 204
return c.JSON(202, data)
return c.Text(200, "ok")
return c.View("users.show", data)
```
