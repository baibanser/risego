# 第 18 章 安全和性能

TP5.1 项目常把安全约定散落在 `config/app.php`、若干中间件与控制器里，性能优化也多靠临时压测与经验参数。RiseGo 把这两件事收敛为可审阅的显式接线：安全默认由框架给定、边界在 bootstrap 装配，性能则绑定可复现的基准数字与 CI 棘轮。本章只描述仓库中已经实现并有测试/门禁支撑的能力，权威清单见 `docs/security-checklist.md`、`docs/performance.md` 与 `docs/release-checklist.md`。

## 本章解决什么

- 明确入站边界：HTTP Server 超时、请求体与请求头上限、可信代理、限流、单请求超时、CSRF、CORS 与安全响应头。
- 明确身份与数据边界：Argon2id 密码、JWT 签发与校验、RBAC、MFA/OIDC 的可选项、租户 fail-closed、幂等与事务性 Outbox。
- 给出性能预算与复现方法：查询构建、ORM 映射、缓存、模板渲染的实测数字，以及回归判定口径。
- 给出发布前门禁：S01–S20 安全用例、基准与覆盖率棘轮、API 兼容门禁、供应链流程。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 安全配置位置 | `config/app.php` 与手写中间件分散配置 | `bootstrap` 中 `app.Use(middleware...)` 显式装配 | 没有全局门面与隐式中间件栈 |
| CSRF | 表单 `_token__` 字段自行比对 | `middleware.CSRF()` + Session 双提交 | JSON 请求只读 `X-Csrf-Token` 头；Bearer 验证通过才跳过 |
| 限流 | 第三方或自写 throttle 中间件 | `RateLimit` / `RedisRateLimit` / `LoginRateLimitDual` | 默认忽略 XFF，需 `WithTrustedProxies` 才取代理链 |
| 安全头 | Web 服务器或中间件手写 | `middleware.SecurityHeaders()` | 自带 CSP/HSTS/Frame 等默认值，字段 `"-"` 表示不发送 |
| CORS | 手写 `Access-Control-*` 头 | `middleware.CORS(CORSOptions)` | 凭证模式禁止通配 Origin；预检头默认回显需显式配置 |
| 密码存储 | `password_hash` 或遗留 MD5 | `crypt.NewHasher` + Argon2id | 弱算法一律拒绝；登录路径恒定时间 |
| 身份与授权 | 自建 token + `Auth` 类 | `auth.TokenIssuer` + `middleware.TokenAuth` + `auth/rbac` | alg 白名单、`exp`/`aud` 必检；`jti` 吊销需业务回调 |
| 多租户 | 每个查询手写 `tenant_id` 条件 | `TenantFromClaim` + `ScopeWhere` fail-closed | 不信任 `X-Tenant-ID` 等请求头；跨租户写直接 403 |
| 幂等与异步 | 业务唯一键、手工去重 | `idempotency.RunTx` + `queue.DispatchTx` | 默认不启用；幂等记录与业务写必须同事务 |
| 性能验证 | 临时 `ab`/`wrk` 压测 | `scripts/bench-check.sh` + 冻结预算 | CI 以配对基线比较，回归超过 15% 失败 |
| 发布门禁 | 人工检查清单 | quality/integration/security 三类 CI job | S01–S20、覆盖率棘轮、doctest、API surface 全绿才放行 |

下面是一段自行编写的 TP5.1 写法示意：令牌用字符串比较、SQL 由请求参数拼接、限流与日志散落在控制器中。迁移时要识别的正是这些隐式约定。

```php
<?php
namespace app\index\controller;

class OrderController
{
    public function create()
    {
        if (request()->post('__token__') !== session('__token__')) {
            return json(['code' => 403, 'msg' => 'bad token'], 403);
        }
        // 限流、脱敏、慢查询统计都靠散落在别处的中间件/监听器
        $id = request()->post('id');
        $rows = \think\Db::query('SELECT * FROM orders WHERE id = ' . $id);
        return json($rows);
    }
}
```

## RiseGo 用法

### 入站边界：服务器超时、代理与请求上限

`ServerConfig` 零值即安全默认：读头 10s、读 30s、写不限制（兼容流式）、空闲 60s、请求头 1MB。负数表示显式关闭对应超时。请求体上限与单请求超时是中间件，不依赖 Web 服务器配置。

