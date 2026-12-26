# S01–S20 安全项 → 自动化用例映射（文档 05 §6 门禁核对表，v1.0.0-rc.1）

| # | 安全项 | 状态 | 用例/机制 |
| --- | --- | --- | --- |
| S01 | SQL 注入 | ✅ | `database/query_test.go: TestIdentifierRejected/TestWhereRawRequiresArgs`（标识符白名单 + 引号包裹 + 全参数化 + WhereRaw 强制绑定）；集成测试真实 PG |
| S02 | XSS | ✅ | `m2_http_test.go: TestViewTemplateEscaping`、`view_integration_test.go: TestViewConfigEscapesUserData`、`view/syntax_test.go: TestSyntaxAutoEscape`、`view/features_test.go: TestSyntaxCrossContextInclude`、`view/filters_test.go: TestFilterJSONEscaped`、`dev_error_test.go: TestDevErrorHandlerViewErrors`、`view/compat/thinkphp51/compat_test.go: TestThinkPHP51UnsupportedAndBoundaries`、`view/l2_test.go: TestL2IncludeVarValue`、`paginate/links_test.go: TestLinksEscapingAndQueryPreservation/TestLinksAllowedAsTrustedTemplateFuncOnly`（html/template 自动转义，无 `raw`/`html` 或通用 `template.HTML` 直通；唯一受控例外是应用层显式注册的 `paginate.Links` 受信函数且全部 URL/参数/文案转义、越界钳制；开发错误页全量转义） |
| S03 | CSRF | ✅ | `middleware/csrf_test.go`（跨站表单 403/合法表单放行/已验证 Bearer 跳过/伪造 Bearer 不跳过/JSON 仅请求头且不消费 body） |
| S04 | Cookie | ✅ | `middleware/session_mw_test.go: TestSessionCookieSecurityAttrs`（HttpOnly/Secure/SameSite/__Host- 无 Domain）；`session/config_validate_test.go` + `session/convenience_test.go`（非 __Host- 关闭 Secure 需显式 AllowInsecure；CookieName/Path/Domain 注入拒绝、`__Secure-` 必须 Secure）；`cookie_test.go`（`SetCookie/ClearCookie` 默认安全属性、`__Host-`/`SameSite=None` 规则、非法输入 panic、缓冲写出/流式边界）；`middleware/session_buffer_test.go`（Session 经缓冲 Header 写 Cookie，流式 commit 后不写头） |
| S05 | Session 固定 | ✅ | `TestSessionFixationRegenerated`（登录轮换 ID + 旧 ID 失效）+ 双超时用例；`session/session_test.go` Regenerate 保存失败保留旧会话 |
| S06 | 密码 | ✅ | `crypt/argon2_test.go`（仅 argon2id；MD5/SHA1/bcrypt/argon2i 拒绝；版本与 m/t/p/盐/哈希长度边界） |
| S07 | JWT | ✅ | `auth/auth_test.go`（alg 白名单/混淆/none/大小写/exp/aud/密钥长度/篡改）；`auth/s02_jwt_test.go`（nbf/leeway/长度上限/RSA≥2048/kid 轮换/jti 吊销/Extra 声明） |
| S08 | 登录时序 | ✅ | `crypt/argon2_test.go: TestConstantTimeLoginPath`（VerifyOrDummy 同参数路径，比值 <3x） |
| S09 | 批量赋值 | ✅ | `Only/Except` 白名单裁剪 + 生成器 validate 标签（文档约定 + `cli_test`） |
| S10 | 文件上传 | ✅ | `m2_http_test.go: TestUploadSave` + `s04_input_test.go: TestUploadSaveHardening`（大小/嗅探/白名单/危险扩展默认拒绝/0600·0700 权限/随机命名/临时清理） |
| S11 | 路径穿越 | ✅ | `m2_http_test.go: TestStaticServeAndTraversalBlocked`（os.Root 边界）+ `storage/local/local_test.go`（符号链接逃逸）+ `s04_input_test.go: TestStaticCacheControlAndIndex` |
| S12 | SSRF | ✅（评审 + 配置约束） | 框架本身不发起未配置的外部请求；存在 OIDC（discovery/token/JWKS）、SMTP、storage/s3 等显式配置外呼，须仅使用受信 HTTPS 端点并设置超时/重定向/限流；storage.URL 仅拼固定 base。v1.7.9 起 OIDC 默认强制 HTTPS（本地测试显式 `AllowInsecureHTTP: true`）、限制重定向、未知 `kid` JWKS 拉取冷却/单飞、token 长度上限与多 `aud` `azp` 校验（`auth/oidc/oidc_test.go`） |
| S13 | 开放重定向 | ✅ | `middleware/failure_matrix_test.go: TestRedirectOpenProtection`（绝对/协议相对/换行拒绝）+ `TestRedirectRejectsBackslash`（反斜杠变体拒绝） |
| S14 | 限流 | ✅ | `middleware_test.go: TestRateLimit` + `middleware/ratelimit_redis_test.go` + `middleware/auth_test.go: TestLoginRateLimitDual`（账号+纯 IP 双层） |
| S15 | 可信代理 | ✅ | `failure_matrix_test.go: TestRateLimitIgnoresXFF`（默认拒绝 XFF）+ `clientip_test.go: TestClientIPTrustedProxy`（WithTrustedProxies 配置后取最右非可信跳） |
| S16 | 安全头 | ✅ | `middleware_test.go: TestSecurityHeaders` + `security_s01_test.go: TestSecurityHeadersDefaultsAndOverrides / TestCORSAllowHeadersFilterAndExpose`（默认 HSTS/Permissions-Policy/CSP 与可覆盖） |
| S17 | 错误泄漏 | ✅ | `app_test.go: TestPanicRecovered500/TestHandlerErrorDiscardsBuffer` + `app_db_test.go: TestReadyzParallelAndSanitized`（readyz 脱敏）+ doc06 映射（Wrap 原文仅日志） |
| S18 | 日志脱敏 | ✅ | `failure_matrix_test.go: TestAccessLogNoBodyLogged`（策略级：日志/错误响应不含请求体与参数值） |
| S19 | 依赖安全 | ✅ | CI `govulncheck ./...` + go.sum 校验 |
| S20 | 密钥管理 | ✅ | `cli config:check`（必需变量 + 密钥强度 + .env 提示）+ `middleware/observability_test.go` |

