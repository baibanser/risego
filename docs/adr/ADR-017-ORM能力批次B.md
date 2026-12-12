# ADR-017：ORM 能力批次 B（透传补齐 / 批量操作 / Scanner 读取）

- 状态：已采纳
- 日期：2026-12-12（v1.4.0 第二梯队 B「ORM 能力完善」）
- 影响文档：04、orm

## 背景

`Builder[T]` 仅透传 Where 系/OrderBy/Limit/Page/Field——docs/04 §5.3
「条件方法与 database 同名同义」的承诺存在缺口（Join/WhereRaw/JSON 系/
Or 系/Upsert/InsertAll/Increment 用户无法触达私有 qb）；orm 层无批量
操作；探查发现 decimal.Decimal 等自定义类型在 MySQL/SQLite 的 ORM 读
路径 scanFail（DECIMAL 列驱动返回 []byte，setValue 无 Scanner 支持）。

## 决策

1. **Builder 透传补齐**（docs/04 §5.3 承诺兑现）：Join/LeftJoin/RightJoin、
   WhereRaw（S01 空参数报错语义原样）、JSON 系五件（SEC-001 path 白名单
   沿用 database 层）、Or 系六件、Upsert/Increment/Decrement 写终结原样
   转发。Join 后多出的列由 mapRows 按列名匹配自动跳过——不做隐式赋值
   （重申 ADR-009 显式哲学）。
2. **Repository 批量操作**：
   - `CreateAll(ctx, []*T) (int64, error)`：列集固定为 meta.cols 顺序
     （满足 InsertAll 行键一致性）；created/updated 零值自动填充（docs/04
     §2.6，统一 UTC）；不触发 Hooks；主键由 DB 默认填充——RETURNING 回填
     不适用，需回填用事务内逐条 Create（边界写入使用文档）。
   - `UpdateByIDs(ctx, ids []any, data) (int64, error)` /
     `DeleteByIDs(ctx, ids []any) (int64, error)`：IN 占位符 + 软删除过滤 +
     updated_at 维护；**返回受影响行数，部分命中不报错**——与单条方法的
     0 行 → ErrNotFound 语义刻意区分（批量场景"删了 3 个中的 2 个"是
     正常结果）；不触发 Hooks。列白名单/禁改列与单条同款。
3. **sql.Scanner 读取支持**：setValue 在同型直通后增加 Scanner 断言分支
   （指针字段先分配元素再 Scan）；Scan 失败经 mapRows 包装列名上下文。
   **修复 decimal.Decimal 字段 MySQL/SQLite 读路径断裂**（PG 同型直通
   不变）。仅读路径——写入侧由 driver.Valuer 与 pgx codec 既有机制覆盖，
   不新增写分支（避免改变同型直通行为）。
4. **First 的映射错误不再经 wrapDB 包装**：wrapDB 会吞掉非 DB 错误详情
   （Scanner/列上下文）；映射错误与 DB 调用错误分流。

## 拒绝项 / 顺延项

- **ManyToMany 关联**：顺延——ADR-009 显式哲学下设计空间大（中间表
  配置、去重语义、批量挂接），需专门 ADR。
- **乐观锁**：顺延——Hooks 拿不到查询构造器，需专用 API
  （UpdateWithVersion + 版本列声明 + 0 行冲突错误与 ErrNotFound 区分），
  另批设计。
- **QueryBuilder.Scan(&dst)**（docs/04:111）：顺延——与 Builder 透传
  正交，v1.4.0 后续批次评估。
- **driver.Valuer 全局写断言**：拒绝——会改变既有同型直通行为，
  shopspring 等自带 Valuer 的类型已正常工作。

## 影响

- 公开 API 新增：`Builder` 18 个透传方法、`Repository.CreateAll/
  UpdateByIDs/DeleteByIDs`（api-surface 已登记）。
- 行为变更：`First` 的映射错误不再被 wrapDB 吞掉（错误消息保留列名
  上下文，code 不变仍为 internal_error）。
- 实现期发现并修复：DeleteByIDs 初版软删除占位符与 IN 列表撞号
  （$1 双用），占位符从 $2 起。
