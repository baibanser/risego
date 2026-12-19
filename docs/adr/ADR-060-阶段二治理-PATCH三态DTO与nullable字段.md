# ADR-060：阶段二治理——PATCH 三态 DTO、Optional 反序列化与 nullable 字段

- 状态：已采纳（v1.7.24）
- 日期：2026-12-19
- 影响文档：CHANGELOG、README、docs/adr/README.md、docs/03-API设计规范.md、docs/04-数据库与ORM设计规范.md、orm、form.go、internal/scaffold、internal/templates/crud、api-surface

## 背景

`orm.Optional[T]` 已有三态表示（`None` 未设置 / `Some(v)` / `Null()` 显式 SQL NULL），但只能以 Go 代码构造，没有 JSON/表单反序列化能力，且 `go-playground/validator` 不能直接对泛型 `Optional` 字段执行 `validate` 规则（非指针 struct 的 `required`/`min` 等存在跳过或 panic 风险）。阶段一 CRUD 生成器只有 PUT 完整更新，缺少 PATCH 局部更新；生成迁移默认所有列 NOT NULL，无法表达显式 null 清空。

## 决策

1. **`orm.Optional[T]` 增加反序列化能力**
   - `UnmarshalJSON`：字段缺省不调用（保持 `None`）；`null` 解码为 `Null[T]()`；其他 JSON 值解码为 `Some(v)`；解码失败保持原状态并返回错误。
   - `UnmarshalText`：表单/query 场景出现该键即视为 `Some`，先按 JSON 值解析、失败再按 JSON 字符串解析（兼容 string/time/decimal 等），解析失败错误不改变状态；表单不表达显式 NULL。
   - 不增加 `MarshalJSON`（避免 `None`/`Null` 输出语义歧义）；输出读取继续使用 `IsSet/IsNull/Get`。
   - `form.go` 在嵌套 struct fail-fast 检查前识别 `encoding.TextUnmarshaler`（`time.Time` 特判优先保留），仅键存在时调用 `UnmarshalText`，缺失键保持零值/`None`；不改变既有嵌套 struct/切片/数组/map 行为。
2. **生成 CRUD PATCH 全链路**
   - `Patch<Name>Request` 仅包含 `Updatable` 字段，类型 `orm.Optional[T]`，tag `json/form` + `validate:"-"`；生成 `Validate() error`：全 `None` 返回 `invalid_argument`（空补丁）；非 `nullable` 字段 `Null` 返回 `invalid_argument`；`Some` 字段投影为 `*T` 校验结构保留 `UpdateValidateTag` 并调用现有 `validate.Struct`（别名导入避免包名冲突），`None`/`Null` 跳过字段规则。
   - 不修改核心 `validate.Struct` 契约，不直接给 `Optional` 字段挂 `validate` 规则。
   - `Patch<Name>Input` 字段 `orm.Optional[T]` + `db:"<column>"`；Service `Patch` 调用 `repo.UpdatePatch(ctx, id, orm.PatchOf[model.X](&in))` 后 `Find` 返回最新模型；Controller `ctx.Bind` 后显式调用 `req.Validate()`；路由生成 `PATCH /<table>/{id}` 并沿用显式 `auth` 包装。无 `Updatable` 字段时生成安全失败实现并保持编译。
3. **`:nullable` 字段规格**
   - `--field` 新增 `:nullable`（重复声明报错）；迁移列追加 `.Nullable()`；无 `default` 时 Create 校验 `required` 放宽为 `omitempty`（保留其余规则）。
   - 仅 `:nullable` 字段允许 PATCH 显式 `null`（ORM `Null()` 写 SQL NULL）；未声明字段由生成 `Validate()` 拒绝（422）。PUT 仍为完整更新零值语义，不因 `:nullable` 改为 null。
   - 当前生成模型字段为值类型，SQL NULL 经 ORM 现有映射读回零值；响应 DTO 的可空表示另立项，不改变 ORM 模型表示契约。
4. **关联脚手架边界（O07）**
   - 本轮不扩展 `--field` 生成 HasMany/HasOne/ManyToMany：单模型列规格无法可靠推断目标主键、外键列、中间表与租户策略（ADR-059 租户 fail-closed）；仅在 docs/04 明确当前只生成 BelongsTo，其余关系手工声明并给出四类完整最小示例。
5. **测试与文档**
   - 单测覆盖 `Optional` JSON/Text 三态、表单 PATCH 绑定、`UpdatePatch` 三态不变性；生成器测试覆盖 Patch DTO/Input/Validate/Controller/Service/Route、`:nullable`、敏感字段排除与安全失败；e2e 生成项目编译并运行生成的 validate PATCH 测试；文档增加更新选型配方与四类关系示例。

## 兼容性与影响

- 公开 API 仅新增 `Optional[T]` 的 `UnmarshalJSON`/`UnmarshalText` 方法；无移除/签名变更；`api-surface.json` 需重新生成。
- 既有 PUT `Update/UpdateFields`、`UpdatePatch` 三态语义及 `validate.Struct` 契约保持不变；未使用 `:nullable` 时生成迁移与列可空性不变。
- 使用 `--nullable` 的生成模型 SQL NULL 读回为零值属当前 ORM 值类型表示的已知限制，文档明确；需要响应中区分 null/zero 时应采用自定义可空 DTO 或另立项扩展。
- 测试覆盖：`orm/optional_json_test.go`、`form_bind_test.go`、`orm/version_patch_test.go`、`internal/scaffold/*_test.go`、`cmd/rise/main_test.go`、`e2e_rise_test.go`。
