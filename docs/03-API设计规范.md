# 文档 03：RiseGo Framework API 设计规范

> 现行设计规范 · 总纲 §5/§6 的签名契约与 API 规范

---

## 0. 文档信息

| 项 | 内容 |
| --- | --- |
| 文档编号 | 03 |
| 版本 | 1.8.0（现行，随框架版本更新） |
| 状态 | 现行（持续维护，M0 初稿已作废） |
| 上游依据 | 《RiseGo Framework 建设方案》§2（决策 D01–D22）、§4、§5、§6、§7.2 |
| 关联文档 | 02《总体架构设计规范》、04《数据库与 ORM 设计规范》、06《错误模型与错误码规范》 |
| ADR | ADR-001、ADR-002、ADR-003、ADR-005、ADR-006 |

**约定**：

- `MUST / MUST NOT` 为强制约束，违反即 CI 失败；`SHOULD` 为默认做法，允许项目覆盖。
- 每个 API 签名标注状态：**已定**（M1 可直接实现，变更需走 ADR）/ **待定**（进 M1 前必须有结论）。
- 所有示例代码自 M1 起纳入 doctest（总纲 §13.6），不可编译即缺陷。

---

## 1. 范围

本文档定义 HTTP 层与跨层契约的全部公开 API 签名：

1. Handler 与 Context（§3、§4）
2. 响应方法（§5）
3. 错误 API（§6，类型与哨兵的完整规范见文档 06）
4. Router / Group（§7）
5. 请求绑定与输入读取器（§8）
6. 验证 API（§9）
7. 中间件 API（§10）
8. Service 层签名规范（§11，跨层契约）

QueryBuilder、ORM、事务等数据层 API 见文档 04。CLI、可观测性 API 不在本期规范内（M7/M8 前另行冻结）。

---

## 2. 全局规则

1. **包名约定**：`risego` 根包聚合 HTTP 层；错误类型与哨兵位于独立包 `errs`（ADR-001），根包 re-export。`database`、`orm`、`validate`、`cache`、`queue`、`errs` MUST NOT import 根包 `risego`（总纲 §3.4）。
2. **命名**：导出标识符用 Go 惯用短名（`Ctx` 除外，统一 `Context`）；缩写词保持一致（`ID`、`URL`、`HTTP`）。
3. **错误返回**：返回 `error` 的函数 MUST 遵循 Go 惯例（最后一个返回值）；框架自身 MUST 返回 `*errs.Error`（文档 06），MUST NOT 裸 `errors.New`。
4. **`any` 返回值**：仅允许出现在兼容层 API（§8.4）与响应 `data`；其余公开 API 禁止 `any` 返回值（总纲 §17 类型安全指标）。
5. **泛型边界**（D12）：Go 不支持泛型方法，统一采用「泛型类型 + 包级函数」形态。
6. **签名演进**：任何签名变更 MUST 附 ADR；v0.x 期间破坏性变更在 CHANGELOG 标注 `BREAKING`。

---

## 3. Handler

### 3.1 唯一合法形态

```text
// 已定
type Handler func(ctx *Context) error
```

规则：

1. `nil` handler 在注册期 panic，不允许运行期发现。
2. handler 返回非 nil error 时，缓冲响应 MUST 被丢弃（已 commit 的流式响应除外，见 §5.3），交由 ErrorHandler 映射（文档 06 §5）。
3. Controller 方法形态 `func (c *UserController) Show(ctx *risego.Context) error` 与 `Handler` 签名一致，可直接注册；Controller 不承担业务逻辑（总纲 §7.2）。

### 3.2 Controller 组织方式

```text
// 已定
type UserController struct {
	svc *service.User
}

func NewUserController(svc *service.User) *UserController { return &UserController{svc: svc} }

func (c *UserController) Index(ctx *risego.Context) error {
	page, err := c.svc.Paginate(ctx, ctx.QueryInt("page", 1), ctx.QueryInt("per_page", 15))
	if err != nil {
		return err
	}
	return ctx.Success("操作成功", page)
}
```

---

## 4. Context

### 4.1 类型

```text
// 已定
type Context struct {
	context.Context // 内嵌：*Context 满足 context.Context，可直接传给 Service
	// 非导出字段：request、buffered response、路由参数、session、locale 等
}
```

### 4.2 公开方法签名

