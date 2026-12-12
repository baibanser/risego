# 项目结构与装配

适用版本：v1.5.0+（ risego）

## 模块用途
唯一装配点 bootstrap；模块间禁止 import 彼此 service。

## 正确 API（可编译）
```go
func New() *risego.App {
	app := risego.New(risego.WithAddr(":8080"), risego.WithDB(db))
	app.Use(middleware.Recover(), middleware.RequestID())
	app.Routes(routes.Register)
	return app
}
```

## 常见反例
任何全局容器、init() 副作用、App 之外的全局单例（D03）。业务经 App 取 DB（App.DB 仅供框架内部）。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API（Input/All 除外，仅迁移用）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。
