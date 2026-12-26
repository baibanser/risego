# 第 15 章 杂项：缓存 / Session / Cookie / 多语言 / 分页 / 上传

这一章汇集日常业务里高频但彼此独立的能力：缓存、会话、Cookie、消息翻译、分页与文件上传。它们的共同点是都通过显式接口注入，没有全局门面；缓存与会话的驱动实现是可插拔包，分页则与数据库查询边界强相关。理解"谁持有实例、谁负责关闭"比记住某个函数签名更重要。

## 本章解决什么

- 用统一的 `cache.Store` 做读写、防击穿与分布式锁，明确未命中与故障的区别。
- 用 `session.Session` 与中间件管理登录态、Flash、双超时与并发冲突。
- 用 `Context.SetCookie/ClearCookie` 写出安全 Cookie，避免危险的默认属性。
- 用 `lang.Translator` 与 locale 中间件做错误码、验证消息与模板文案的多语言。
- 在严格查询边界下做分页，并生成受控的分页 HTML。
- 用 `storage.Store` 安全接收与保存上传文件，拦截路径穿越与超限。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 缓存 | `Cache::get('key')` 门面 | `cache.Get[T](ctx, store, key)` + `cache.Store` 实例 | 未命中返回 `errs.ErrMiss`，不是 null |
| 缓存 TTL | `Cache::set($k, $v, 3600)` | `cache.Set(..., ttl)`，永久用 `cache.Forever` | TTL 必须显式传入，禁止默认永久 |
| Session | `Session::get('uid')` 门面 | `ctx.Session()` 由 `middleware.Session` 装配 | 请求级句柄；`Set/Get/Has/Delete/Pull/Clear` |
| Cookie | `cookie('name', 'value', 3600)` | `ctx.SetCookie(name, value, opts...)` | 默认 `HttpOnly/Secure/SameSite=Lax/Path=/` |
| 多语言 | 语言包 + `Lang::get()` | `lang.Translator` + `middleware.Locale()` | 错误码/字段消息共用 i18n 机制 |
| 分页 | `Db::name()->paginate(15)` | `repo.Query(ctx)...Paginate(page, perPage)` | 顶层读必须声明 `Limit/Page/NoLimit`，`Paginate` 自带 Page |
| 分页 HTML | 模板 `{$list->render()}` | `paginate.Result.PageInfo` + `paginate.Links` | 受控 `<ul class="pagination">`，自动转义 |
| 上传 | `request()->file('avatar')->move()` | `c.Request().FormFile` + `storage.Store.Put` | 对象键白名单校验 + `WithMaxBytes` 限流 |

TP5.1 依赖门面静态调用，RiseGo 要求显式持有实例：

```php
<?php
// TP5.1：门面式缓存 / Session / Cookie / 分页
$value = Cache::get('user:1');
Session::set('uid', 1);
cookie('prefs', 'dark', 3600);
$list = Db::name('user')->where('status', 1)->paginate(15);
$html = $list->render();
```

## RiseGo 用法

### 15.1 缓存：Store、泛型 helper 与防击穿

`cache.Store` 定义 `Get/Set/Delete/Exists/Incr/Expire`；未命中返回 `errs.ErrMiss` 哨兵，Redis 故障返回错误而非静默降级。`cache.Key` 规范为 `模块:实体:标识[:版本]`（如 `user:100:v2`），每段只允许字母数字与 `_.-`。TTL 必须显式传入，永久用 `cache.Forever`（-1）。

```go
package miscdoc

import (
	"context"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/cache/memory"
)

type Profile struct {
	Name string `json:"name"`
}

// CacheExample 展示泛型读写、singleflight 防击穿与分布式锁。
func CacheExample(ctx context.Context) error {
	store := memory.New() // 生产换 cache/redis.New(...)
	key := cache.MustKey("user", "1001", "v2")
	if err := cache.Set(ctx, store, key, Profile{Name: "Ada"}, 10*time.Minute); err != nil {
		return err
	}
	if _, err := cache.Get[Profile](ctx, store, key); err != nil {
		return err // 未命中为 errs.ErrMiss，用 errors.Is 判定
	}
	hot, err := cache.Remember(ctx, store, "user:1001:summary", time.Minute,
		func(ctx context.Context) (string, error) { return "computed", nil })
	if err != nil {
		return err
	}
	release, err := cache.Lock(ctx, store, "job:sync", 30*time.Second)
	if err != nil {
		return err
	}
	defer release()
	_, _ = hot, cache.Forever
	return nil
}
```

