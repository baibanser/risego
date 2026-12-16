# S01–S20 安全项 → 自动化用例映射（文档 05 §6 门禁核对表，v1.0.0-rc.1）

| # | 安全项 | 状态 | 用例/机制 |
| --- | --- | --- | --- |
| S01 | SQL 注入 | ✅ | `database/query_test.go: TestIdentifierRejected/TestWhereRawRequiresArgs`（标识符白名单 + 引号包裹 + 全参数化 + WhereRaw 强制绑定）；集成测试真实 PG |
| S02 | XSS | ✅ | `m2_http_test.go: TestViewTemplateEscaping`、`view_integration_test.go: TestViewConfigEscapesUserData`、`view/syntax_test.go: TestSyntaxAutoEscape`、`view/features_test.go: TestSyntaxCrossContextInclude`、`view/filters_test.go: TestFilterJSONEscaped`、`dev_error_test.go: TestDevErrorHandlerViewErrors`、`view/compat/thinkphp51/compat_test.go: TestThinkPHP51UnsupportedAndBoundaries`（html/template 自动转义，无 template.HTML 直通；开发错误页全量转义） |
| S03 | CSRF | ✅ | `middleware/csrf_test.go`（跨站表单 403/合法表单放行/已验证 Bearer 跳过/伪造 Bearer 不跳过/JSON 仅请求头且不消费 body） |
| S04 | Cookie | ✅ | `middleware/session_mw_test.go: TestSessionCookieSecurityAttrs`（HttpOnly/Secure/SameSite/__Host- 无 Domain）；`session/config_validate_test.go`（非 __Host- 关闭 Secure 需显式 AllowInsecure） |
| S05 | Session 固定 | ✅ | `TestSessionFixationRegenerated`（登录轮换 ID + 旧 ID 失效）+ 双超时用例；`session/session_test.go` Regenerate 保存失败保留旧会话 |
| S06 | 密码 | ✅ | `crypt/argon2_test.go`（仅 argon2id；MD5/SHA1/bcrypt/argon2i 拒绝；版本与 m/t/p/盐/哈希长度边界） |
| S07 | JWT | ✅ | `auth/auth_test.go`（alg 白名单/混淆/none/大小写/exp/aud/密钥长度/篡改）；`auth/s02_jwt_test.go`（nbf/leeway/长度上限/RSA≥2048/kid 轮换/jti 吊销/Extra 声明） |
| S08 | 登录时序 | ✅ | `crypt/argon2_test.go: TestConstantTimeLoginPath`（VerifyOrDummy 同参数路径，比值 <3x） |
| S09 | 批量赋值 | ✅ | `Only/Except` 白名单裁剪 + 生成器 validate 标签（文档约定 + `cli_test`） |
| S10 | 文件上传 | ✅ | `m2_http_test.go: TestUploadSave` + `s04_input_test.go: TestUploadSaveHardening`（大小/嗅探/白名单/危险扩展默认拒绝/0600·0700 权限/随机命名/临时清理） |
| S11 | 路径穿越 | ✅ | `m2_http_test.go: TestStaticServeAndTraversalBlocked`（os.Root 边界）+ `storage/local/local_test.go`（符号链接逃逸）+ `s04_input_test.go: TestStaticCacheControlAndIndex` |
| S12 | SSRF | ✅（评审） | 框架零外部请求（代码审计）；storage.URL 仅拼固定 base；SMTP 地址来自显式配置 |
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
| DAST 基线 | `scripts/dast-baseline.sh`（安全头、/metrics 401、CSRF 403、404 包络） |
| 外部渗透测试 | 发布前人工检查项（release-checklist） |
