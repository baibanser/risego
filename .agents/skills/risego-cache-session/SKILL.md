# 缓存与会话

适用版本：v2.0.0+（risego）

## 模块用途
默认入口以 docs/04 §0.1 为准：HTTP 请求默认 `ctx.Session()`，低层 `session.Load` 仅用于非 HTTP/自定义流程；缓存默认使用 `cache.Remember`/helper，只有需要锁/CAS 等接口能力时才直接使用 `cache.Store`。
cache 三驱动（memory/redis/database）统一 Codec 与 ErrMiss；WithJitter 抖动 TTL；WithObserver 观测操作；
session.Session 提供 Flash 一次性数据、安全 Cookie 默认值与版本化并发合并；`Has/Delete/Pull/Clear` 便利方法；`Context.SetCookie/ClearCookie` 缓冲写出安全默认 Cookie。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
store, err := cache.WithJitter(baseStore, 0.1)
if err != nil {
	return err
}
_ = store
s, _ := session.Load(ctx, sessionStore, session.Config{}.WithDefaults(), cookieID, time.Now().UTC())
s.Flash("notice", "saved")
has := s.Has("user_id")
v, ok := s.Pull("notice")
s.Delete("draft")
s.Clear() // 保留会话 ID 与 CSRF 令牌；销毁用 Destroy
_ = has
_ = v
_ = ok
```

```text
// Cookie 写入/清除：默认 HttpOnly/Secure/SameSite=Lax/Path=/；经缓冲 Response.Header 写出。
c.SetCookie("pref", "dark", risego.WithMaxAge(24*time.Hour))
c.ClearCookie("pref")
// 本地 HTTP 开发仅显式 risego.WithInsecure()（禁止生产；__Host-/SameSite=None 不降级）。
```

## 关键约定
- TTL 必须显式（cache.Forever 表示永久）；WithJitter 仅抖动正 TTL，返回 Store 不包含锁能力，锁请用原始 Store。
- 分布式锁最小 TTL 统一为 1ms（三驱动与 cache.Lock 一致，子毫秒 invalid_argument）、ReleaseLock 冲突为 409；分布式锁使用内部保留命名空间 `__risego:lock:`（`cache/database` 为独立 `rise_cache_locks` 表）；普通缓存数据方法拒绝 `__risego:` 开头的 key，旧 `lock:*` 业务缓存键不再与锁冲突（ADR-099）。
- cache.Remember 单飞仅进程内生效，多实例防击穿需配合分布式锁。
- Flash 在下一请求可见一次，Save 后失效；保留键由 session 包管理，业务不得复用。
- `Delete/Pull` 仅存在键标脏；`Clear` 清空用户/Flash 数据并保留会话 ID/CSRF 令牌（销毁用 `Destroy`）；CAS 冲突合并时删除键不复活、并发新增键保留。
- Cookie 写入默认 `HttpOnly=true`、`SameSite=Lax`、`Path=/`、`Secure=true`；`__Host-` 必须 Secure/Path=/ 且无 Domain，`__Secure-`/`SameSite=None` 必须 Secure；非法名称/值/属性在写入前 panic；错误响应保留 Cookie 头，流式已 commit 后 no-op；`WithInsecure`/`WithSecure(false)` 仅本地 HTTP 显式逃生口。
- session/memory 过期键惰性清扫（读取命中过期键即删；写入路径按操作次数/时间节流清扫）；生产用 redis/database 驱动。

## 常见反例
用 nil 值表示缓存未命中；对 Forever TTL 期待抖动；用 WithJitter/WithObserver 包装后当作 LockStore 使用；用全局 Cookie/Session Facade 或点路径作用域；生产关闭 Cookie Secure/HttpOnly/SameSite。

## 测试与门禁
```bash
go test ./cache/... ./session/...
RISEGO_TEST_PG_DSN=... go test -tags integration ./cache/database ./session/database
```

## 参考
- `docs/01–06` 规范、`docs/adr/`、`CHANGELOG.md`；本 Skill 的公开符号由 skillcheck 对照 `api-surface.json` 校验。
