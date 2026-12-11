// Package main 是 M1 垂直切片示例：route → controller → bind/validate →
// QueryBuilder → response/error 端到端；v1.3.0 增 RBAC 用法（ADR-013）。
//
// 运行前提：
//
//	docker run -d --name risego-pg -p 5432:5432 -e POSTGRES_PASSWORD=risego postgres:16
//	psql "postgres://postgres:risego@localhost:5432/postgres" -f schema.sql
//	RISEGO_DSN="postgres://postgres:risego@localhost:5432/postgres" \
//	RISEGO_JWT_SECRET="0123456789abcdef0123456789abcdef" \
//	go run ./examples/blog-api db:seed   # 幂等种子（角色/权限）
//	go run ./examples/blog-api serve
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/auth"
	"github.com/baibanser/risego/auth/rbac"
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

	// RBAC（ADR-013）：建表 + 幂等种子 + Store
	if err := rbac.EnsureTables(ctx, db); err != nil {
		return err
	}
	if err := rbac.SeedDefaults(ctx, db, map[string][]string{
		"admin":  {"*"},
		"editor": {"post.create", "post.update"},
	}); err != nil {
		return err
	}
	rbacStore := rbac.NewStore(db)

	// JWT issuer（S07）：密钥经环境变量注入，不落盘
	secret := os.Getenv("RISEGO_JWT_SECRET")
	if len(secret) < 32 {
		return errors.New("RISEGO_JWT_SECRET 必须设置且 ≥32 字节")
	}
	issuer, err := auth.NewHS256([]byte(secret), "blog-api")
	if err != nil {
		return err
	}

	users := NewUserService(db)
	api := NewUserController(users)

	app := risego.New(
		risego.WithDB(db), // 框架内部使用；业务依赖 users 经构造函数注入
		risego.WithAddr(envOr("APP_ADDR", ":8080")),
	)
	app.Use(middleware.Recover(), middleware.RequestID(), middleware.AccessLog(slog.Default()))
	// rbac.Middleware 替代 TokenAuth：Token → 自动查表装配 Permissions（ADR-013）
	app.Use(rbac.Middleware(issuer, rbacStore))
	app.Routes(func(r *risego.Router) {
		r.Group("/api/v1", func(g *risego.Group) {
			g.Get("/users", api.Index)
			g.Get("/users/{id}", api.Show)
			g.Post("/users", api.Create)
		})
	})
	// 受保护路由示例：RequirePermission 经 defaultCan 消费装配好的权限（零 SetCanFunc）
	app.Use(middleware.RequirePermission("post.create"))
	app.Routes(func(r *risego.Router) {
		r.Post("/api/v1/posts", func(c *risego.Context) error {
			return c.Created("/api/v1/posts/new", map[string]any{"status": "created"})
		})
	})
	// D14：内置子命令（serve/route:list/queue:work/...），不再直接 app.Run()
	return cli.Execute(cli.Options{
		App: app,
		DB:  db,
		Seeder: func(ctx context.Context) error { // db:seed 复用同一份种子
			return rbac.SeedDefaults(ctx, db, map[string][]string{
				"admin":  {"*"},
				"editor": {"post.create", "post.update"},
			})
		},
	})
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
