# 部署与生产化

适用版本：v2.1.1+（risego）

## 模块用途
/metrics 由 mt.Handler() 挂接（mt := metrics.New()）；config:check 校验密钥强度。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
// 可编译参考 examples/snippets/lifecycle；// 独立进程：queue:work / schedule:run 由 CLI 信号 context 驱动组件自身 Run 排空（推荐默认）。
// 进程内同用：组件 WithShutdownTimeout 严格小于 App 阶段/Hook/剩余预算（默认 StageScheduler=15s、StageQueue=30s；
// 组件默认 30s 不能直接组合）；标准：Runner 10s、Worker 20s。
runner := schedule.New().WithShutdownTimeout(10 * time.Second)
worker := queue.NewWorker(queue.NewPostgresBackend(db), handlers, queue.WithShutdownTimeout(20*time.Second))
app := risego.New(risego.WithDB(db), risego.WithShutdownConfig(risego.ShutdownConfig{
	TotalTimeout: 60 * time.Second,
	StageTimeout: map[risego.ShutdownStage]time.Duration{
		risego.StageScheduler: 15 * time.Second,
		risego.StageQueue:     30 * time.Second,
	},
}))
// 进程内：StageScheduler/StageQueue hook 分别 cancel() 并等待 runner.Run / worker.Run 返回（Worker 无 Stop 方法）。
app.OnShutdown(risego.StageQueue, "queue", func(ctx context.Context) error {
	cancel()
	return <-done
})
// StageClose hook 负责关闭 DB 与 Redis 客户端；正在排空的组件先退出，DB/Redis 最后关闭。
mt := metrics.New()
app.Use(middleware.Metrics(mt))
```

## 常见反例
healthz 依赖外部服务（Liveness 不查依赖）；跳过 Shutdown 顺序（五阶段固定）。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API：`ctx.Input`/`ctx.All`/`ctx.Only`/`ctx.Except` 仅用于旧 TP 迁移；新代码使用 `Bind`/DTO 与强类型读取器（`QueryInt`、`ParamInt64E`、`ParamUUID` 等）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。

## 交付检查
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./cli ./cmd/rise -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
