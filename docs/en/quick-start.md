# Quick Start

Requirements: Go ≥ 1.27, PostgreSQL 16 or 18 (both tested in CI).

```bash
go install github.com/baibanser/risego/cmd/rise@latest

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
rise make:crud User        # controller/service/model/validate/migration/routes + generated no-DB tests
go build ./...             # everything compiles out of the box
```

Wire it in `bootstrap/app.go` (constructor injection, no global container; see the generated route file header):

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

`serve`, `route:list`, `migrate*`, `queue:work`, `schedule:run`, `config:check`, `db:seed`.
