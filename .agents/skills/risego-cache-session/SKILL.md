# 缓存与会话

适用版本：v1.8.1+（risego）

## 模块用途
默认入口以 docs/04 §0.1 为准：HTTP 请求默认 `ctx.Session()`，低层 `session.Load` 仅用于非 HTTP/自定义流程；缓存默认使用 `cache.Remember`/helper，只有需要锁/CAS 等接口能力时才直接使用 `cache.Store`。
cache 三驱动（memory/redis/database）统一 Codec 与 ErrMiss；WithJitter 抖动 TTL；WithObserver 观测操作；
session.Session 提供 Flash 一次性数据、安全 Cookie 默认值与版本化并发合并。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
store, err := cache.WithJitter(baseStore, 0.1)
if err != nil {
	return err
}
_ = store
s, _ := session.Load(ctx, sessionStore, session.Config{}.WithDefaults(), cookieID, time.Now().UTC())
s.Flash("notice", "saved")
```

## 关键约定
- TTL 必须显式（cache.Forever 表示永久）；WithJitter 仅抖动正 TTL，返回 Store 不包含锁能力，锁请用原始 Store。
- cache.Remember 单飞仅进程内生效，多实例防击穿需配合分布式锁。
- Flash 在下一请求可见一次，Save 后失效；保留键由 session 包管理，业务不得复用。
- session/memory 过期键惰性清扫（读取命中过期键即删；写入路径按操作次数/时间节流清扫）；生产用 redis/database 驱动。

## 常见反例
用 nil 值表示缓存未命中；对 Forever TTL 期待抖动；用 WithJitter/WithObserver 包装后当作 LockStore 使用。

## 测试与门禁
```bash
go test ./cache/... ./session/...
RISEGO_TEST_PG_DSN=... go test -tags integration ./cache/database ./session/database
```