要点：

- `cache.Remember` 用进程内 singleflight 去重，未命中时调用 `fn` 计算并缓存；`fn` 返回错误则不缓存错误值。去重键隔离 Store 身份、泛型类型与 Codec。
- `cache.Lock` 要求 Store 实现 `LockStore`，`release` 幂等，TTL 到期自动释放；`WithJitter`/`WithObserver` 只包装数据操作，不实现锁接口。锁使用内部保留前缀 `__risego:lock:`（`cache/database` 使用独立 `rise_cache_locks` 表）；普通缓存数据方法拒绝以 `__risego:` 开头的 key，旧式 `lock:*` 业务缓存键不再与锁冲突。
- `cache/database` 升级/部署注意：`AcquireLock/ReleaseLock/ExtendLock` 不会自动建表；使用前调用 `Store.Ensure(ctx)`，或在迁移中执行等价建表：
  ```sql
  CREATE TABLE IF NOT EXISTS "rise_cache_locks" (
    key VARCHAR(512) PRIMARY KEY,
    value BYTEA NOT NULL,
    expires_at TIMESTAMPTZ
  )
  ```
  物理锁键为 `__risego:lock:` + 逻辑 key（前缀 14 字节），数据库锁逻辑 key 最长 498 字节。滚动升级前应排空旧 `rise_cache` 中的活动锁。
- 观测用 `cache.WithObserver` 回调 + `metrics.Metrics.IncCacheOp(driver, op, result)`，对应 `risego_cache_ops_total` 指标。

### 15.2 Session 与 Cookie

`middleware.Session(store, cfg)` 在请求开始时从 Cookie 加载会话，在 handler 返回后统一保存。默认 Cookie 名 `__Host-session`，强制 `Secure` + `HttpOnly` + `SameSite=Lax` + `Path=/`；非法配置在启动期 `panic`，不静默生成无效 Cookie。双超时为空闲 30m、绝对 24h。

```go
package miscdoc

import (
	"net/http"
	"time"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/session"
	"github.com/baibanser/risego/v2/session/memory"
)

// NewSessionApp 装配会话中间件；本地 HTTP 开发需显式 AllowInsecure。
func NewSessionApp() *risego.App {
	store := memory.New()
	app := risego.New(risego.WithAddr(":8080"))
	app.Use(middleware.Session(store, session.Config{}))
	app.Routes(func(r *risego.Router) {
		r.Get("/api/v1/me", func(c *risego.Context) error {
			s := c.Session()
			s.Set("locale", "zh_CN")
			if uid, ok := s.Get("uid"); ok {
				return c.JSON(map[string]any{"uid": uid})
			}
			c.SetCookie("prefs", "dark",
				risego.WithMaxAge(time.Hour),
				risego.WithSameSite(http.SameSiteLaxMode))
			return c.JSON(map[string]string{"status": "ok"})
		})
	})
	return app
}
```

会话句柄的常用方法：`Set/Get/Has/Delete/Pull/Clear`、`GetString/GetInt64`、`Flash/GetFlash/Flashes`、`Regenerate`（登录成功后 MUST 调用，防会话固定攻击）、`Destroy`（登出）、`CSRFToken`。`Clear` 保留会话 ID 与 CSRF 令牌，只清空用户与 Flash 数据。内置驱动实现 `VersionedStore`，保存时用 CAS 避免并发覆盖；业务数据变更且冲突重试（最多 3 次）耗尽后返回 `conflict`，仅续期 `LastSeen` 的冲突可忽略。

`Context.SetCookie/ClearCookie` 每次调用独立传选项：`WithMaxAge`、`WithPath`、`WithDomain`、`WithSecure`、`WithHttpOnly`、`WithSameSite`、`WithInsecure`。默认 `HttpOnly=true/Secure=true/SameSite=Lax/Path=/`；`__Host-`/`__Secure-` 前缀与 `SameSite=None` 规则不降级，非法输入写入前 panic。流式响应已 commit 后调用为 no-op。

### 15.3 多语言