```go
package main

import (
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

func buildApp() *risego.App {
	app := risego.New(
		risego.WithServerConfig(risego.ServerConfig{
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    1 << 20,
		}),
		// 只有列在这里的网段才解析 X-Forwarded-For；默认空 = 全部忽略
		risego.WithTrustedProxies([]string{"127.0.0.1/32", "10.0.0.0/8"}),
	)
	app.Use(
		middleware.SecurityHeaders(),
		middleware.CORS(middleware.CORSOptions{
			AllowOrigins:  []string{"https://app.example.com"},
			AllowHeaders:  []string{"Content-Type", "Authorization", "X-Csrf-Token"},
			ExposeHeaders: []string{"X-Request-Id"},
		}),
		middleware.RequestTimeout(5*time.Second),
		middleware.BodyLimit(1<<20),
		middleware.RateLimit(60, time.Minute),
	)
	app.Routes(func(r *risego.Router) {
		// 显式注册路由，参见第 4 章
	})
	return app
}

func main() {}
```

`WithTrustedProxies` 接收 CIDR，非法值在构造期 panic；配置后 `Context.ClientIP()` 取最右非可信跳。上传总上限另由 `risego.WithMaxUpload(n)` 控制（`n <= 0` 构造期 panic）；超限由 `middleware.MaxBytesErr` 判定并映射为 413。

全局中间件分为两条链（ADR-102）：基础设施链 `app.UseInfrastructure(...)`（RequestID/AccessLog/Metrics/Trace/Recover/SecurityHeaders/CORS/BodyLimit）作用于全部请求，包括内置 `/healthz`、`/readyz` 与自鉴权 `/metrics`；业务链 `app.Use(...)`（RateLimit/TokenAuth/Session/CSRF 等）作用于业务路由，MUST NOT 包裹健康检查与 `/metrics`。`BodyLimit` 通过 `Context.SetBodyLimit` 记录最严上限并按已读字节校验，不再依赖中间件先后顺序（推荐仍放 `CSRF` 之前）；`RequestTimeout`/`Trace` 在 `next` 返回后恢复原 `Context` 与 `Request().Context()`。

### 跨站与跨域：CSRF、CORS、安全头

`middleware.CSRF()` 是双提交令牌：令牌存于 Session，写请求需回传相同值。它只在 `TokenAuth` 已真正验证通过时跳过；业务自行 `SetUser` 不算通过。JSON 请求只接受请求头，避免消费 body；非 JSON 请求可回退 `_csrf` 表单字段。

```http
POST /api/v1/orders HTTP/1.1
Host: example.com
Content-Type: application/json
X-Csrf-Token: <会话中的 CSRF 令牌>

{"sku":"A-1","qty":1}
```

`SecurityHeaders()` 默认发送 `X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: strict-origin-when-cross-origin`、`Content-Security-Policy: default-src 'self'`、`Strict-Transport-Security: max-age=31536000; includeSubDomains` 与 `Permissions-Policy`；需要覆盖时传入 `SecurityHeadersOptions`，某项填 `"-"` 表示不发送该头。`CORSOptions.AllowHeaders` 为空会回显预检请求头，生产建议显式白名单。

### 身份与密码：JWT、RBAC、MFA、OIDC

HS256 密钥不少于 32 字节，RS256 私钥不少于 2048 位；签发器检验 alg 白名单、`exp`、`aud`、`nbf` 与长度上限。密码只用 Argon2id，`VerifyOrDummy` 让「用户不存在」与「密码错误」走同参数路径。

```go
package main

import (
	"time"

	"github.com/baibanser/risego/v2/auth"
	"github.com/baibanser/risego/v2/crypt"
)

func newIssuer() (*auth.TokenIssuer, error) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	return auth.NewHS256WithOptions(secret, "risego-api",
		auth.WithTokenLeeway(30*time.Second),
		auth.WithMaxTokenLength(8*1024),
	)
}

func checkPassword(h *crypt.Hasher, hash, password string) bool {
	ok, err := h.Verify(hash, password)
	return err == nil && ok
}

func main() {}
```

多实例部署有几条硬性边界：`jti` 吊销只通过 `auth.WithRevocationCheck` 回调，需要业务提供共享吊销源；`rbac.NewStoreWithCache` 已标记弃用，仅限单实例且共用同一 Store，多实例用 `rbac.NewStore` 实时查库（弃用兼容缓存有 4096 条容量上限/过期淘汰并返回切片副本，ADR-103）；`mfa.MemoryReplayGuard` 仅单实例有效，多实例需共享 `ReplayGuard`（key 为 SHA-256 摘要不含明文密钥，TTL 覆盖完整 Skew 窗口，ADR-103）；OIDC 的 `MemoryStateStore` 有容量上限与过期清理，多实例需共享 Store。OIDC 默认强制 HTTPS，本地测试才显式设置 `AllowInsecureHTTP: true`；令牌端点 `Exchange` 不跟随任何重定向，discovery/JWKS 重定向仅限同源（ADR-103）；业务 OIDC/MFA 端点应叠加限流与失败锁定：`mfa.Validate` 本身无状态不限流，推荐使用 `mfa.NewAttemptLimiter(maxFailures, window, lockout)` 后调用 `limiter.Validate(key, secret, code, at, cfg, guard...)`（内置按账号/IP 失败计数与锁定，内存实现单实例有效），并配合 `middleware.LoginRateLimitDual`（ADR-103）。