| 签名 | 语义 | 状态 |
| --- | --- | --- |
| `Request() *http.Request` | 原始请求 | 已定 |
| `Response() *Response` | 缓冲响应，可读取/改写状态码与 Header | 已定 |
| `App() *App` | 只读访问 App；**MUST NOT 用于获取 DB 等应用级依赖**（App 持有 DB 仅供框架内部 migrate/healthz 使用，业务依赖经 bootstrap 注入，见文档 02 §6） | 已定 |
| `RequestID() string` | 本次请求 ID（中间件生成） | 已定 |
| `Logger() *slog.Logger` | 已附带 `request_id`/`trace_id` 字段的 logger | 已定（v1.4.0 E1 兑现：Trace 中间件 SetTraceID 同步 logger） |
| `Session() *session.Session` | 会话（M5 实装，签名不变；路线图 M5 为 Session/Cookie/CSRF 收口点） | 已定 |
| `Locale() string` | 当前 locale | 已定 |
| `User() any` | 当前认证用户；未认证返回 `nil`（M5 实装，签名不变） | 已定 |
| `TenantID() tenant.ID` | 当前请求租户（`middleware.TenantFromClaim`/`RequireTenant` 装配；每请求重置，未为空）；跨层隔离以标准 `context.Context` 的 `tenant.FromContext/Require` 为准（ADR-048） | 已定（v1.7.18 增量） |
| `SetTenantID(id tenant.ID)` | 由框架中间件/自定义认证装配租户；同时应写入 `tenant.WithID(c.Context, id)` | 已定（v1.7.18 增量） |
| `ResponseCommitted() bool` | 流式响应是否已 commit | 已定 |

**MUST NOT 提供**：`ctx.DB()`、`ctx.Cache()`、`ctx.Queue()` 等应用级依赖访问器（D03、总纲 §5.3）。

### 4.3 生命周期规则

1. `*Context` 生命周期仅限单请求（SEC-004 起不再池化）；handler 返回、响应写出后 MUST NOT 继续持有。
2. 异步任务 MUST 用 `context.WithoutCancel(ctx)` 派生新的标准库 `context.Context`，禁止把 `*Context` 传入后台 goroutine。
3. Service 层签名一律声明标准库 `context.Context`（D11），Controller 直接传 `ctx`（`*Context` 满足接口）。

---

## 5. 响应方法

### 5.1 签名表

所有响应方法返回 `error` 以便 `return` 链式写法。

| 签名 | 语义 | 默认状态码 | 状态 |
| --- | --- | --- | --- |
| `JSON(v any) error` | 裸 JSON，不加包络 | 200 | 已定 |
| `Success(msg string, data any) error` | 包络成功响应 | 200 | 已定 |
| `Created(msg string, data any) error` | 包络 + 201 | 201 | 已定 |
| `NoContent() error` | 空响应 | 204 | 已定 |
| `Error(err error) error` | 用错误映射写出（文档 06 §5） | 由错误决定 | 已定 |
| `Redirect(url string, code ...int) error` | 重定向；目标 MUST 为相对路径或白名单域（S13），显式 `code` MUST 为 3xx（非法返回 422） | 302 | 已定 |
| `View(name string, data any) error` | `html/template` 渲染；名称支持「去后缀 / 带后缀」双模（ADR-022） | 200 | 已定 |
| `Download(path, filename string) error` | 文件下载，支持 Range/ETag/RFC 5987 | 200 | 已定 |
| `Stream(contentType string, fn func(w io.Writer) error) error` | 流式输出，立即 commit | 200 | 已定 |
| `SSE(fn func(ev *SSEWriter) error) error` | Server-Sent Events，立即 commit | 200 | 已定 |
| `ServeHTTP(h http.Handler)` | 标准库 `http.Handler` 直写：先复制缓冲 Header 并标记 committed，再直写底层 ResponseWriter；首写状态码同步到 `Response` 供观测中间件读取，HEAD 丢弃 body（v1.7.7，ADR-031） | 由 h 决定 | 已定（v1.7.7） |

`*SSEWriter` 的方法面（`Event(name, data string) error`、`Retry(ms int)`）已于 M2 实装并冻结，状态：已定。

`View/Download/Stream/SSE` 与 `File/UploadedFile`（`OriginalName/Size/ContentType/Extension/Save`）均已于 M2 实装并纳入测试（§17 门禁）。

### 5.2 响应缓冲规则（D09）

