# QueryBuilder 与事务

适用版本：v2.0.0+（risego）

## 模块用途
标识符白名单 + 参数化；WhereIn 空切片恒假 1=0。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
	_, err := tx.Table("orders").Insert(ctx, map[string]any{"amount": 1})
	return err
})
```

## v1.7.24 关键契约（范围与事务）
- 默认入口以 `docs/04-数据库与ORM设计规范.md` §0.1 为准：业务模型查询默认 ORM（`Find`/`Query...Get/First/Paginate`），跨表/报告/原生 SQL 才用 QueryBuilder 或 `database.QueryAs[T]`/`Scan[T]`；`UpdateByIDs` 仅后台批量更新。
- 顶层读查询默认严格（ADR-086）：未声明 `Limit`/`Page`/`NoLimit` 在构建期返回 `invalid_argument`、不执行 SQL；无限读取必须显式 `NoLimit()`；`Limit(n<=0)`/非法分页报 `invalid_argument`；`Limit`/`Page`/`NoLimit` 后调用者覆盖（ADR-058）；`WithoutRequireQueryLimit()`（DB/Builder/ORM 仓储）仅作 1.x 兼容逃生口恢复 `LIMIT 0` 安全空集（非无限读取，嵌入子查询/CTE/UNION 分支不放宽），`WithRequireQueryLimit`/`RequireQueryLimit` 可覆盖逃生口（ADR-064/086）。
- 事务显式传参（`*database.Tx`）；事务闭包内禁止使用 `db`（`WithTxGuard`）；事务后事件用 `tx.OnCommit`，可靠异步用 `queue.DispatchTx`（Transactional Outbox）。
- 写路径 fail-closed（ADR-099）：`Update`/`Delete`/`Increment`/`Decrement` 携带 `Limit`/`Page`/`NoLimit`/`OrderBy`/`Join`/`GroupBy`/`Having`/`Distinct`/`Field`/行锁会返回 `invalid_argument`；`WhereJSONPath` 对数值/数字形态字符串按数值比较 JSON number、bool 按布尔、其他字符串按文本，需要文本字典序用 `WhereJSONTextPath`/`OrJSONTextPath`。
- v2.1.3 数据层治理（ADR-100）：写路径列键必须单段、表名最多 `schema.table`；部分唯一索引（如软删除唯一索引）的 Upsert 使用 UpsertWithOptions 显式传入冲突谓词（见 docs/04 §5.8）；默认状态码按已知通用码统一（422/409/504 等），db.Raw/QueryRaw 在 WithTxGuard 下同样 panic，SQL 错误 57014→timeout、42P10→conflict。v2.1.3 复审残余（ADR-101）：普通 Upsert 的 42P10 自动谓词推断仅非事务执行器生效，事务内须显式使用 UpsertWithOptions+WithConflictWhere（否则直接返回带提示的 conflict/409）。

## 常见反例
事务闭包内使用 db（WithTxGuard 会 panic）；Limit(0)（报错，无限制用 NoLimit）；Update/Delete 无条件不 AllowFullTable。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API：`ctx.Input`/`ctx.All`/`ctx.Only`/`ctx.Except` 仅用于旧 TP 迁移；新代码使用 `Bind`/DTO 与强类型读取器（`QueryInt`、`ParamInt64E`、`ParamUUID` 等）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## v1.4.0 新增（ADR-017/019）
```text
// 批量操作
n, _ := repo.CreateAll(ctx, []*model.User{u1, u2})
n, _ = repo.UpdateByIDs(ctx, []any{1, 2}, map[string]any{"status": 9})
// JSON 查询（PostgreSQL JSONB）
qb.WhereJSONContains("meta", []string{"a"})
// 自定义类型 Scanner（decimal 等读取）
type Money struct{ /* 实现 sql.Scanner */ }
```

## 交付检查
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./database/... ./migrate -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
