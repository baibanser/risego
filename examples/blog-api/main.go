// Package main 是 M1 垂直切片示例：route → controller → bind/validate →
// QueryBuilder → response/error 端到端。
//
// 运行前提：
//
//	docker run -d --name risego-pg -p 5432:5432 -e POSTGRES_PASSWORD=risego postgres:16
//	psql "postgres://postgres:risego@localhost:5432/postgres" -f schema.sql
//	RISEGO_DSN="postgres://postgres:risego@localhost:5432/postgres" go run ./examples/blog-api
package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/cli"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/middleware"
)

func main() {
	if err := bootstrap(); err != nil {
		slog.Error("startup failed", "msg", err.Error())
		os.Exit(1)
	}
}

func bootstrap() error {
	ctx := context.Background()

	pool, err := database.Open(ctx, database.Options{
		DSN: os.Getenv("RISEGO_DSN"),
	})
	if err != nil {
		return err
	}
	db := database.New(pool)
	defer db.Close()

	users := NewUserService(db)
	api := NewUserController(users)

	app := risego.New(
		risego.WithDB(db), // 框架内部使用；业务依赖 users 经构造函数注入
		risego.WithAddr(envOr("APP_ADDR", ":8080")),
	)
	app.Use(middleware.Recover(), middleware.RequestID(), middleware.AccessLog(slog.Default()))
	app.Routes(func(r *risego.Router) {
		r.Group("/api/v1", func(g *risego.Group) {
			g.Get("/users", api.Index)
			g.Get("/users/{id}", api.Show)
			g.Post("/users", api.Create)
		})
	})
	// D14：内置子命令（serve/route:list/queue:work/...），不再直接 app.Run()
	return cli.Execute(cli.Options{App: app, DB: db})
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
