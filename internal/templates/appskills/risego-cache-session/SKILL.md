# 缓存与会话（应用开发）

适用版本：v2.0.0+（risego）

## 模块用途
缓存默认用高层 helper `cache.Remember`（自动防击穿回源 + TTL 抖动选项 `cache.WithJitter`），仅在使用锁/CAS 等接口能力时才直接操作 `cache.Store`。Web 请求会话默认用中间件挂载后的 `ctx.Session()`；Cookie 读写用 `ctx.SetCookie`/`ctx.ClearCookie`（内置安全属性选项）。
注意：`cache.Store`（缓存）与 `session.Store`（会话存储）是两个不同接口，不能互换传入 `middleware.Session`。

## 正确 API

```go
package demo

import (
	"context"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/cache/memory"
	sessionmemory "github.com/baibanser/risego/v2/session/memory"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/session"
)

func SetupSessionAndCache(app *risego.App) (cache.Store, error) {
	base := memory.New() // 生产可替换为 cache/redis 或 cache/database 实现
	store, err := cache.WithJitter(base, 0.1) // 10% TTL 抖动防雪崩
	if err != nil {
		return nil, err
	}
	app.Use(
		middleware.Session(sessionmemory.New(), session.Config{CookieName: "app_sid", Secure: true, HttpOnly: true, SameSite: "Lax", Path: "/"}),
		middleware.CSRF(), // 使用 Session 时 CSRF 在 Session 之后
	)
	return store, nil
}

func LoadWithCache(ctx context.Context, store cache.Store) (string, error) {
	return cache.Remember[string](ctx, store, "homepage:banners", 5*time.Minute,
		func(ctx context.Context) (string, error) {
			return `["banner-1"]`, nil
		})
}

func LoginExample(ctx *risego.Context, sessID string) error {
	sess := ctx.Session()
	sess.Regenerate() // 登录成功防会话固定 MUST 重新生成 Session ID
	sess.Set("user_id", 100)
	sess.Flash("msg", "欢迎回来")
	ctx.SetCookie("theme", "dark") // 默认 HttpOnly/安全属性由框架约束
	return ctx.JSON(map[string]bool{"ok": true})
}
```

- 分布式锁最小 TTL 统一为 1ms（三驱动与 cache.Lock 一致，子毫秒 invalid_argument）、ReleaseLock 冲突为 409；分布式锁使用内部保留命名空间 `__risego:lock:`；普通缓存 key 不得以 `__risego:` 开头，旧 `lock:*` 业务键不再与锁冲突（ADR-099）。

## 常见反例
- 登录后未调用 `Session.Regenerate()` 就直接写 `user_id`。
- 有 Redis 缓存时先 `Get`  miss 再自行 `Set` 造成并发回源击穿（用 `cache.Remember`）。
- 跨站 POST 请求绕过 CSRF（或把 CSRF 中间件放在 Session 前面）。
- 在非 HTTP 后台任务里硬用 `ctx.Session()`（自定义流程才直接用 `session.Load`/Store）。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2/cache
- https://pkg.go.dev/github.com/baibanser/risego/v2/session