结论：S01–S20 每项至少 1 个自动化用例或显式评审记录，§13.5 门禁 #2 满足。


## v1.7.7 企业能力安全门禁（增量）

| 项 | 机制/用例 |
| --- | --- |
| 全局中间件错误观测/CSRF 私有标记 | `middleware/p07_observability_test.go`、`middleware/csrf_test.go`（`SetUser` 不绕过、multipart `_csrf`） |
| OIDC | `auth/oidc/oidc_test.go`：PKCE、nonce/iss/aud/exp/nbf、签名篡改、RS256/ES256 kid 轮换 |
| MFA TOTP | `auth/mfa/mfa_test.go`：RFC 6238 测试向量、时间窗、重放防护 |
| 审计日志 | `audit/audit_test.go`：字段白名单/不记录请求体/sink 失败隔离 |
| SMTP 头注入 | `mail/mail_test.go`：To/Cc/Subject/From CR/LF 拒绝 |
| 供应链 | release workflow：Syft SBOM + Cosign keyless 签名；codeql/gitleaks security workflow |
| DAST 基线 | `scripts/dast-baseline.sh`（显式 `--template api`；安全头、/metrics 401、CSRF 403、404 包络） |
| 外部渗透测试 | 发布前人工检查项（release-checklist） |

## v1.7.9 评审整改安全门禁（增量，ADR-034）

- **OIDC**：默认强制 HTTPS（本地测试显式 `AllowInsecureHTTP: true`）、重定向次数/scheme 限制、JWKS singleflight/冷却/负缓存与 `Cache-Control` max-age（60s–1h）、token 长度上限、多 `aud` `azp` 校验；`LoginState`/`StateStore`/`MemoryStateStore`/`AuthCodeURLWithState` 可选辅助，`Callback` 强制非空 code_verifier/nonce（`auth/oidc` 测试）。state/nonce 必须绑定浏览器会话并单次消费，多实例使用共享 Store。
- **RBAC 缓存多实例边界**：`NewStoreWithCache` 已标记 Deprecated，仅限单实例且共用同一 Store；多实例/多进程必须使用实时查库的 `NewStore`（`auth/rbac/store.go`）。
- **MFA**：新增 `Config.Strict=true` 允许 `Skew=0` 严格仅当前时间步（默认仍 ±1）；多实例重放防护需共享 ReplayGuard。
- **数据层/迁移**：连接池默认值 20/2/30m；查询超时与启动重试默认关闭、仅显式选项启用；迁移预构建全部迁移后执行、checksum 不一致拒绝、锁等待超时参数化；PostgreSQL DDL 事务回滚与迁移失败恢复核对步骤见 `docs/04` §8 与 `docs/db-dialects.md`。
- **异步边界**：OnCommit 默认有界执行器（队列满降级独立 goroutine 执行并记 Warn，不丢弃；ADR-042/ADR-050 可选 Sync 同步降级与失败观察器），audit 可选 `WithAsyncBuffer` 异步有界队列、`WithPath` 脱敏、`WithObserver` 结果回调；关键事件使用 `queue.DispatchTx`。
- **脚手架**：生成 CRUD 与 `/admin` 默认经共享 `routes/auth.go requireAuth`（未认证 401），分页 `per_page` clamp 1..100；starter 地址变量 canonical `RISEGO_APP_ADDR`。
- **ORM 分页**：`Paginate perPage` 与 `CursorPaginate limit` 上限 100（超限 `invalid_argument`）。
- **发布门禁**：`release.yml` 的 `security` job 复用 `security.yml`（CodeQL/gitleaks/DAST），`release` needs `[verify, security]` 并执行 `scripts/version-check.sh --release`。
- **认证能力边界**：JWT `jti` 吊销仅 `WithRevocationCheck` 回调（多实例需业务提供共享吊销源）；MFA 不生成恢复码，`MemoryReplayGuard` 仅单实例（多实例需共享 `ReplayGuard`）。


