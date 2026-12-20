# Routing & Groups

RiseGo uses Go `ServeMux` patterns (`{id}` syntax; `:id` is normalized; this pattern feature requires Go 1.22+, while the supported toolchain minimum is Go 1.27).
Route conflicts panic at registration time.

```text
app.Routes(func(r *risego.Router) {
    r.Get("/healthz", healthz)
    r.Group("/api/v1", func(g *risego.Group) {
        g.Use(middleware.TokenAuth(issuer))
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
- `rise new --template minimal|api|web|admin` generates starter projects (`minimal` is the default core-layer template); `rise make:resource` (`make:crud` compatibility alias) adds models,
  services, controllers, validation, migrations and no-DB controller/route tests.
