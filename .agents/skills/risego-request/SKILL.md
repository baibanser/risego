# 请求绑定与输入

适用版本：v1.7.1+（ risego）

## 模块用途
S09：写操作用 Only/白名单；读取器 QueryInt 带 default。

## 正确 API（可编译）
```go
var req CreateUserRequest
if err := ctx.Bind(&req); err != nil { return err } // *validate.Errors → 422
```

## 常见反例
多来源合并猜测（Bind 单一来源：JSON/表单/query 按 Content-Type）；兼容层 ctx.Input 用于新代码。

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
// ParamUUID：非法/缺失 → errs.ErrInvalid（422）
id, err := ctx.ParamUUID("id")
// Bind 不支持类型（map 等）→ 422（不再静默丢弃）
```

## 交付检查（v1.7.15）
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./form.go ./middleware -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