## v1.7.11 企业级审查整改安全门禁（ADR-036）

- **错误映射与状态码**：数据库超时/取消映射 504 `timeout` / 499 空响应（`wrapDBMessage`、`DefaultErrorHandler`）；`WithStatus` 仅接受 100..599、`Redirect` 仅接受 3xx、`writeErrorEnvelope`/`writeBuffered` 非法状态兜底 500（`database/errors_test.go`、`errors_test.go`、`errs/errs_test.go`、`response_status_internal_test.go`）。
- **panic 隔离**：`cache.Remember` loader/Store/Codec panic 转为 `internal_error` 并清理 flight（`cache/cache_test.go`）；异步审计 sink/observer panic 隔离且 worker 持续工作（`audit/audit_test.go`）。
- **指标/Starter 安全默认**：HTTP `method` 标签归一 `OTHER`（`metrics/metrics_test.go`）；Starter `/metrics` 仅在 `METRICS_TOKEN` 非空时注册；`RISEGO_AUTH_SECRET` 可选启用 TokenAuth；`REDIS_ADDR` 可选 Redis Session（`internal/scaffold/scaffold_test.go`、`scripts/dast-baseline.sh`）。
- **OIDC 内存状态**：`MemoryStateStore` 过期清理与容量上限 4096（`auth/oidc/state_internal_test.go`）；多实例仍需共享 Store。
- **队列停机**：`WithShutdownTimeout` 默认 30s drain，超时取消在途任务并显式重排，避免依赖租约过期（`queue/worker_unit_test.go`、`queue/integration_test.go`）。
- **边界校验**：Upsert 空参数、Dispatch nil、迁移重复/空名称/未知已应用/回滚 checksum 不一致均显式报错（`database/query2_test.go`、`queue/dispatch_validation_test.go`、`migrate/checksum_test.go`）。
- **静态与依赖安全**：`.golangci.yml` 启用 `gosec`（测试夹具排除）；govulncheck、CodeQL、gitleaks、DAST 流程保持。

## v1.7.15 增补（ADR-038/ADR-039）

- Session Flash 保留键 `_risego_flash_new/_old` 不向业务复用；memory 驱动深拷贝嵌套 map 并处理 CAS 老化冲突。
- 存储对象上传：`storage.WithMaxBytes` 上限（含 `MaxInt64` 边界）与 local 文件 0600/目录 0700、ctx 取消清理；S3 真实端点联调经环境变量显式启用。
- 邮件：握手失败关闭连接；DATA 命令后仅明确 4xx 重试，网络不确定状态不重发；正文接受后 QUIT 失败不报失败。
- 配置/运维：`doctor --config` 与 Starter 模板字段一致并由跨组件测试锁定；`queue:work --once`/`schedule:run --once` 响应信号并返回后端错误。
- 示例：blog-api Web 写路由启用 Session+CSRF（`_csrf` hidden 字段），API 分组保持 Bearer/RBAC。

## v1.7.18 多租户安全门禁（ADR-048）

- **租户来源**：`middleware.TenantFromClaim(claim)` 只从已认证主体 `Principal.Extra` 的字符串 claim 读取并校验租户（`tenant.Validate`）；不信任 `X-Tenant-ID` 等请求头或 query 参数；Cookie/Session/自定义认证经 `middleware.RequireTenant()` 校验标准 ctx。
- **失败关闭**：租户仓储缺失/非法租户返回 401 且不执行 SQL；跨租户 `Create`/`Save`/`Upsert` 返回 403；跨租户 `Find`/更新/删除/恢复 0 行 → `ErrNotFound`；构造/终结 ctx 租户不一致 `invalid_argument`。
- **防绕过**：`database.QueryBuilder.ScopeWhere` 把用户条件整体加括号后 AND 租户条件，`WhereOr` 无法绕过；`Insert`/`InsertGetID`/`InsertAll` 携带 `ScopeWhere` 返回 `invalid_argument`，`Upsert` 要求作用域列同时进入 `data` 与 `conflictCols` 且值匹配（N-02/ADR-055，不静默忽略）；`Unscoped()` 不解除租户；`UpdateByID(s)` 禁止更新租户列；租户仓储 `Upsert` 要求冲突列含租户列且禁止更新租户列。
- **测试**：`tenant/tenant_test.go`、`middleware/tenant_test.go`、`database/scope_test.go`、`orm/tenant_test.go`、`orm/tenant_integration_test.go`（真实 PostgreSQL 跨租户隔离/OR 绕过/Upsert 隔离）。
- **边界**：Join 附加表须显式 `Builder.ScopeWhere`；原生 `DB.Query/Raw/Exec` 与 `LoadManyToMany` 中间表不自动过滤；后台任务使用租户仓储须在 ctx 携带租户。多租户不替代 RBAC/授权。

