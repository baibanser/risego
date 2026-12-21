# Quick Start

Requirements: Go ≥ 1.27, PostgreSQL 18 (since v2.0.1 the support matrix is narrowed to PostgreSQL 18; PostgreSQL 16 is no longer supported).

```bash
go install github.com/baibanser/risego/v2/cmd/rise@latest

rise new myapp --module github.com/you/myapp   # default: minimal (core layer)
cd myapp
go mod tidy
go run . serve
curl http://localhost:8080/api/v1/healthz
```

Starter templates: `minimal`（default, core CRUD only; strict query limit / basic middleware / healthz）,
`api`（production facilities: OTEL, Metrics, Session/Redis, TokenAuth, CSRF, RateLimit）,
`web` / `admin`（api + view templates / admin page）. See `docs/quickstart.md` for the layered onboarding.

## Generate CRUD

```bash
rise make:resource User    # primary resource generator (make:crud is a compatibility alias)
rise make:resource Prototype --dir api --auth=none   # local prototype only: no auth wrapper + //rise:auth=none marker (doctor --security warns)
rise make:command sync     # app/command/sync.go + commands.All() wired via cli.Options.Commands
rise make:middleware Audit # app/http/middleware/audit.go (func(next risego.Handler) risego.Handler)
go build ./...             # everything compiles out of the box
```

Routes are wired automatically through `bootstrap/modules_gen.go` (no manual bootstrap edits); the generated route file header keeps an explicit snippet with the auth wrapper (constructor injection, no global container):

```text
svc := service.NewUserService(db)
ctrl := controller.NewUserController(svc)
app.Routes(func(r *risego.Router) {
	r.Group("/api/v1", func(g *risego.Group) {
		apiroutes.RegisterUserRoutes(g, ctrl, rootroutes.RequireAuth)
	})
})
```

## Migrations

```bash
go run . migrate           # advisory-locked, transactional
go run . migrate:status
go run . migrate:rollback --step=1
```

## Built-in subcommands

`serve`, `route:list`, `migrate*`, `queue:work`, `schedule:run`, `config:check`, `db:seed`, plus app-defined commands registered through `cli.Options.Commands` (`commands.All()`).
