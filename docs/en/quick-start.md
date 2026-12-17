# Quick Start

Requirements: Go ≥ 1.27, PostgreSQL 16 or 18 (both tested in CI).

```bash
go install github.com/baibanser/risego/cmd/rise@latest

rise new myapp --module github.com/you/myapp
cd myapp
go mod tidy
go run . serve
curl http://localhost:8080/api/v1/healthz
```

## Generate CRUD

```bash
rise make:crud User        # controller/service/model/validate/migration/routes/test
go build ./...             # everything compiles out of the box
```

Wire it in `bootstrap/app.go` (constructor injection, no global container):

```text
svc := service.NewUserService(db)
ctrl := controller.NewUserController(svc)
r.Group("/api/v1", func(g *risego.Group) {
	routes.RegisterUserRoutes(g, ctrl)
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
