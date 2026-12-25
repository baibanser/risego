# 路由与分组

适用版本：v2.1.0+（risego）

## 模块用途
ServeMux 更具体者胜；尾部斜杠默认严格。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
app.Routes(func(r *risego.Router) {
	r.Group("/api/v1", func(g *risego.Group) {
		g.Use(middleware.RequestID())
		g.Get("/users/{id}", ctrl.Show,
			risego.Use(authMW),
			risego.RouteName("users.show"),
			risego.Where("id", `\d+`))
	})
	r.Fallback(notFoundHandler, risego.Use(fallbackMW))
	r.Resource("/items", ctrl, risego.Use(authMW), risego.Where("id", `\d+`))
})
// 执行顺序：全局 → 父分组 → 子分组 → 路由选项 Use → Handler；Where 命中后校验，不匹配 404
// Resource 可选 Create/Edit/Patch 动作；PATCH 优先 Patch 否则 Update；Resource 不接受 RouteName
```

## 常见反例
参数语法混用文档外写法（:id 会被归一化但只教 {id}）；运行期才发现的路径冲突（冲突在注册期 panic）。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API：`ctx.Input`/`ctx.All`/`ctx.Only`/`ctx.Except` 仅用于旧 TP 迁移；新代码使用 `Bind`/DTO 与强类型读取器（`QueryInt`、`ParamInt64E`、`ParamUUID` 等）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## v1.4.0 新增（ADR-016）
```text
// 405 包络：路径命中但方法不符 → method_not_allowed + Allow 头
// Resource 子集注册：仅注册实现存在的方法
r.Resource("/users", ctrl) // 零方法集 panic
// 尾斜杠重定向（默认关闭）
risego.New(risego.WithTrailingSlashRedirect())
```

## 交付检查
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test . ./middleware -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
