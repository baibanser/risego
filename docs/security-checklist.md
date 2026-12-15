# S01–S20 安全项 → 自动化用例映射（文档 05 §6 门禁核对表，v1.0.0-rc.1）

| # | 安全项 | 状态 | 用例/机制 |
| --- | --- | --- | --- |
| S01 | SQL 注入 | ✅ | `database/query_test.go: TestIdentifierRejected/TestWhereRawRequiresArgs`（标识符白名单 + 引号包裹 + 全参数化 + WhereRaw 强制绑定）；集成测试真实 PG |
| S02 | XSS | ✅ | `m2_http_test.go: TestViewTemplateEscaping`、`view_integration_test.go: TestViewConfigEscapesUserData`、`view/syntax_test.go: TestSyntaxAutoEscape`、`view/features_test.go: TestSyntaxCrossContextInclude`、`view/filters_test.go: TestFilterJSONEscaped`、`dev_error_test.go: TestDevErrorHandlerViewErrors`、`view/compat/thinkphp51/compat_test.go: TestThinkPHP51UnsupportedAndBoundaries`（html/template 自动转义，无 template.HTML 直通；开发错误页全量转义） |
| S03 | CSRF | ✅ | `middleware/csrf_test.go`（跨站表单 403/合法放行/Bearer 跳过） |
| S04 | Cookie | ✅ | `middleware/session_mw_test.go: TestSessionCookieSecurityAttrs`（HttpOnly/Secure/SameSite/__Host- 无 Domain） |
| S05 | Session 固定 | ✅ | `TestSessionFixationRegenerated`（登录轮换 ID + 旧 ID 失效）+ 双超时用例 |
| S06 | 密码 | ✅ | `crypt/argon2_test.go`（仅 argon2id；MD5/SHA1/bcrypt/argon2i 拒绝） |
| S07 | JWT | ✅ | `auth/auth_test.go`（alg 白名单/混淆/none/大小写/exp/aud/密钥长度/篡改） |
| S08 | 登录时序 | ✅ | `crypt/argon2_test.go: TestConstantTimeLoginPath`（VerifyOrDummy 同参数路径，比值 <3x） |
| S09 | 批量赋值 | ✅ | `Only/Except` 白名单裁剪 + 生成器 validate 标签（文档约定 + `cli_test`） |
| S10 | 文件上传 | ✅ | `m2_http_test.go: TestUploadSave`（大小/嗅探/白名单/随机命名/临时清理） |
| S11 | 路径穿越 | ✅ | `m2_http_test.go: TestStaticServeAndTraversalBlocked` + `storage/local/local_test.go`（静态与存储双路径，符号链接逃逸） |
| S12 | SSRF | ✅（评审） | 框架零外部请求（代码审计）；storage.URL 仅拼固定 base；SMTP 地址来自显式配置 |
| S13 | 开放重定向 | ✅ | `middleware/failure_matrix_test.go: TestRedirectOpenProtection`（绝对/协议相对/换行拒绝） |
| S14 | 限流 | ✅ | `middleware_test.go: TestRateLimit` + `middleware/ratelimit_redis_test.go`（Redis 滑动窗口驱动，miniredis） |
| S15 | 可信代理 | ✅ | `failure_matrix_test.go: TestRateLimitIgnoresXFF`（默认拒绝 XFF）+ `clientip_test.go: TestClientIPTrustedProxy`（WithTrustedProxies 配置后取最右非可信跳） |
| S16 | 安全头 | ✅ | `middleware_test.go: TestSecurityHeaders` |
| S17 | 错误泄漏 | ✅ | `app_test.go: TestPanicRecovered500/TestHandlerErrorDiscardsBuffer` + doc06 映射（Wrap 原文仅日志） |
| S18 | 日志脱敏 | ✅ | `failure_matrix_test.go: TestAccessLogNoBodyLogged`（策略级：日志/错误响应不含请求体与参数值） |
| S19 | 依赖安全 | ✅ | CI `govulncheck ./...` + go.sum 校验 |
| S20 | 密钥管理 | ✅ | `cli config:check`（必需变量 + 密钥强度 + .env 提示）+ `middleware/observability_test.go` |

结论：S01–S20 每项至少 1 个自动化用例或显式评审记录，§13.5 门禁 #2 满足。
