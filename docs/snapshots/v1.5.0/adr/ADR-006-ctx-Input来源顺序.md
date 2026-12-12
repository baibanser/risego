# ADR-006：`ctx.Input` 固定来源顺序，TP `param()` 差异文档化

- 状态：已采纳
- 日期：2026-12-11
- 影响文档：03、04

## 背景

TP5.1 的 `input('id')` 默认走 `param()`，合并优先级为 route > post > get（源码 `Request.php:953`：`array_merge($this->param, $this->get(false), $vars, $this->route(false))`，后写覆盖，POST 值覆盖 GET）。总纲 §5.5 的 `ctx.Input` 规定固定顺序 body > form > query > path。两者行为不同但总纲未把差异写进迁移对照表，依赖「POST 优先于 GET」的 TP 代码迁移后会静默反转（2026-12-11 审查 P2-8）。

## 选项

1. 兼容层复刻 TP `param()` 顺序。把「多来源合并且后写覆盖」的不确定带回框架，与 §5.5「不做多来源合并」原则冲突。
2. 保持固定顺序 body > form > query > path，差异强制进迁移对照表，并在 `Input` 文档标注。

## 结论

选 2。理由：`Input` 本就是 P1 迁移便利层（返回 `any`、不推荐新代码使用），为其复刻不可预测的覆盖语义不值得；固定顺序可预测、可审计。兼容范围以 `Bind` 与强类型读取器为主。

## 影响

- 文档 03 §8.4 增加顺序说明与 TP 差异标注（已写入）。
- 迁移对照表登记此行（文档 04 §10）。
- 迁移项目如必须复刻 TP 顺序，MUST 在 Service 层显式写 `Post`/`Query` 读取，框架不提供合并别名。
