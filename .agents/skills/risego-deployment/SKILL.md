# 部署与生产化

适用版本：v1.7.15+（risego）

## 模块用途
/metrics 由 mt.Handler() 挂接（mt := metrics.New()）；config:check 校验密钥强度。

## 正确 API（可编译）
```go
app.OnShutdown(risego.StageQueue, "queue", func(ctx context.Context) error { return worker.Stop(ctx) })
mt := metrics.New()
app.Use(middleware.Metrics(mt))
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

## 交付检查（v1.7.15）
- 修改导出符号时同步生成 `api-surface.json` 并补 ADR/CHANGELOG；本 Skill 的符号引用由 skillcheck 门禁校验。
- 运行相关测试：`go test ./cli ./cmd/rise -count=1`；数据层改动补 `-tags integration`（本地 PostgreSQL/Redis）。
- 错误一律使用 errs 包错误码与 `errors.Is`；禁止字符串比较错误；集成测试未配置环境变量应 skip 而非伪造通过。