1. 除 `Stream`/`SSE` 外，响应方法**只记录意图**，不写 `http.ResponseWriter`；handler 返回后框架统一写出。
2. 同一 handler 内多次设置响应，最后一次生效。
3. handler 返回非 nil error 时缓冲响应 MUST 被丢弃；已 commit（流式）时 MUST 只记录日志并断开连接。
4. `JSON` 与 `Success` 的区别 MUST 在文档显著提示：前者无包络，后者包 `code/message/data`。
5. 包络结构 MUST 可经 `WithEncoder(encoder Encoder)` 配置；编码失败降级为 500 纯文本。

```text
// 已定（实现见 response.go）
type Encoder interface {
	EncodeSuccess(code, message string, data any) ([]byte, error)
	EncodeError(e *errs.Error) ([]byte, error)
}
```

### 5.3 流式例外

`Stream`/`SSE` 一旦开始写入即 commitment 生效：`ctx.ResponseCommitted() == true`，后续 error 只能记录日志，MUST NOT 再改状态码。

### 5.4 直写响应与中间件交互（v1.7.7）

`ServeHTTP`、`Stream`、`SSE`、`Download`、`Static` 属于直写接口：先复制缓冲 Header 并标记
`ResponseCommitted()==true`，再直接写底层 `ResponseWriter`。

| 中间件 | 直写响应下的行为 |
| --- | --- |
| `Compress` | 只处理未 commit 的缓冲响应；直写/流式响应 MUST NOT 压缩（仍可带 `Vary` 之外不做处理） |
| `RequestTimeout` | 对 handler 的 `ctx` 设置 deadline；已 commit 的直写输出无法被撤销/改写，只影响后续未写出的处理 |
| `Trace` | 记录 span 属性与最终状态码；直写首写状态码同步到 `Response` 供其读取 |
| `AccessLog` / `Metrics` | 读取最终状态码（`ServeHTTP` 写出状态会同步）；panic 恢复依赖 `Recover` 位于观测中间件内侧时仍产生 500 记录 |
| `SecurityHeaders` | 直写前已写入的缓冲 Header（含安全头）由 `ServeHTTP`/flushHeaders 复制到底层响应 |

---

## 6. 错误 API

完整规范见文档 06。本节只列 HTTP 层用到的签名。

```text
// 已定（根包 re-export，实体位于 errs 包，ADR-001）
var (
	ErrNotFound     = errs.ErrNotFound
	ErrUnauthorized = errs.ErrUnauthorized
	ErrForbidden    = errs.ErrForbidden
	ErrConflict     = errs.ErrConflict
	ErrRateLimited  = errs.ErrRateLimited
	ErrTimeout      = errs.ErrTimeout
	ErrInternal     = errs.ErrInternal
	ErrInvalid      = errs.ErrInvalid
)

func NewError(code, message string, opts ...errs.Option) *errs.Error // 已定
func Wrap(err error, code, message string) *errs.Error               // 已定
```

`DefaultErrorHandler` 的映射表与「生产响应永不泄漏内部信息」硬性要求见文档 06 §5。

---

## 7. Router 与 Group

### 7.1 签名

```text
// 已定
func (app *App) Routes(fn func(r *Router))          // 注册期一次性调用
func (r *Router) Get(pattern string, h Handler)     // 同理有 Post/Put/Patch/Delete/Head/Options
func (r *Router) Group(prefix string, fn func(g *Group), opts ...GroupOption) *Group

// 已定
type Group struct{ /* ... */ }
func (g *Group) Use(mw ...Middleware)
func (g *Group) Get(pattern string, h Handler) // 同理其他方法
func Prefix(s string) GroupOption              // 子分组前缀
func Name(s string) GroupOption                // 分组名（v1 用于 route:list 展示）
```

### 7.2 契约

