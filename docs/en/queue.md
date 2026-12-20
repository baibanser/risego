# Queue & Scheduler

- Queue backends: PostgreSQL (default, table `rise_jobs` / `rise_failed_jobs`) and Redis.
- Dispatch within a business transaction on PostgreSQL: `queue.DispatchTx(ctx, tx, job, opts...)`
  (Transactional Outbox; atomic with business writes).
- Worker options: `WithConcurrency`, `WithLease`, `WithPollInterval`, `WithMetrics`,
  `WithLeaseRenewal`, `WithLagMetrics(queueName, interval)` (periodic lag collection).
- Failed jobs preserve `max_attempts`, `priority` and `trace_id`; `RetryFailed` is transactional.
- `Dispatch`/`DispatchTx` reject `MaxAttempts <= 0` (`invalid_argument`); unknown handlers, payload restore failures, builder panics and nil jobs are archived immediately (handler `Handle` panics retry) and marked `risego.queue.result=failed` on `queue.process` spans.
- Graceful shutdown (`WithShutdownTimeout`, default 30s) starts at cancellation, covers cleanup and in-flight drain, requeues already-claimed undispatched jobs under one shared 5s budget, and cancels/joins lease-renewal goroutines before task completion returns.
- Built-in CLI commands: `queue:work`, `queue:failed --limit N`, `queue:retry <id>...`.
- Scheduler: `schedule.Runner` with `Interval` or daily `At("HH:MM")`, optional distributed lock
  via `cache.LockStore`; panic is recovered and recorded per run.
