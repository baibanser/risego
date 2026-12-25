# 请求绑定与输入

适用版本：v2.0.3+（risego）

## 模块用途
S09：写操作使用 DTO + `ctx.Bind` 校验与白名单；读取器 QueryInt 带 default；路径参数用 `ParamInt64E`/`ParamUUID` 严格读取。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
var req CreateUserRequest
if err := ctx.Bind(&req); err != nil { return err } // *validate.Errors → 422
```

## 常见反例
反例（禁止）：多来源合并猜测（`Bind` 单一来源：JSON/表单/query 按 Content-Type）；在新代码中继续使用兼容层 `ctx.Input`/`ctx.Only`/`ctx.All`（仅旧 TP 迁移代码可用，返回 `any`）。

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
// ParamUUID：非法/缺失 → errs.ErrInvalid（422）
id, err := ctx.ParamUUID("id")
// Bind 不支持类型（map 等）→ 422（不再静默丢弃）
```

## 交付检查
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test . ./middleware -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。

## TP Hook 替代位置与开发调试（RG20-044 / ADR-080）
- 不新增通用 Hook/Behavior 总线或全局注册表：`app_init`→`bootstrap.New` 显式初始化；`app_dispatch`→最外层全局中间件/`Router.Fallback`；`app_begin`→全局中间件（RequestID/AccessLog/鉴权/限流）；`module_init`→`app/<module>/module.go` 的 `Register`；`action_begin`→路由/分组中间件或 Handler 前置；`view_filter`→响应中间件/模板函数；`app_end`→中间件 `next` 后收尾；`log_write`→`slog.Handler` 包装/OTel；`response_send`→`Stream`/`SSE` writer 包装或中间件后置；`response_end`→`AccessLog` 等收尾。领域事件用 `event.Bus`、写入/删除事件用 `orm.Hooks`、资源收尾用 `App.OnShutdown`/`bootstrap`。
- 开发环境仅显式装配 `risego.WithErrorHandler(risego.DevErrorHandler{})`：`view.*` 输出转义 HTML（`request_id`/路由模板/方法/路径/HTTP 状态/错误码/验证字段/完整 `cause` 链/定位）；非 `view.*` 保持默认 JSON 包络与状态码并附顶层 `debug`；流式已 commit 后不覆盖响应。生产 MUST 使用默认处理器（不泄漏 SQL/堆栈/内部路径）；不实现 Trace 工具栏。