1. 参数语法统一 `{id}`；解析器同时接受 `:id` 并在注册期归一化，文档只教 `{id}`（已定）。
2. 底层映射 Go 1.22+ `ServeMux` 模式（`"GET /users/{id}"`，D02）；冲突在**注册期** panic，并打印两条冲突路由（已定）。
3. 优先级由 `ServeMux`「更具体者胜」决定，框架不自定义排序（已定）。
4. 尾部斜杠默认严格匹配（`/a` 与 `/a/` 严格区分，405 判定同样保持）；`WithTrailingSlashRedirect()` 仅在去尾斜杠后的路径存在已注册路由时重定向：GET/HEAD 用 301、其他方法用 308（保留方法语义）；重定向目标拒绝 `//host`、反斜杠与控制字符等站外/畸形形式，否则返回 404 包络（ADR-040）。
5. 命名路由与 URL 反向生成 v1.1（P1）；`{path...}` 多段通配反向生成保留 `/` 分段、逐段转义并拒绝 `.`/`..`/空段（ADR-040）；路由缓存 v2（P2）。
6. 资源路由 `r.Resource("/users", ctrl)` v1.1；v1 由 `rise make:crud` 展开为显式路由（已定）。生成路由位于 `app/<moduleDir>/routes/<resource>.go`，导出 `Register<Name>Routes(g *risego.Group, ctrl *controller.<Name>Controller, auth func(risego.Handler) risego.Handler)`，显式传入认证包装（starter 为 `routes.RequireAuth`），不依赖根 `routes` 私有 helper；`make:crud` 生成 GET 列表/详情、POST、PUT 完整更新与 DELETE 路由与对应 Controller/Service/Validate 链路；PATCH 三态 DTO（`orm.Optional[T]`：缺键不更新、显式 `null` 仅 `:nullable` 字段允许、提交值更新）及生成 `Validate()` 投影校验已由生成器支持（ADR-060），`ctx.Bind` 的 JSON/表单路径支持 Optional 三态反序列化。分组支持 `Group.Head/Options/Group/Static`（嵌套 `Group.Group` 继承父前缀与当前父中间件快照，执行顺序 父→子→路由）；分组前缀须 `/` 开头、禁止 `//` 并自动去尾斜杠；`Static` 不允许根/空前缀，`/prefix/` 与 `/prefix` 一致尝试 `index.html`（ADR-040）。
7. `r.Static("/assets", "./public")`：内部 `http.FileServer` 包路径规范化 + 符号链接拒绝（S11）（已定）。
8. `HEAD` 自动由 `GET` 路由承接并丢弃 body；`Group.Head/Options` 可显式注册；`OPTIONS` 在启用 CORS 中间件时自动响应（已定）。路由级中间件仍不支持（由全局/分组承担，ADR-040）；注册只能在 `App.Routes` 阶段，构建后注册/修改 panic。

---

## 8. 请求绑定与输入

### 8.1 Bind

```text
// 已定
func (c *Context) Bind(dst any) error
```

1. 来源按 `Content-Type` 决定**单一**来源：`application/json` → body；`application/x-www-form-urlencoded` / `multipart/form-data` → 表单；`GET/DELETE` → query。**不做多来源合并**（总纲 §5.5）。
2. 绑定成功后自动执行验证（§9）；失败返回 `*validate.Errors`（映射为 422，字段明细在 `data`）。
3. 绑定目标 MUST 为指针；非指针在运行期返回 `errs.ErrInvalid`。
4. **字段匹配规则与类型矩阵（v1.4.0 A1）**：表单/query 路径的字段匹配顺序为 `form` 标签 → `json` 标签 → 字段名小写；`form:"-"` 显式跳过。类型支持：

   | 目标类型 | 语义 |
   | --- | --- |
   | 标量（string/int/uint/bool/float） | 取首个值；解析失败 → `invalid_argument`（422，错误含字段路径） |
   | `time.Time` / `*time.Time` | RFC3339（与 JSON 路径 `encoding/json` 语义对齐）；空串/非法 → 422 |
   | 嵌套 struct | 展平递归（内层字段标签匹配顶层 key，gin/echo 事实标准）；嵌套字段自身携带 form/json 标签 → 报错（fail-fast） |
   | 切片 | **重复键**唯一语义（`?ids=1&ids=2`）；元素为标量或 `time.Time`；不做逗号拆分 |
   | 数组 | 同切片，长度必须精确匹配 |
   | map / func / chan / 接口 / 其他指针 | 不支持 → 422 报错（不做静默丢弃；map 请用兼容层 `Input/Only` 或业务层处理） |

   键缺失的字段保留零值。`json` 分支行为不受影响（`encoding/json` 自带错误处理）。

### 8.2 强类型读取器