```go
package main

import (
	"time"

	"github.com/baibanser/risego/v2/auth/mfa"
)

func strictTOTP(secret, code string) bool {
	guard := mfa.NewMemoryReplayGuard()
	// Strict=true 时 Skew=0 表示仅当前时间步；默认仍为 ±1
	return mfa.Validate(secret, code, time.Now(), mfa.Config{Strict: true, Skew: 0}, guard)
}

func main() {}
```

租户隔离只从已认证主体的 claim 读取：`middleware.TenantFromClaim(claim)` 解析 `Principal.Extra` 中的字符串并校验，不读取 `X-Tenant-ID` 或 query 参数。`ScopeWhere` 把用户条件整体加括号后 AND 租户条件，`WhereOr` 无法绕过；`Unscoped()` 不解除租户过滤。

### 幂等与可靠异步

框架不保证 exactly-once。队列是至少一次投递，写接口重试、支付回调与消费端都需业务幂等。`idempotency` 是可选顶层包，默认不启用；幂等记录、业务状态与 Outbox 任务必须同事务。

```text
POST /api/v1/payments
Idempotency-Key: 550e8400-e29b-41d4-a716-446655440000

控制器流程：
1. hash := idempotency.HashRequest(method, path, body)
2. 在 db.Transaction 内调用 idempotency.RunTx(ctx, tx, key, hash, fn, opts...)
3. fn 内写业务数据并 queue.DispatchTx 投递后续任务
4. Result.Replayed=true 时回放已保存的 Status/Body；否则写回本次响应
```

`HashRequest` 使用长度前缀 SHA-256，避免参数拼接歧义；`WithScope(scope)` 以 `(scope, key)` 隔离租户/用户，多租户可用 `tenant.Scope(tid, "order")`。同键不同载荷返回 `ErrPayloadMismatch`，未完成的键返回 `ErrProcessing`，二者均为 409。

```go
package main

import "github.com/baibanser/risego/v2/idempotency"

func requestHash(method, path string, body []byte) string {
	return idempotency.HashRequest([]byte(method), []byte(path), body)
}

func main() {}
```

### 性能预算与可复现基准

`docs/performance.md` 冻结了预算与实测口径（i5-10500、Go 1.27、多次取中位数）：QueryBuilder 构建 10 条件 SQL 实测 1.55µs/10 allocs（时间达标，allocs 预算已修订为 <12）；ORM 单行 20 字段映射 1.48µs/3 allocs；Memory Cache 字节级 Get 110ns。模板侧启动编译 3 个模板约 81.9µs，缓存命中渲染约 4–18µs。

```bash
go test ./database/ ./cache/ ./orm/ . -bench . -benchmem -benchtime=200000x -run '^$' -count=3
go test ./view -run '^$' -bench=. -benchmem -count=3
bash scripts/bench-check.sh
```

CI 以同一 runner 的配对基线比较（`BENCH_BASE_REF`/`CI=true`），`ns/op` 或 `allocs/op` 回归超过 15% 失败；本地默认与同机 `HEAD` 配对，显式 `--static` 或无 git 时回退 `docs/perf-baseline.txt`；基准执行失败直接终止且不回退静态基线，配对基线缺新增基准条目时打印 `SKIP`（ADR-103）。门禁覆盖数据层、根包 HTTP/路由（含 `BenchmarkRouteMatchContext`）与 view 模板基准。性能相关纪律：关联查询用 `With*` + 显式 `Preload` 批量 IN 避免 N+1；顶层读必须声明 `Limit/Page/NoLimit`，无限读取只能显式 `NoLimit()`；指标 `route` 标签使用路由模板，`method` 标签归一为 `OTHER` 以控制基数。

```http
GET /metrics HTTP/1.1
Host: example.com
Authorization: Bearer <METRICS_TOKEN>
```

Starter 的 `/metrics` 仅在 `METRICS_TOKEN` 非空时注册；指标名与标签在 `metrics` 包冻结，例如 `risego_http_requests_total`、`risego_db_slow_queries_total`、`risego_queue_lag_seconds`。

### 发布门禁与自检

发布前门禁来自 `docs/release-checklist.md`：S01–S20 每项至少有用例或显式评审记录；quality 与 integration 双轨覆盖率棘轮；doctest 严格模式；API surface 无未授权移除；安全 workflow 含 CodeQL/gitleaks/DAST，release job 依赖 `verify` 与 `security` 两个 job。

