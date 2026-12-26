# 认证与授权

适用版本：v2.0.0+（risego）

## 模块用途
S03–S08 用例为门禁；登录后必须 Session.Regenerate()。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
// 认证必须在 CSRF 之前；基础设施中间件放 UseInfrastructure（ADR-102）
app.Use(middleware.TokenAuth(issuer), middleware.Session(store, session.Config{Secure: true}), middleware.CSRF())
app.Use(middleware.RequirePermissionWithPolicy(auth.DefaultPolicy(), "user.update"))
```

## 常见反例
JWT 当 Web 默认认证（Cookie+Session 才是）；CSRF 中间件后于 Session；TokenAuth 放在 CSRF 之后导致合法 Bearer 被 403；Alg 白名单外 token。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API：`ctx.Input`/`ctx.All`/`ctx.Only`/`ctx.Except` 仅用于旧 TP 迁移；新代码使用 `Bind`/DTO 与强类型读取器（`QueryInt`、`ParamInt64E`、`ParamUUID` 等）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## 交付检查
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./auth/... ./middleware -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