`lang.Translator` 接口只有 `T(ctx, code, fallback) string`。默认 `NullTranslator` 返回 fallback；`MapTranslator` 按 `Messages[locale][code]` 查找，`Default` 兜底 locale 为 `zh-CN`。`middleware.Locale()` 会话优先、`Accept-Language` 兜底，把 locale 写入 ctx 供翻译器读取。

```go
package miscdoc

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/lang"
	"github.com/baibanser/risego/v2/middleware"
)

// NewI18nApp 展示错误码/字段消息翻译与 locale 解析的装配。
func NewI18nApp() *risego.App {
	tr := lang.MapTranslator{
		Messages: map[string]map[string]string{
			"en_US": {
				"user.not_found":   "User not found",
				"validate.required": "is required",
			},
		},
		Default: "zh-CN",
	}
	app := risego.New(risego.WithAddr(":8080"), risego.WithTranslator(tr))
	app.Use(middleware.Locale()) // 须在依赖 Locale 的中间件之前
	return app
}
```

`lang.ParseAcceptLanguage` 取第一个语言标签并把 `-` 归一为 `_`（不做 q 值排序）。模板文案用 `view/i18n.Funcs(tr)` 返回 `t(locale, code, fallback)` 函数，由应用经 `WithViewFuncs` 显式注册；`view` 包不依赖 `lang`。i18n 查找顺序为 `locale + code` → 默认 locale + code → fallback。

### 15.4 分页与查询边界

分页结果 `paginate.Result[T]` 含 `Items`/`Total`/`Page`/`PerPage`，`LastPage()` 向上取整（`Total=0` 时为 1）；`CursorResult[T]` 用 keyset，不执行 count，通过 `NextCursor` 探测是否还有更多。HTML 由 `Result.PageInfo(baseURL)` + `paginate.Links` 生成，默认渲染当前页前后各 2 页，首尾页与省略号折叠，越界页码钳制，空/单页返回空 HTML。

```go
package miscdoc

import "github.com/baibanser/risego/v2/paginate"

type Row struct{ ID int64 }

// RenderLinks 从分页结果构造受控 HTML；view 不依赖 paginate。
func RenderLinks(items []Row, total int64, page, perPage int) string {
	res := paginate.Result[Row]{Items: items, Total: total, Page: page, PerPage: perPage}
	info := res.PageInfo("/users")
	info.Query.Set("status", "active") // 保留非页码查询参数
	return string(paginate.Links(info,
		paginate.WithPageParam("page"),
		paginate.WithPrevNextLabels("上一页", "下一页"),
	))
}
```

查询边界是分页的前置条件：库与 ORM 默认严格——顶层读未声明 `Limit`/`Page`/`NoLimit` 在构建期返回 `invalid_argument`（0 SQL）。`Paginate(page, perPage)` 自带 Page，属于放行路径；`Limit(0)`、负数、非法分页报错；超出末页返回空 `Items` 且 `Total`/`Page`/`PerPage` 正确。显式无限读取用 `NoLimit()`；1.x 兼容逃生口 `database.WithoutRequireQueryLimit()` / `orm.WithoutRequireQueryLimit[T]()` 仅恢复 `LIMIT 0` 安全空集，不是无限读取。`count + data` 两条 SQL 不保证同一快照强一致。

### 15.5 上传

请求体由 BodyLimit 中间件限制，超限映射为 413 `payload_too_large`；上限经 `Context.SetBodyLimit` 记录最严值并按已读字节校验（即使 CSRF/表单预解析在前也生效，ADR-102）。multipart 表单由 `Context.parseForm` 有界解析（`ParseMultipartForm(32<<20)`），临时文件在请求结束清理。`storage.Store` 提供 `Put/Get/Delete/URL/Exists`；`ValidateKey` 拒绝绝对路径、`..` 与非法字符，`WithMaxBytes` 在拷贝时超限即拒绝并清理半成品。

```go
package miscdoc

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/storage"
)

// UploadAvatar 保存上传文件；对象键由业务生成并校验，禁止用原始文件名拼路径。
func UploadAvatar(c *risego.Context, store storage.Store) error {
	file, header, err := c.Request().FormFile("avatar")
	if err != nil {
		return err
	}
	defer file.Close()
	const key = "uploads/avatar.png"
	if err := storage.ValidateKey(key); err != nil {
		return err
	}
	return store.Put(c.Context, key, file,
		storage.WithContentType(header.Header.Get("Content-Type")),
		storage.WithMaxBytes(5<<20),
	)
}
```

