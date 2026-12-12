# ADR-005：`Limit(0)` 语义废止；`NoLimit()` 显式方法；`InsertGetID` 理由修正

- 状态：已采纳
- 日期：2026-12-11
- 影响文档：03、04

## 背景

总纲附录 B 规定 `Limit(0)` 视为「不限制」。存在三重问题：

1. SQL 语义上 `LIMIT 0` 是空集；TP5.1 的 `limit(0)` 同样生成 `LIMIT 0` 返回空。语义冲突。
2. 与同表「`Limit(-1)` 报错」「写操作无 limit 需 `AllowFullTable`」的防全表初衷矛盾：`Limit(0)` 成为绕过检查的后门。
3. 同章 §8.3 称 `InsertGetID` 不依赖 `lastval()` 是因「并发下不安全」——事实错误：PG `lastval()` 是会话级，TP5.1 使用的 `PDO::lastInsertId` 也是连接级（`db/Connection.php:1879-1882`），传统连接模型并无并发问题；真正不可靠的场景是**连接池**（pgxpool 复用连接后 lastInsertId/lastval 可能返回其他查询的值）。（2026-12-11 审查 P2-5、P2-6）

## 结论

1. `Limit(n)` 对 `n <= 0` 一律返回 `errs.ErrInvalid`；「不限制」读查询用显式 `NoLimit()` 方法；写查询仍需 `AllowFullTable()`（`NoLimit` 不豁免写操作检查）。
2. `InsertGetID` 结论不变（`INSERT ... RETURNING id`），理由改为「连接池下 lastInsertId/lastval 不可靠，RETURNING 在同一语句内原子确定」。

## 影响

- 文档 04 §4.2 边界表更新；doctest 增加负值/零值报错用例。
- 总纲附录 B 的对应行以本 ADR 为准（总纲属历史输入，按其文档信息「以 ADR 留痕变更」处理）。

## 补充（v1.3.3 CORE-004：默认安全空集契约）

读查询未声明 `Limit`/`Page`/`NoLimit` 时默认生成 `LIMIT 0`（安全空集）。这是框架主动的安全策略而非缺陷：调用方必须显式选择读取范围——单条用 `First`/`Find`（始终 `LIMIT 1`）、分页用 `Page`/`Paginate`、确认需要全量时用 `NoLimit()`。任何读路径均不产生重复 `LIMIT` 子句。框架内部（ORM `Find`/`Paginate`/`Load`、Migration `appliedDetail`/`Rollback`/`Fresh`）均已显式声明范围。
