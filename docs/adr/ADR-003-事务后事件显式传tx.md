# ADR-003：事务后事件派发显式传 tx，删除 ctx 自动检测

- 状态：已采纳
- 日期：2026-12-11
- 影响文档：03、04

## 背景

总纲 §9.4 的 `bus.DispatchAfterCommit(ctx, event)` 要求「检测 ctx 中无事务时立即派发」，并辩称这「不构成 D10 的事务隐式传播」。但 D10 规定事务不通过 `context.Context` 隐式携带；不携带就无法检测，所谓检测要么依赖隐式 ctx 事务（违反 D10），要么根本无法实现。总纲文字自相矛盾（2026-12-11 审查 P1-3）。

## 选项

1. 保留自动检测：以 ctx 隐式携带事务标记。违反 D10，事务是否在途变成不可静态判断的事实。
2. 显式传 tx：`bus.DispatchAfterCommit(ctx, tx, event)`；无事务场景用 `tx.OnCommit` 之外的同步 `bus.Dispatch`。
3. v1 不提供事务后派发。Event 与事务集成的核心诉求（支付后通知）落空。

## 结论

选 2：

```text
// 已定
bus.Dispatch(ctx, event)                  // 立即同步派发
bus.DispatchAfterCommit(ctx, tx, event)   // tx 提交成功后派发；回滚则不派发
tx.OnCommit(func())                       // 底层原语
```

「ctx 自动检测事务」语义从所有文档删除。

## 影响

- 文档 04 §7.9、文档 03 §13 差异索引更新。
- M6 实装 Event 时按此签名；`tx.OnCommit` 回调 MUST NOT 阻塞（在提交路径外异步执行，失败记日志）。
