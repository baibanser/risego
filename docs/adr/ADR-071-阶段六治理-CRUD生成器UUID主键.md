# ADR-071：CRUD 生成器 UUID 主键支持（阶段六）

- 状态：已采纳（v1.8.0）
- 日期：2026-12-20
- 影响：docs/04、README、AGENTS、llms、docs/quickstart、docs/05、.agents/skills/risego-project、internal/templates/starter/README.md.tmpl、internal/scaffold、internal/templates/crud、cmd/rise、e2e_rise_test.go、cmd/rise/docs_consistency_test.go

## 背景

F-09 要求 CRUD 生成器支持 UUID 主键；ADR-069 将 `--uuid` 延后为独立事项。默认主键仍须保持 int64 自增，不能改变既有项目与生成物。

## 决策

1. 新增显式开关 `rise make:crud <Name> --uuid`，默认行为不变；`internal/scaffold` 增加 `CRUDOptions{UUIDPK bool}` 与 `MakeCRUDWithOptions`，既有 `MakeCRUD` 委托零值选项。
2. 生成物契约：
   - Model 嵌入 `orm.UUIDModel`（`ID string`）。
   - Migration 使用 `t.UUID("id")` + `t.PrimaryKey("id")`，并通过 `b.Raw` 执行 `ALTER TABLE "..." ALTER COLUMN "id" SET DEFAULT gen_random_uuid()`（规避 `Column.Default` 字符串引号语义，ADR-070）。
   - Service 的 `new<Name>Repo` 添加 `orm.WithUUIDPK[model.<Name>]()`，事务内同样经该工厂重建；Find/Update/Patch/Delete 的 id 参数为 `string`。
   - Controller 响应 `ID string`，路径参数使用 `ctx.ParamUUID("id")`，Location 直接使用 `m.ID`。
   - 生成测试使用 UUID 示例主键并在响应测试中断言 `id`。
   - `belongs=Struct` 的目标仓储选项不由 `--uuid` 推断；目标为 UUID 主键时仍需按文档手工调整。
3. 不新增公开 Go API；`CRUDOptions` 位于 internal 包，CLI 参数不是 Go API，`api-surface.json` 不变。

## 测试

- `internal/scaffold/crud_uuid_test.go`：`--uuid` 生成物内容断言与默认 int64 不回归断言。
- `e2e_rise_test.go`：端到端项目生成 `Session --uuid`（含 nullable/secret 字段），编译与生成物 `go test ./app/...` 通过并校验文件清单。
- 文档守卫同步 CLI `--uuid` 与生成物约定。
