# 认证与授权

适用版本：v1.6.0+（ risego）

## 模块用途
S03–S08 用例为门禁；登录后必须 Session.Regenerate()。

## 正确 API（可编译）
```go
app.Use(middleware.Session(store, session.Config{Secure: true}), middleware.CSRF())
app.Use(middleware.TokenAuth(issuer))
app.Use(middleware.RequirePermission("user.update"))
```

## 常见反例
JWT 当 Web 默认认证（Cookie+Session 才是）；CSRF 中间件后于 Session；Alg 白名单外 token。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API（Input/All 除外，仅迁移用）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。
