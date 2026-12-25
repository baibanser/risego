# 验证

适用版本：v2.1.0+（risego）

## 模块用途
错误消息 i18n 共用机制；TP 兼容层 `validate` 标签与 `tp` 标签共用 `*validate.Errors`；`FromRulesE` 显式返回未知规则错误（旧 `FromRules` 兼容 panic），不静默跳过。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
validate.Struct(CreateUserRequest{})           // struct tag 权威（validate 优先于 tp）
rs, err := validate.FromRulesE(map[string]string{"u": "require|min:3"}) // TP 兼容（推荐；错误可处理）
rs = rs.Scene("edit").Only("u").Messages(map[string]string{"u.min": "至少 :1 个字符"})
err = rs.ValidateMap(m)
```

```text
v := validate.New(
    validate.WithRule("unique", uniqueFn), // 应用层闭包注入 DB/ctx；validate 不 import database/orm
    validate.WithMessages(map[string]string{"email.unique": "邮箱 :2 已存在"}),
)
err = v.Struct(req)                         // tp 标签可引用实例规则/消息
err = v.ValidateMap(ctx, rules, data)       // ctx 透传给 RuleFunc
app := risego.New(risego.WithValidator(v))  // ctx.Bind 优先使用实例；未配置/nil 回退默认
```

## 验证兼容层契约（RG20-027/028 已实现）
- `validate.Struct` 对同时存在 `validate` 与 `tp` 标签的字段以 `validate` 优先（含 `validate:"-"` 跳过 `tp`）；`tp` 仅用于无 `validate` 标签的顶层导出字段。
- `FromRulesE` 支持 `require/number/integer/float/boolean/email/array/accepted/alpha*/chs*/url/ip/mobile/idCard/zip/macAddr/activeUrl/in/notIn/between/notBetween/length/max/min/confirm/different/eq/egt/gt/elt/lt/date/dateFormat/regex/after/before/afterWith/beforeWith/requireIf/requireWith`；普通规则对 nil/空串跳过、默认返回全部字段错误；`activeUrl` 仅语法校验不联网。
- `RuleSet.Scene/Only/Append/Remove/Messages` 不可变，原对象可并发复用；保留旧 6 条规则 `FieldError.Rule` 命名（`required/min/max/email/url/oneof`）。
- 实例验证器 `validate.New(validate.WithRule(...), validate.WithMessages(...))` 不可变且可并发复用，无全局可变注册表；`risego.WithValidator(v)` 使 `ctx.Bind` 优先使用注入实例（nil/未配置回退默认）；多 App/实例隔离。
- `RuleFunc(ctx, value, param, data)`：nil 通过；普通 error 为字段校验失败（实例消息优先，否则错误文本）；`*errs.Error`/`context.Canceled`/`context.DeadlineExceeded` 作为系统错误向上传播；`ValidateMap` 透传 ctx，`Struct` 用 `context.Background()`；普通自定义规则空值跳过、`require*`（含 `requireCallback`）始终执行。
- `unique`/`requireCallback` 必须经实例 `WithRule` 注入（`FromRulesE`/未注入实例返回 `invalid_argument`，默认实例遇到未注入 `tp` 规则 fail-fast panic）；`WithRule` 非法名/覆盖内置/重复/nil 回调构造期 panic；上传文件类/`behavior` 不在验证核心。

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