```bash
gofmt -l .
go vet ./...
go test ./... -count=1
go test -race ./... -count=1
go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills
go run ./internal/apisurface . api-surface.json
MIN_COVERAGE=61 bash scripts/coverage-check.sh
```

## 与 TP5.1 的关键差异

!!! warning "迁移注意"
    - **不要照搬 TP5.1 的隐式安全**：没有全局 Facade、`BaseController`、`request()->input()` 自动取值；安全能力要么由框架默认给定，要么在 bootstrap 显式装配。
    - **CSRF 跳过条件更严**：只有 `TokenAuth` 真正验签通过才跳过；伪造的 `Authorization` 头或业务 `SetUser` 都不能绕过。JSON 写请求必须从请求头传令牌。
    - **代理头默认不可信**：未配置 `WithTrustedProxies` 时，限流键与 `ClientIP()` 都忽略 XFF。直接迁移 TP5.1 的「取第一个 XFF」逻辑会开放限流绕过。
    - **弱算法与魔术查询不可用**：MD5/SHA1/bcrypt、`{raw}`、字符串拼接 SQL、`Db::name` 魔术方法都没有等价入口；参见 `docs/migration/tp51-to-risego.md`。
    - 迁移期建议的中间件顺序（示意，具体以业务为准）：`SecurityHeaders → CORS → TokenAuth/RBAC → BodyLimit → Session → CSRF → RateLimit → RequestTimeout → Metrics/Trace → Handler`。
    - **强约束（ADR-102）**：`TokenAuth` MUST 在 `CSRF` 之前（否则合法 Bearer 未及验签即被 CSRF 拦截）；`BodyLimit` 建议在 `CSRF`/任何表单读取之前，且 `Context.SetBodyLimit` 保证即使表单预解析在前仍按最严上限返回 413。基础设施中间件用 `app.UseInfrastructure`，业务中间件用 `app.Use`。
    - 多实例部署不要把单实例组件当共享组件：`NewStoreWithCache`、`MemoryReplayGuard`、`MemoryStateStore` 都需要替换为共享实现。

    顺序示意（纯文本，非可执行代码）：

    ```text
    SecurityHeaders → CORS → TokenAuth/RBAC → BodyLimit → Session
      → CSRF → RateLimit → RequestTimeout → Metrics/Trace → Handler
    ```

## 常见错误与排查

| 现象 | 常见原因 | 处理 |
| --- | --- | --- |
| JSON POST 返回 403 | 未传 `X-Csrf-Token`，或放在 body 中 | JSON 请求只读请求头；表单请求可用 `_csrf` 字段 |
| 带 Bearer 仍被 CSRF 拦截 | `TokenAuth` 未在实际验签前执行，或仅调用 `SetUser` | 调整中间件顺序，确认 `Principal` 来自验签 |
| 限流按代理 IP 统计 | 未配置 `WithTrustedProxies` | 只登记真实反向代理 CIDR；默认拒绝 XFF 是安全行为 |
| 登录响应时间随用户是否存在显著变化 | 自行实现了「查不到即返回」 | 使用 `crypt.Hasher.VerifyOrDummy` 走同参数路径 |
| 多实例下 MFA/OIDC 偶发重放成功 | 使用内存 `ReplayGuard`/`StateStore` | 换用共享实现；MFA 可设 `Strict: true` |
| `/metrics` 返回 404 或 401 | Starter 未配置 `METRICS_TOKEN`，或用了 minimal 模板 | 按模板说明显式启用；`/metrics` 为基础设施端点（不经业务全局链），处理器自身按 `METRICS_TOKEN` 鉴权；API 分组保持 Bearer/RBAC |
| 幂等请求返回 409 | 同键载荷不一致（`ErrPayloadMismatch`）或记录仍为 `processing` | 核对 `request_hash`；`processing` 残留需配置过期清理 |
| 租户查询返回 0 行或写入 403 | 使用请求头传租户，或跨租户写 | 使用 `TenantFromClaim`；租户来源必须是已认证 claim |
| CI 基准门禁失败 | 配对基线上回归超过 15%，或机器噪声 | 用 `scripts/bench-check.sh` 在本地按相同命令复现后再判断 |
| CI 覆盖率门禁失败 | 低于全仓或逐包棘轮 | 按「补测 → 上调基线」处理，禁止下调基线 |

## 相关章节

- [第 1 章 序言](index.md)
- [第 2 章 基础](01-basics.md)
- [第 19 章 附录](18-appendix.md)
- [安全清单（S01–S20）](../security-checklist.md)
- [性能基线报告](../performance.md)
- [发布清单](../release-checklist.md)
- [可观测性](../observability.md)
- [幂等处理规范](../idempotency.md)
- [TP5.1 → RiseGo 迁移指南](../migration/tp51-to-risego.md)
