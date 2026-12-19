# ADR-069：CRUD 生成器质量修复与边界（Preload、事务原子、生成测试）

- 状态：已采纳（v1.8.0）
- 日期：2026-12-19
- 影响文档：internal/scaffold、internal/templates/crud、docs/04、docs/quickstart.md、README、e2e_rise_test.go、cmd/rise/docs_consistency_test.go

## 背景

第 1 批修复了敏感响应列，但 CRUD 生成器仍有缺口：生成的测试只有 validate 测试；BelongsTo 注册但 Find/Paginate 未预加载；PUT（Find+UpdateFields）与 PATCH（UpdatePatch+Find）不在事务内，存在读改写/返回非最新值竞态；接线片段不完整；`:nullable` 与 UUID 主键边界未在文档中明确。

## 决策

1. **Service 仓储工厂与关系预加载**：
   - 生成 `new<Name>Repo(exec database.Executor) *orm.Repository[model.X]`，集中 `orm.WithBelongsTo(...)` 等仓储选项，供 `New<Name>Service` 与事务内重建复用。
   - `Find` 与 `Paginate` 对声明的 BelongsTo 关系显式 `.Preload("<Field>")`；不默认 `WithAutoPreload`；关系选项（租户 fail-closed/UUID 等）留在工厂中，事务内传入 `tx` 重建保持隔离。
   - 响应 DTO 仍只包含本表非敏感字段（不嵌套关系，避免泄漏目标模型敏感列/目标 Controller 未生成时编译失败）。
2. **PUT/PATCH 事务原子**：
   - PUT 去掉前置 `Find`，在 `s.db.Transaction` 内使用 `new<Name>Repo(tx)` 执行 `UpdateFields`（零行仍由 ORM 返回 `ErrNotFound`），再在同一事务内 `Find` 返回最新模型。
   - PATCH 在 `s.db.Transaction` 内 `UpdatePatch` 后 `Find` 返回；成功或整体回滚。
   - 无更新字段的安全失败分支保持 `invalid_argument`；错误码/语义不变。
3. **生成无 DB 行为测试**：
   - 新增 `controller/<table>_test.go`：JSON marshal `to<Name>Response`，断言响应包含所有非敏感字段、不含凭据敏感列。
   - 新增 `routes/<table>_test.go`：`auth == nil` panic；构造最小 app 与测试 auth 包装（传入 nil controller），未认证请求返回 401；测试符号带 `<Name>` 防同包多资源冲突。
   - 不默认生成依赖真实 PostgreSQL 的 Service 测试；生成测试全部无 DB、无外部依赖，适配 e2e `GOPROXY=off` 与 3 分钟门禁；e2e 运行 `go test ./app/...` 覆盖 validate/controller/routes。
4. **接线片段**：与 ADR-068 一致，给出含根/模块 routes 别名与 `rootroutes.RequireAuth` 的完整片段。
5. **边界明确（本批不改类型契约）**：
   - `:nullable` 仍只影响迁移可空列、Create 校验放宽与 PATCH 显式 null；ORM 模型字段保持值类型，SQL NULL 读回零值，响应 DTO 不区分 NULL 与零值；需要区分请使用自定义 DTO/查询（后续独立 ADR）。
   - 主键生成固定 `int64`；UUID 主键生成本轮不做（需改 schema 函数默认值支持 e.g. `gen_random_uuid()` 与 `belongs=Struct` 目标主键规格），文档明确手工路径 `orm.UUIDModel` + `orm.WithUUIDPK` + `schema.UUID`/Raw，后续单独立项。

## 兼容性与影响

- 生成物行为变化（仅重新生成的新项目/新资源生效）：BelongsTo 读请求多一次目标表批量 IN 查询；PUT/PATCH 事务包裹两次语句；响应 DTO/路由 URL/HTTP 语义不变。
- 不修改框架公开 API 与 `api-surface.json`；已有生成项目需重新生成以采用新模板。

## 测试覆盖

`internal/scaffold/scaffold_test.go` / `crud_fields_test.go`（repo 工厂、Preload、事务调用、新测试文件、接线片段、敏感排除、默认路径负向断言）、`e2e_rise_test.go`（生成 `go test ./app/...` 与编译/文件清单/片段断言）、`cmd/rise/docs_consistency_test.go`（文档边界守卫）。
