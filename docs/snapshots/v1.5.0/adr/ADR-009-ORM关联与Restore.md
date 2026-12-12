# ADR-009：ORM 关联 API = LoadHasMany 显式模式扩展 + Restore

- 状态：已采纳
- 日期：2026-12-12（v1.1.0）
- 影响文档：04、orm

## 背景

总纲 §1.4 将 ORM 关联与预加载移出 v1（v1.1）。v1 仅交付 `orm.LoadHasMany`
（显式二次查询 + 显式挂接）。v1.1 需补齐 BelongsTo/HasOne 与软删除恢复。

## 选项

1. **扩展 LoadHasMany 显式模式**：包级泛型 `LoadBelongsTo/LoadHasOne`，批量 IN、
   返回 map，挂接由调用方显式完成——与 v1.0 `LoadHasMany` 同构。
2. **声明式关联字段**：模型字段声明关联 + `repo.Preload("Posts")` 字符串预加载，
   自动赋值。体验接近 GORM，但需要反射赋值与更复杂的元数据（D06 边界需重新评审）。

## 结论

选 1（沿用既有模式，风险最低，D06 边界不变）：

```text
// HasMany（v1.0 已有）
posts, _ := orm.LoadHasMany[User, Post](ctx, postRepo, users, "ID", "user_id")
// BelongsTo
user, ok := orm.LoadBelongsTo[Post, User](ctx, userRepo, posts, "UserID", "id")[fk]
// HasOne（同 BelongsTo 查询形态，取首条）
profile, _ := orm.LoadHasOne[User, Profile](ctx, profileRepo, users, "ID", "user_id")
```

软删除恢复（文档 04 §5.5）：`repo.Restore(ctx, id)`；`Hooks[T]` 增
`BeforeRestore/AfterRestore`。`Restore` 仅在模型有软删除列时可用。

## 影响

- `orm/load.go` 新增两个函数；`orm/repository.go` 增 `Restore` + 钩子。
- 声明式关联推迟至 v1.2 评估（需重新评审 D06 边界）。