| 签名 | 状态 |
| --- | --- |
| `Query(key string) string`、`QueryInt(key string, def int) int`、`QueryInt64(key string, def int64) int64` | 已定 |
| `Post(key string) string`、`PostInt64(key string) int64` | 已定（宽松兼容：缺失/非法/非整数返回 0；小数与大数不再截断失真） |
| `PostInt64E(key string) (int64, error)` | 已定（ADR-042：严格读取；缺失、小数、超范围或非法字符串 → `invalid_argument` 422） |
| `Param(key string) string`、`ParamInt64(key string) int64` | 已定（宽松兼容：缺失/非整数返回 0，与合法 0 不可区分） |
| `ParamInt64E(key string) (int64, error)`、`ParamUUID(key string) (string, error)` | 已定（ADR-042：缺失/非法/越界 → `invalid_argument` 422） |
| `Header(key string) string`、`Cookie(key string) string` | 已定 |
| `File(name string) (*UploadedFile, error)` | 已定（M2 实装） |

`*UploadedFile` 公开面（`OriginalName/Size/ContentType/Extension/Save`）M2 冻结，状态已定。

### 8.3 上传安全（S10）

上传 MUST 校验大小上限（默认 8MB，可配）：`WithMaxUpload` 控制整个请求体/上传总大小（经 `http.MaxBytesReader` 统一施加，超限映射 413 `payload_too_large`，v1.7.2）；扩展名白名单、内容嗅探（`http.DetectContentType`）、随机重命名保留扩展名；临时文件由框架在请求结束时清理。（已定）

### 8.4 兼容层（P1，文档标注「不推荐用于新代码」）

| 签名 | 语义 | 状态 |
| --- | --- | --- |
| `Input(key string, def ...any) any` | 按**固定顺序** body > form > query > path 查找（ADR-006）；与 TP `param()` 的 route > post > get 顺序不同，迁移对照表 MUST 标注 | 已定 |
| `All() map[string]any` | 合并输入集合；仅用于日志/审计 | 已定 |
| `Only(keys ...string) map[string]any` | 白名单裁剪，防批量赋值（S09） | 已定 |
| `Except(keys ...string) map[string]any` | 黑名单裁剪 | 已定 |

`Input` 返回 `any` 是全框架唯一允许的 `any` 读取返回值（总纲 §17 例外登记）。

---

## 9. 验证 API

```text
// 已定：权威实现（D08）
type Errors struct {
	Fields []FieldError // 导出字段
}
func (e *Errors) Error() string
func (e *Errors) Len() int

// 已定
type FieldError struct {
	Field   string
	Rule    string
	Message string
}

// 已定：TP 字符串规则适配器（兼容层）
type Rules map[string]string // 例：{"username": "require|min:3|max:30"}
func FromRules(rules Rules) RuleSet
```

契约：

1. 权威实现 `go-playground/validator/v10` + struct tag `validate:"..."`；字符串规则经 `FromRules` 翻译为同一套校验，共用 `*validate.Errors`（D08）。
2. TP 规则映射表（`require→required`、`min/max→字符串长度语义` 等）在 M1 实现时冻结并纳入文档 06 附录（已定）。
3. 支持规则集：required、长度、数值范围、email、uuid、手机号（可配正则）、url、regexp、confirmed、in、自定义验证器注册、中英消息（已定；`validate.Only` 场景 API 尚未实现，需要按场景区分时由调用方组合 `FromRules`/`Struct`）。
4. 两套写法 MUST NOT 产生两套错误 JSON。
5. 校验错误字段名（`Field`）与消息前缀解析顺序：`json` 标签名 → `form` 标签名 → Go 字段名（去 tag 选项；空值与 `-` 回退）；`FromRules`/`ValidateMap` 继续使用规则 map 的 key（R-04）。

---

## 10. 中间件 API

```text
// 已定
type Middleware func(next Handler) Handler
```

1. 执行顺序 = 全局 → 分组（父到子）→ 路由（已定）。
2. **不提供** `ctx.Next()`（避免双执行语义）；中间件 MUST `return next(ctx)` 严格单链（已定）。
3. 后置处理（改状态码、加头、压缩）通过 `defer` 或 `next` 返回后操作 `ctx.Response()` 实现，依赖 D09 缓冲模型（已定）。
4. 与 `net/http` 互操作（已定）：

```text
func WrapHTTP(h http.Handler) Middleware       // 已定：标准库 handler 转中间件
func (c *Context) ServeHTTP(h http.Handler)    // v1.7.7（ADR-031）：handler 内直写标准库处理器（/metrics、pprof 等）
```

