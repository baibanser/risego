# 队列

适用版本：v2.1.1+（risego）

## 模块用途
PG SKIP LOCKED；失败入 rise_failed_jobs；优雅停机由 ctx 取消驱动，WithShutdownTimeout 自停机信号计时等待在途任务完成，超时取消并显式重排；构造器 panic/nil Job 按还原失败归档（不击穿 worker）。
投递入口（默认路径见 docs/04 §0.1）：关键持久业务事件 MUST 与业务写同事务调用 `queue.DispatchTx`（`docs/queue-contract.md` §6）；普通非关键、提交后尽力任务用 `queue.DispatchDB(ctx, db, job, ...)`（内部用 `queue.NewPostgresBackend(db)`）；自定义后端用 `queue.Dispatch(ctx, backend, job, ...)`。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
be := queue.NewPostgresBackend(db)
queue.DispatchDB(ctx, db, &SendEmail{UserID: 100}, queue.Unique("email:100"))
w := queue.NewWorker(be, handlers, queue.WithConcurrency(4), queue.WithShutdownTimeout(30*time.Second))
_ = w.Run(ctx)
```

## 常见反例
假设恰好一次（至少一次语义：Job 必须幂等）；Job 里阻塞过长超过租约（重投）。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API：`ctx.Input`/`ctx.All`/`ctx.Only`/`ctx.Except` 仅用于旧 TP 迁移；新代码使用 `Bind`/DTO 与强类型读取器（`QueryInt`、`ParamInt64E`、`ParamUUID` 等）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## v1.4.0 新增（ADR-018/020）
```text
// 事务内投递（Transactional Outbox；仅 PG）
err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
	return queue.DispatchTx(ctx, tx, &SendEmail{UserID: 100})
})
// trace 贯穿
queue.Dispatch(ctx, be, job, queue.WithTraceID(c.TraceID()))
tid, ok := queue.TraceIDFrom(ctx) // Handle 内读取
```

## 交付检查
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./queue/... -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
