# 请求绑定与输入

适用版本：v1.8.2+（risego）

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
