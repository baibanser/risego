# 部署与生产化

适用版本：v1.6.1+（ risego）

## 模块用途
/metrics 由 metrics.Handler() 挂接；config:check 校验密钥强度。

## 正确 API（可编译）
```go
app.OnShutdown(risego.StageQueue, "queue", func(ctx context.Context) error { return worker.Stop(ctx) })
metrics := metrics.New()
app.Use(middleware.Metrics(metrics))
```

## 常见反例
healthz 依赖外部服务（Liveness 不查依赖）；跳过 Shutdown 顺序（五阶段固定）。

## 代码规范
- 强制约束遵循 docs/01–06 与 ADR；`MUST/MUST NOT` 以总纲 §2 为准。
- 新代码禁用兼容层返回 `any` 的 API（Input/All 除外，仅迁移用）。

## 测试要求
- 每个公开行为至少 1 个测试；数据层需 PG 集成测试（-tags integration）。
- 本 Skill 引用的公开符号由 skillcheck 门禁对照 `api-surface.json` 校验。

## 参考
docs/01–06、docs/adr/、CHANGELOG.md。
