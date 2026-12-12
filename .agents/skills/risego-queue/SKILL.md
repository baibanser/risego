# 队列

适用版本：v1.4.0+（ risego）

## 模块用途
PG SKIP LOCKED；失败入 rise_failed_jobs；优雅停机由 ctx 取消驱动。

## 正确 API（可编译）
```go
queue.Dispatch(ctx, db, &SendEmail{UserID: 100}, queue.Unique("email:100"))
w := queue.NewWorker(db, handlers, queue.WithConcurrency(4))
_ = w.Run(ctx)
```

## 常见反例
假设恰好一次（至少一次语义：Job 必须幂等）；Job 里阻塞过长超过租约（重投）。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API（Input/All 除外，仅迁移用）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## v1.4.0 新增（ADR-018/020）
```go
// 事务内投递（Transactional Outbox；仅 PG）
err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
	return queue.DispatchTx(ctx, tx, &SendEmail{UserID: 100})
})
// trace 贯穿
queue.Dispatch(ctx, be, job, queue.WithTraceID(c.TraceID()))
tid, ok := queue.TraceIDFrom(ctx) // Handle 内读取
```