本地驱动 `storage/local.New(root)` 把对象落在受控根目录；云驱动 `storage/s3` 是独立 module，默认不在核心依赖闭包内。框架自身不发外部请求，驱动不得接受用户可控 URL（S12）。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"
    - 没有 `Cache`/`Session`/`cookie()` 门面：`cache.Store`、`session.Store` 由 bootstrap 创建并显式传入，`Context` 只提供请求级的 `Session()`/`SetCookie()`/`ClearCookie()`。
    - 缓存未命中不是 null：`cache.Get` 返回 `errs.ErrMiss`，必须用 `errors.Is(err, errs.ErrMiss)` 判定；把未命中当空值会掩盖 Redis 故障（文档 05 §2.2 要求报错不静默）。
    - TTL 必须显式：没有"默认永久"；`cache.Forever` 是显式常量。Session Cookie 默认 `__Host-` 前缀强制 Secure，本地 HTTP 开发必须显式 `AllowInsecure`/`WithInsecure`，且不带到生产。
    - 分页依赖严格查询边界：`repo.Query(ctx)` 不带 `Limit/Page/NoLimit` 会构建期报错；`Count`/`Paginate` 之外不要假设隐式 `LIMIT 0`。TP 的 `paginate()` 无限查询习惯必须改成 `Paginate` 或显式 `NoLimit()`。
    - 分页 HTML 不是模型方法：`paginate.Links` 独立生成受控 `<ul class="pagination">`，`view` 不依赖 `paginate`，Web/Admin Starter 经 `WithViewFuncs` 显式注册 `pagination` 函数。
    - 上传不能直接 `move()` 到目标路径：对象键由业务生成并经 `ValidateKey` 白名单校验，大小上限用 `WithMaxBytes` + BodyLimit 双层约束；原始文件名与 Content-Type 均不可信。
    - 多语言不依赖全局语言包：`lang.Translator` 由 `WithTranslator` 注入，模板 `t` 函数需显式注册到 `view.Config.Funcs`。

## 常见错误与排查

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| 缓存读取拿到零值且无错误 | 把 `errs.ErrMiss` 当成功 | 用 `errors.Is(err, errs.ErrMiss)` 显式处理未命中 |
| Redis 不可用但业务继续 | 误配置了静默降级 | 检查驱动实现；框架要求故障返回错误 |
| Session 启动即 panic | Cookie 配置违反 `__Host-`/`SameSite=None` 规则 | 用默认 `__Host-session` + Secure，或本地显式 `AllowInsecure` |
| 登录后会话仍被固定 | 未调用 `Regenerate()` | 认证成功后立即轮换 ID |
| 并发请求丢失会话更新 | 自定义 Store 未实现 `VersionedStore` | 使用内置 memory/redis/database 驱动 |
| 查询构建期 `invalid_argument` | 顶层读未声明 `Limit/Page/NoLimit` | 用 `Paginate`/`First` 或显式 `NoLimit()` |
| 超出末页报错 | 手工按页码计算 offset | 用 `Paginate`，越界返回空集且元信息正确 |
| 上传被拒 `invalid_argument` | 对象键含 `..`、绝对路径或非法字符 | 用业务生成的键并先 `storage.ValidateKey` |
| 上传 413 | 超过 BodyLimit 或 `WithMaxBytes` | 调整上限或分片上传 |

## 相关章节

- [第 8 章 数据库](07-database.md)：严格查询边界、`Paginate`/`NoLimit` 与事务约束。
- [第 12 章 错误与日志](11-errors-logging.md)：`errs.ErrMiss` 与 413 映射。
- [第 14 章 验证](13-validation.md)：字段消息的 i18n 码。
- [第 17 章 扩展库](16-extensions.md)：`cache/redis`、`session/database`、`storage/s3` 的可选装配。
- 权威参考：[`docs/05-实施与质量验收规范.md`](../05-实施与质量验收规范.md) §2.2、[`docs/04-数据库与ORM设计规范.md`](../04-数据库与ORM设计规范.md) §6、`cache/`、`session/`、`lang/`、`paginate/`、`storage/` 源码。
