# ADR-002：QueryBuilder 选列方法正式名为 `Field`，不提供 `Select` 别名

- 状态：已采纳
- 日期：2026-12-11
- 影响文档：03、04

## 背景

总纲 §8.3 规定「`Select` 为 v1 正式名，`Field` 为 TP 兼容别名」。对照 TP5.1 源码核实（2026-12-11 审查 P1-2）：`select()` 是**取多行的执行方法**（`db/Query.php:3007`，返回结果集），选列方法一直是 `field()`（`Query.php:1008`）。本框架核心目标用户是 TP 开发者（总纲 §1.3），`db.Table("user").Select("id")` 会被下意识当作终结方法等待结果。

## 选项

1. 维持总纲：`Select` 正式、`Field` 别名。TP 用户持续被误导，文档需长期打补丁。
2. 反转：`Field` 正式、`Select` 保留为兼容别名。
3. 反转且不提供 `Select`：彻底消除歧义。

## 结论

选 3：`Field` 为选列正式名；**不提供 `Select` 方法**。TP `select()` 的对应物是 `Get(ctx)`（同为取多行执行），迁移对照表成对列出。若未来引入 `Select`，必须走新 ADR 并考虑直接做成「取多行」语义而非选列别名。

## 影响

- 文档 04 §4.1 方法表「标识」组改为 `Table/Alias/Field`。
- doctest 与生成器模板禁用 `Select`。
- 迁移对照表：TP `field()` → `Field()`；TP `select()` → `Get(ctx)`。
