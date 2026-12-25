# 可观测与运维

适用版本：v2.1.1+（risego）

## 模块用途
Starter 日志按 config/log.yaml 以 slog JSON/Text 装配；metrics.Metrics 导出冻结 Prometheus 指标；
middleware.Trace 产生 HTTP span；queue/schedule 指标 result 语义与运维 CLI（queue:work --once、schedule:run --once、doctor --config）。

## 正确 API（示意，符号与接收者由 skillcheck 校验）
```text
mt := metrics.New()
app := risego.New(risego.WithLogger(slog.Default()))
app.Use(middleware.RequestID(), middleware.AccessLog(slog.Default()),
	middleware.Metrics(mt), middleware.Trace(), middleware.Recover())
```

## 关键约定
- 指标名冻结（metrics 包常量），队列 result 取值：done/retry/failed（投递侧 enqueued/enqueue_failed）。
- OTel：设置 OTEL_EXPORTER_OTLP_ENDPOINT 后由 starter bootstrap 安装 Provider 并在 StageFlush 刷新；
  当前仅 HTTP 入口 span，DB/Queue 以 trace_id 字符串透传（docs/observability.md）。
- 日志非法 format/level 在 bootstrap 启动期报错，不静默降级。
- doctor --config 按 starter 内置结构严格校验字段/枚举；自定义类型校验用 config:check + ConfigSchemas。

## 常见反例
自行拼接 Prometheus 指标名；未配置 METRICS_TOKEN 就暴露 /metrics；把 DB/Queue 误认为已有 span。

## 测试与门禁
```bash
go test ./metrics ./middleware ./cmd/rise ./internal/scaffold
go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills
```

## 参考
- `docs/01–06` 规范、`docs/adr/`、`CHANGELOG.md`；本 Skill 的公开符号由 skillcheck 对照 `api-surface.json` 校验。
