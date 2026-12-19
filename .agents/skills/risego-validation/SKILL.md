# 验证

适用版本：v1.8.2+（risego）

## 模块用途
错误消息 i18n 共用机制；未知 TP 规则 panic（启动期暴露）。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
validate.Struct(CreateUserRequest{})           // struct tag 权威
validate.FromRules(map[string]string{"u": "require|min:3"}).ValidateMap(m) // TP 兼容
```

## v1.7.24 关键契约（PATCH 校验）
- PATCH 请求 DTO 字段使用 `orm.Optional[T]`（缺键=None、`null`=Null、提交值=Some）+ `validate:"-"`；生成的 `Validate()` 仅对 `Some` 字段投影后调用 `validate.Struct`，空补丁或非 nullable 字段显式 `Null` 返回 `invalid_argument`（ADR-060）。
- 校验错误仍统一为 `*validate.Errors`（字段名按 `json`/`form` tag 解析）；`:nullable` 字段的 PATCH 语义由生成校验与 ORM 三态写共同保证。

## 常见反例
两套错误结构（共用 *validate.Errors）；required（TP require 已映射）。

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
- 运行相关测试：`go test ./validate/... . -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
