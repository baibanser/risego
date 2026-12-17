# QueryBuilder 与事务

适用版本：v1.7.15+（risego）

## 模块用途
标识符白名单 + 参数化；WhereIn 空切片恒假 1=0。

## 正确 API（可编译）
```go
err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
	_, err := tx.Table("orders").Insert(ctx, map[string]any{"amount": 1})
	return err
})
```

## 常见反例
事务闭包内使用 db（WithTxGuard 会 panic）；Limit(0)（报错，无限制用 NoLimit）；Update/Delete 无条件不 AllowFullTable。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API（Input/All 除外，仅迁移用）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## v1.4.0 新增（ADR-017/019）
```go
// 批量操作
n, _ := repo.CreateAll(ctx, []*model.User{u1, u2})
n, _ = repo.UpdateByIDs(ctx, []any{1, 2}, map[string]any{"status": 9})
// JSON 查询（PostgreSQL JSONB）
qb.WhereJSONContains("meta", []string{"a"})
// 自定义类型 Scanner（decimal 等读取）
type Money struct{ /* 实现 sql.Scanner */ }
```

## 交付检查（v1.7.15）
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./database/... ./migrate -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
