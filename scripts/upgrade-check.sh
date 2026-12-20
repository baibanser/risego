#!/usr/bin/env bash
# 升级兼容冒烟（v1.7.7）：生成临时模块引用当前框架源码，编译使用稳定公开 API 的
# 典型应用装配代码，确保既有 v1.x 常用签名未破坏。
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
TMP=$(mktemp -d "${TMPDIR:-/tmp}/risego-upgrade-XXXXXX")
trap 'rm -rf "$TMP"' EXIT
cd "$TMP"
cat > go.mod <<MOD
module upgradecheck

go 1.27.0

require github.com/baibanser/risego/v2 v2.0.0

replace github.com/baibanser/risego/v2 => $ROOT
MOD
cat > main.go <<'GO'
package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/config"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/queue"
	"github.com/baibanser/risego/v2/session"
)

type User struct {
	orm.Model
	Name string `db:"name"`
}

func main() {
	_ = config.MustLoad[struct{ Addr string }]("app")
	issuer, _ := auth.NewHS256([]byte("01234567890123456789012345678901"), "upgrade")
	_ = issuer
	var _ = orm.New[User](nil)
	_ = queue.NewWorker(nil, queue.HandlerRegistry{}, queue.WithConcurrency(2))
	app := risego.New(risego.WithAddr(":8080"))
	app.Use(middleware.RequestID(), middleware.AccessLog(slog.Default()), middleware.Recover(), middleware.Session(nil, session.Config{}))
	app.Routes(func(r *risego.Router) {
		r.Get("/healthz", func(c *risego.Context) error { return c.Success("ok", map[string]any{"status": "up"}) })
		r.Post("/users", func(c *risego.Context) error { return c.Created("ok", map[string]any{"name": c.Post("name")}) })
	})
	_ = context.Background()
	_ = time.Second
	_ = app
}
GO
go mod tidy >/dev/null 2>&1
go build ./...
echo "upgrade-check: 通过（既有公开 API 装配代码编译成功）"