> **修订（ADR-016，v1.4.0）**：原 §10.4 承诺的 `ToHTTPHandler(mw, h) http.Handler`
> 已从契约移除——冻结签名在无 App 上下文时无法正确实现（缓冲响应/错误映射/
> requestID 均为 App 内部能力），自由函数只能做残缺版。net/http 互操作保留
> `WrapHTTP` 单方向；Middleware + Handler → http.Handler 场景经 `(*App).Handler()`
> 与全局中间件注册达成。
>
> **修订（ADR-031，v1.7.7）**：`WrapHTTP` 与 `Context.ServeHTTP` 均先复制缓冲
> Header、标记 committed 并同步最终状态码；不再绕过安全头或导致重复写出。

5. v1 内置中间件清单（均已定，M2 实装）：`Recover`、`RequestID`、`AccessLog`、`SecurityHeaders`（v1.7.3 默认含 HSTS/Permissions-Policy/CSP，可覆盖/禁用）、`CORS`（v1.7.3 `AllowHeaders` 白名单与 `ExposeHeaders`）、`RateLimit(n, window)`/`RateLimitKey`/`RedisRateLimit`、`LoginRateLimitDual`（v1.7.3 纯 IP + IP+账号双层）、`RequestTimeout(d)`、`BodyLimit(n)`、`CSRF`（M5；v1.7.3：仅已验证主体跳过，JSON 仅接受 `X-Csrf-Token` 头）、`TokenAuth(issuer)`/`TokenAuthWithEnrich`（M5，认证中间件；与 `Session`、`RequirePermissionWithPolicy` 等组合使用）、`TenantFromClaim(claim)`/`RequireTenant()`（v1.7.18，ADR-048：从已认证主体 Extra 的 string claim 或自定义认证写入的标准 ctx 读取并校验租户，缺失/非法 401；不使用请求头/query 作为租户来源）；另含 `Session`、`Compress`、`Trace`、`Metrics`、`Locale` 等，完整清单以 `api-surface.json` 与 `middleware` 包导出为准。
6. panic 恢复边界：`Recover` MUST 覆盖 handler、中间件、监听器三个位置；Job 内 panic 由 worker 恢复（文档 05 失败矩阵）。

---

## 11. Service 层签名规范（跨层契约）

1. Service 第一个参数 MUST 为标准库 `context.Context`（D11）；禁止声明 `*risego.Context` 参数（已定）。
2. 应用级依赖经构造函数注入，MUST NOT 从 ctx 或全局获取（D03、P2/P3）（已定）。

```text
// 已定
type User struct {
	db    *database.DB
	cache cache.Store
}

func NewUser(db *database.DB, c cache.Store) *User

func (s *User) Paginate(ctx context.Context, page, perPage int) (*paginate.Result[model.User], error)
func (s *User) Create(ctx context.Context, in CreateUserInput) (*model.User, error)
```

3. Service MUST NOT：读 `http.Request`、写响应、依赖 `*risego.Context`；事务边界在 Service，事务经 `db.Transaction` 显式传参（D10，文档 04 §7）。
4. Controller → Service 返回 Model 时，Controller MUST 转 DTO 或显式投影后再响应（总纲 §7.3）。

---

## 12. API 签名状态总表

M0 退出标准核对依据。共 50 个签名/契约项：**已定 50，待定 0**。延迟实装项（M2/M5/M7）均已在标注列注明，签名本身不变。

