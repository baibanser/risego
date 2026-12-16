# Routing & Groups

RiseGo uses Go 1.22+ `ServeMux` patterns (`{id}` syntax; `:id` is normalized).
Route conflicts panic at registration time.

```text
app.Routes(func(r *risego.Router) {
    r.Get("/healthz", healthz)
    r.Group("/api/v1", func(g *risego.Group) {
        g.Use(middleware.Auth())
        g.Get("/users", ctrl.Index)
        g.Get("/users/{id}", ctrl.Show)
    })
})
```

- Handler signature is `func(ctx *risego.Context) error`; responses are buffered and written after the
  middleware chain (except streaming/direct responses).
- Errors returned by handlers or middleware are mapped to the unified envelope by the innermost
  error handler, so outer observability middleware always sees the final status code.
- 404 uses route label `unmatched`; 405 uses `method_not_allowed` with `Allow` header.
- `rise new --template api|web|admin` generates starter projects; `rise make:crud` adds models,
  services, controllers, validation and migrations.
