# 路由与分组

适用版本：v1.6.0+（ risego）

## 模块用途
ServeMux 更具体者胜；尾部斜杠默认严格。

## 正确 API（可编译）
```go
app.Routes(func(r *risego.Router) {
	r.Group("/api/v1", func(g *risego.Group) {
		g.Use(middleware.RequestID())
		g.Get("/users/{id}", ctrl.Show)
	})
})
```

## 常见反例
参数语法混用文档外写法（:id 会被归一化但只教 {id}）；运行期才发现的路径冲突（冲突在注册期 panic）。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API（Input/All 除外，仅迁移用）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## v1.4.0 新增（ADR-016）
```go
// 405 包络：路径命中但方法不符 → method_not_allowed + Allow 头
// Resource 子集注册：仅注册实现存在的方法
r.Resource("/users", ctrl) // 零方法集 panic
// 尾斜杠重定向（默认关闭）
risego.New(risego.WithTrailingSlashRedirect())
```
