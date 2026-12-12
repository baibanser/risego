# ADR-011：ORM UUID 主键（选项式）

- 状态：已采纳
- 日期：2026-12-12（v1.1.2）
- 影响文档：04、orm、schema

## 背景

总纲 §8.2 将 UUID 主键列为 P1 可选项。v1.0–v1.1.1 主键被硬约束为
「列名 `id` + 整型」（meta.go walk `isIntKind`），`Find/UpdateByID/Delete/Restore`
签名 `id int64`，`CursorPaginate`/LoadHasMany 系列均为 int64 语义。

## 选项

1. **选项式 `orm.New[T](exec, orm.WithUUIDPK())`**：metaOptions 增 `uuidPK`；
   模型用 `orm.UUIDModel` 内嵌（ID string）；DB 端 `DEFAULT gen_random_uuid()` 生成。
2. Repository 双泛型参数 `Repository[T, PK any]`：类型安全最强，但改变泛型元数，
   所有 `orm.New[T]` 调用点与生成模板全部 BREAKING。
3. 方法值按模型自动重载。Go 不支持。

## 结论

选 1：

```text
type User struct {
    orm.UUIDModel           // ID string + 时间戳 + 软删除
    Username string `db:"username"`
}
repo := orm.New[User](db, orm.WithUUIDPK())
```

- `Find/UpdateByID/Delete/Restore` 签名 `id int64` → `id any`
  （**软 BREAKING**：int64 调用方源码兼容；仅方法值显式引用签名处受影响）。
- `Create` uuidPK 分支：`RETURNING id` 扫 string 回填（DB 生成）。
- `CursorPaginate` / LoadHasMany / LoadBelongsTo / LoadHasOne：**保持 int64 语义**，
  uuidPK 模型调用 CursorPaginate 返回 invalid_argument（UUID 非单调，keyset 语义
  不同，v1.2 评估）；UUID 关联 v1.2。
- schema：`Table.UUID(name).Default("gen_random_uuid()")`（PG；SQLite 测试用显式 id）。

## 影响

- metaOptions/cacheKey 增 uuidPK；walk 主键判定按选项放行 String Kind。
- decimal/pgtype 等扫描路径不受影响。