## 2026-12-26 架构/性能/统一性审查治理（ADR-102）

- **健康检查与监控端点隔离业务链**：内置 `/healthz`、`/readyz` 与自鉴权 `/metrics` 仅应用 `App.UseInfrastructure` 基础设施链，不受全局 `TokenAuth`/`RateLimit`/`Session`/`CSRF` 影响；Starter `/metrics` 自身以 `METRICS_TOKEN` 常量时间校验（`review_arch_perf_test.go`、`scripts/dast-baseline.sh`、e2e）。
- **错误响应实体头与 SSE 注入**：`Response.Abandon`/错误包络清理旧 `Content-Length`/`ETag`/`Content-Encoding` 等实体头；SSE `data` 归一 CR/CRLF、`event` 换行清洗（`review_arch_perf_test.go`）。
- **请求体上限顺序无关**：`Context.SetBodyLimit` 记录最严上限并统计已读字节，CSRF/表单预解析在前仍返回 413（`review_arch_perf_test.go`、`middleware_security` 复现用例）。
- **中间件顺序与上下文恢复**：`TokenAuth` MUST 在 `CSRF` 之前；`RequestTimeout`/`Trace` 经 `Context.SetContext` 同步请求上下文并在返回时恢复（`middleware/review_trace_test.go`）。
- **统一性**：`SetUser`/`SetTenantID` 单一数据源、内存/Redis 限流 `Retry-After` 同口径、405 `Allow` 含 `HEAD` 且遵循 `Where`、`.env` 引号行尾注释（`review_arch_perf_test.go`、`middleware/review_arch_perf_test.go`、`config/dotenv_test.go`）。
- **资源卫生**：静态目录 `os.Root` 随 `StageClose` 关闭、`WithMaxUpload(<=0)` 构造期 panic（`review_arch_perf_test.go`）。

## 2026-12-26 四维评审治理（ADR-103）

- **OIDC 重定向凭证防护**：`Exchange` 专用客户端不跟随重定向（令牌端点 307/308 视为失败），通用策略限制跨源重定向同源；`verifySignature` 校验 ECDSA 曲线与算法匹配，`matchKey` 兜底分支过滤 `Use`/`Alg`（`auth/oidc/review_csp_maint_test.go`、`auth/oidc/review_csp_maint_internal_test.go`）。
- **身份上下文一致性**：`SetUser(nil)`/切换自定义主体经 `(*auth.Principal).ClearContext` 清除旧 Principal，`auth.Can` 不再放行旧权限；`SetUser`/`SetTenantID`/`SetContext` 同步 `Request().Context()`，`restore` 保留内层身份/租户（`review_csp_maint_test.go`）。
- **MFA 重放防护**：`ReplayGuard` key 为域分离 SHA-256 摘要（不含明文 secret）；TTL 按命中 counter 最后可接受时刻覆盖完整 Skew 窗口；非整秒/`<1s` `Period` 返回 `invalid_argument`/`false`；`mfa.NewAttemptLimiter` 提供内置失败计数/锁定校验器（内存单实例，多实例配合共享限流）；业务限流要求见包文档（`auth/mfa/review_csp_maint_test.go`、`auth/mfa/review_csp_maint_internal_test.go`）。
- **边界与资源**：`SetBodyLimit` 恰好等限不误报 413；`Session.Set` 兼容外部 Store 返回 nil `Values`；`schedule.Runner` 停机硬超时返回 `timeout` 且 `RunOnce` 透传调用方取消；`rbac` 兼容缓存有界且返回副本（`review_csp_maint_test.go`、`session/review_csp_maint_test.go`、`schedule/review_csp_maint_test.go`、`auth/rbac/review_csp_maint_internal_test.go`）。
- **门禁与契约**：基础设施端点 405 仅走基础设施链；`Compress` 跳过 206 且不重复 `Vary`；`coverage-check.sh` 使用 `mktemp`；`bench-check.sh` 默认同机配对/禁吞错/缺失新增基准 `SKIP`（`review_csp_maint_test.go`、`middleware/review_csp_maint_test.go`、`scripts/`）。
