# 定时任务与调度

适用版本：v2.0.0+（risego）

## 模块用途
schedule.Runner 支持 Interval、每日 At(HH:MM) 与 5 字段 Cron；多实例经 cache.LockStore 互斥并续期；
WithLastRunStore 持久化槽位去重；pgrecorder 可将记录落库。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
r := schedule.New().WithTickInterval(time.Second)
if err := r.Cron("nightly", "0 2 * * *", func(ctx context.Context) error { return nil },
	schedule.WithTimezone(time.UTC)); err != nil {
	panic(err)
}
```

## 关键约定
- Interval/At/Cron 三选一，注册期校验；Cron 仅支持 `* , - /`，日与周同时受限取 OR。
- 重启/多实例去重：同时注入 WithLocker(store) 与 WithLastRunStore(store)，每任务单一游标键记录最近成功槽位（失败可重试）。Cron 支持 * , - / 与 N/step 语义。
- 执行记录默认 slog；持久化使用 schedule/pgrecorder 的 Recorder 经 WithRecorder 注入。
- 停机：`Run` 在 `WithShutdownTimeout` 宽限期满后取消任务 ctx 并做同长度硬等待，任务仍不退出返回 `timeout` 错误；进程内挂 `App.OnShutdown(StageScheduler)` 时 hook MUST 返回 `runner.Run(ctx)` 的 error（纳入 App shutdown 错误汇总，见 `examples/snippets/lifecycle` 的 `AttachScheduler`）。`RunOnce` 的任务 ctx 随调用方取消。
- schedule:run --once 执行一轮 tick 后退出，适合脚本巡检；常驻模式响应 SIGINT/SIGTERM 并等待在途任务。

## 常见反例
仅配置 WithLastRunStore 而不配多实例锁；误以为支持秒级 cron 或持久化历史内置落库。

## 测试与门禁
```bash
RISEGO_TEST_PG_DSN=... RISEGO_TEST_REDIS_ADDR=... go test -tags integration ./schedule/...
go test ./cli -run Schedule
```

## 参考
- `docs/01–06` 规范、`docs/adr/`、`CHANGELOG.md`；本 Skill 的公开符号由 skillcheck 对照 `api-surface.json` 校验。
