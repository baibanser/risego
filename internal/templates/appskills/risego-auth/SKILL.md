# 认证与授权（应用开发）

适用版本：v2.1.0+（risego）

## 模块用途
浏览器 Web 默认 Cookie + Session；API 令牌用 `middleware.TokenAuth(*auth.TokenIssuer)`（JWT HS256/RS256）。授权检查用 `middleware.RequirePermissionWithPolicy(policy, "perm")` 或 `auth/rbac` 策略，严禁使用已废弃的 `RequirePermission`/`SetCanFunc`。

## 正确 API

```go
package demo

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/session"
	sessionmemory "github.com/baibanser/risego/v2/session/memory"
)

func AuthSetup(app *risego.App, secret []byte) error {
	issuer, err := auth.NewHS256(secret, "myapp") // secret 必须 >= 32 字节
	if err != nil {
		return err
	}
	_ = issuer // 挂到 API 分组：api.Use(middleware.TokenAuth(issuer))

	app.Use(middleware.Session(sessionmemory.New(), session.Config{
		CookieName: "app_sid", Secure: true, HttpOnly: true, SameSite: "Lax", Path: "/",
	}))
	app.Routes(func(r *risego.Router) {
		r.Group("/admin", func(g *risego.Group) {
			g.Use(middleware.RequirePermissionWithPolicy(auth.DefaultPolicy(), "user.update"))
			g.Get("/users", func(ctx *risego.Context) error {
				return ctx.JSON(map[string]bool{"ok": true})
			})
		})
	})
	return nil
}
```

JWT 密钥/有效期等配置放 `config/auth.yaml` 并由环境变量 `RISEGO_AUTH_SECRET` 覆盖（不要把真实密钥提交进 git）。

## 常见反例
- 浏览器后台默认改成裸 JWT 放 localStorage（违背 Web 默认 Session + CSRF 设计）。
- 使用 `middleware.RequirePermission` 单参数旧版或 `auth.SetCanFunc`（已废弃/受限）。
- 示例/默认密钥长度小于 32 字节（`NewHS256` 直接返回 `internal_error`）。
- `TokenAuth` 后忘记在路由组挂载，误以为全局已鉴权。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2/auth
- https://pkg.go.dev/github.com/baibanser/risego/v2/auth/rbac
