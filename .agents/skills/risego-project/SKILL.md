# 项目结构与装配

适用版本：v1.7.1+（ risego）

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

## 交付检查（v1.7.15）
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./internal/scaffold ./e2e_rise_test.go -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
