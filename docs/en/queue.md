# Queue & Scheduler

- Queue backends: PostgreSQL (default, table `rise_jobs` / `rise_failed_jobs`) and Redis.
- Dispatch within a business transaction on PostgreSQL: `queue.DispatchTx(ctx, tx, job, opts...)`
  (Transactional Outbox; atomic with business writes).
- Worker options: `WithConcurrency`, `WithLease`, `WithPollInterval`, `WithMetrics`,
  `WithLeaseRenewal`, `WithLagMetrics(queueName, interval)` (periodic lag collection).
- Failed jobs preserve `max_attempts`, `priority` and `trace_id`; `RetryFailed` is transactional.
- Built-in CLI commands: `queue:work`, `queue:failed --limit N`, `queue:retry <id>...`.
- Scheduler: `schedule.Runner` with `Interval` or daily `At("HH:MM")`, optional distributed lock
  via `cache.LockStore`; panic is recovered and recorded per run.