| # | 签名/契约 | 状态 | 备注 |
| --- | --- | --- | --- |
| 1 | `type Handler func(ctx *Context) error` | 已定 | §3.1 |
| 2 | Controller 方法形态与注册 | 已定 | §3.2 |
| 3 | `Context` 类型（内嵌 context.Context） | 已定 | §4.1 |
| 4 | `Request/Response/App/RequestID/Logger/Session/Locale/User/ResponseCommitted` | 已定 | §4.2；User/Session M5 实装 |
| 5 | 禁止 `ctx.DB()` 等 | 已定 | §4.2 |
| 6 | Context 生命周期（每请求新建，不池化）与 `WithoutCancel` 派生规则 | 已定 | §4.3 |
| 7–16 | 响应方法 ×10 | 已定 | §5.1；File/SSEWriter M2 实装 |
| 17 | `Encoder` 接口 + `WithEncoder` | 已定 | §5.2 |
| 18 | 缓冲/丢弃/commit 规则 | 已定 | §5.2、§5.3 |
| 19–22 | 错误构造 API（NewError/Wrap/哨兵 re-export） | 已定 | §6、文档 06 |
| 23–30 | Router/Group 签名与 8 条契约 | 已定 | §7 |
| 31 | `Bind` 与单一来源规则 | 已定 | §8.1 |
| 32–36 | 强类型读取器 ×5 组 | 已定 | §8.2 |
| 37–40 | 兼容层 `Input/All/Only/Except` | 已定 | §8.4、ADR-006 |
| 41 | `Errors/FieldError/FromRules` | 已定 | §9 |
| 42 | TP 规则映射表 | 已定 | §9.2（M1 实现时冻结明细） |
| 43 | `Middleware` 签名与 6 条契约 | 已定 | §10 |
| 44 | `WrapHTTP`（ToHTTPHandler 经 ADR-016 移除） | 已定（修订） | §10.4 |
| 45 | 内置中间件清单 | 已定 | §10.5 |
| 46 | Service 签名规范 4 条 | 已定 | §11 |
| 47 | DTO/投影输出规则 | 已定 | §11.4 |
| 48 | `WithViewConfig` / `WithViewFuncs` / `view.Config` / `view.Renderer` | 已定（v1.6.0 M1–M4 实装） | §5.1、ADR-022 |
| 49 | `DevErrorHandler` / `App.ViewManager` / `view.TemplateInfo` / `view.ErrorLocation` / `view.Location` / `Manager.Check`·`Templates`·`Compiled` / `view:check`·`view:list` | 已定（v1.6.0 M4 实装） | ADR-023 |
| 50 | `(*Context).ServeHTTP(h http.Handler)`（直写标准库 handler） | 已定（v1.7.7） | §5.1、§10.4、ADR-031 |

---

## 13. 与总纲 §5 的差异索引

| 总纲原文 | 本文档处理 | ADR |
| --- | --- | --- |
| §5.2 错误哨兵位于 `package risego` | 类型与哨兵下沉至 `errs` 包，根包 re-export，保持用法不变 | ADR-001 |
| §8.3「`Select` 为正式名」 | 选列方法正式名为 `Field`；不提供 `Select` 别名（避免与 TP `select()`＝取多行的心智冲突）；本表在文档 04 §4 | ADR-002 |
| §9.4 `DispatchAfterCommit(ctx, event)` 自动检测 | 显式传 tx：`bus.DispatchAfterCommit(ctx, tx, event)`；自动检测语义删除 | ADR-003 |
| §5.3 Context 方法缺 `User()` | 补入，M5 实装 | — |
| 附录 B `Limit(0)` 视为不限制 | `Limit(0)`/负数一律报错；无限制读查询用显式 `NoLimit()` | ADR-005 |
| §5.5 `ctx.Input` 顺序 | 固定 body > form > query > path；TP `param()` 顺序差异写入迁移对照表 | ADR-006 |

## 14. doctest 示例（可编译，纳入 §13.6 门禁）

```go
package apidoc

import (
	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
)

// Show 是文档 03 §3.2 Controller 方法形态的可编译版本。
func Show(c *risego.Context) error {
	if c == nil {
		return errs.ErrInvalid
	}
	return c.Success("操作成功", nil)
}
```

---

## OpenAPI 文档生成（v1.7.15，ADR-038）

- 框架**不自动推导** handler 入参/出参；操作需显式登记。
- `openapi.Registry`（v1.7.7）保持原行为：`Add(method, path, Operation)` + `SchemaOf`（反射 `json` / `validate:"required"`；v1.7.15 起额外识别 `oneof` → enum、`email`/`url`/`uuid` → format），`Spec` 输出基础 OpenAPI 3.1（200 响应）。
- 新增 `openapi.Document`（`NewDocument`）：`Add(method, path, OperationSpec)` 支持多状态码 `Responses`、`RequestBodyRef`/`Resp.Ref` 引用 `components/schemas`（`DefineSchema`）、`SetServers`、`AddSecurityScheme`/`SetSecurity`；`ValidateRouter(router)` 单向校验已登记 operation 必须存在对应 method+path 路由（未登记路由不报错）；`JSON()` 校验所有 RequestBodyRef/Ref 均已经 `DefineSchema` 注册。示例见 `examples/blog-api/routes/openapi.go`（挂载 `/openapi.json`）。
- `Parameter` 路径参数仍自动补齐（`{id}`）；`Handler()` 仅输出 JSON，不含 UI。

