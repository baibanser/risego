# 泛型 ORM

适用版本：v1.7.1+（ risego）

## 模块用途
列名覆盖 ADR-004；Hooks 显式注册；Find 未命中固定 errs.ErrNotFound。

## 正确 API（可编译）
```go
repo := orm.New[model.User](db)
u, err := repo.Find(ctx, 100) // 未命中 → errs.ErrNotFound
```

## 常见反例
金额字段 float（D18 直接报错）；Save 期望 upsert（零主键=插入否则全量更新）；忽略软删除过滤再自写 deleted_at 条件。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API（Input/All 除外，仅迁移用）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## v1.4.0 新增（ADR-017）
```go
// Builder 透传（Join/JSON/Or 系/Upsert）
items, _ := repo.Query(ctx).Join("post", database.On("user.id", "=", "post.user_id")).Get(ctx)
// 复合主键（schema）
t.PrimaryKey("role_id", "permission_id")
```

## 交付检查（v1.7.15）
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./orm/... -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
