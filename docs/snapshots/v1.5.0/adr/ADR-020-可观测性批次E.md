# ADR-020：可观测性批次 E（Queue trace 贯穿 / 日志与指标补齐）

- 状态：已采纳
- 日期：2026-12-12（v1.4.0 第三梯队 E「可观测性与生产运维」）
- 影响文档：queue、metrics、middleware、docs/observability.md、docs/queue-contract.md、docs/03

## 背景

规划文档（v1.4.0 E 方向）要求「Trace ID 贯穿 HTTP → DB → Queue」与
「结构化日志规范」。探查发现六处差距：c.Logger() 不带 trace_id（与
总纲 §11.1/docs/03 §4.2 承诺不符）；HTTP→Queue trace 完全断链（payload
即 job JSON、EnqueueSpec/rise_jobs 无字段位、worker runCtx = signal ctx
+ lease）；Worker 执行时长指标缺失（规划文档称"已有"与冻结清单不符，
本轮补齐并修正文档）；AccessLog 缺 error_code；doctor 无迁移状态检查；
结构化日志键名散落未成文档。

## 决策

1. **c.Logger() 携带 trace_id**（E1）：SetTraceID tid 非空时同步
   `c.logger.With("trace_id")`——middleware.Trace 装配后 handler 与
   service 的日志即贯穿；兑现总纲 §11.1/docs/03 §4.2 承诺。
2. **Queue trace 通道 = rise_jobs.trace_id 列**（E2）：三案裁决——
   - payload 包裹（job JSON 外套 envelope）：**拒绝**——破坏
     HandlerRegistry `payload → Job` 还原契约（v1.1.0 起冻结）；
   - 独立 trace 元数据表：**拒绝**——过度设计（join 成本 + 清理运维）；
   - **列通道（采纳）**：EnqueueSpec/Claimed 加 TraceID、
     `WithTraceID(tid)` option、EnsureTables `ALTER ... ADD COLUMN IF
     NOT EXISTS trace_id`（存量表兼容）、claimSQL RETURNING 增补、
     worker 注入 Handle 的 ctx（`WithTraceIDValue`/`TraceIDFrom` 导出）。
   显式传值不经 ctx 探测（D10）；Dispatch/DispatchTx 均适用。
3. **Redis 驱动不实现 trace**：Claimed.TraceID 恒空——能力差异登记
   （ADR-008 表；Redis payload 无列概念，走 hash 字段可后续评估）。
4. **Worker 执行时长指标补齐**（E3）：`risego_queue_job_duration_seconds`
   （histogram, labels queue/result）——修正规划文档「已有指标」的
   不实表述；TestMetricNamesFrozen 同步（采集配置需同步）。
5. **AccessLog 补 error_code**（E4）：总纲 §11.1 字段清单兑现；
   `errors.As(*errs.Error)` 才加键，非业务错误不加。
6. **doctor --migrate**（E5）：rise_migrations 表健康检查（已应用行数/
   最近 batch）；完整 per-migration 状态由应用侧 migrate:status 提供
   （doctor 拿不到应用注入的 Migrations 清单——定位为框架表健康检查）。
7. **docs/observability.md**（E6）：slog 键名清单、指标全集、trace 方案、
   health 语义、默认仪表盘建议（RED+USE）、S18 脱敏——结构化日志规范
   的集中交付。

## 影响

- 公开 API 新增：`queue.WithTraceID`、`queue.TraceIDFrom`、
  `queue.WithTraceIDValue`、`queue.WithDispatchMetrics`（上一批）、
  `EnqueueSpec.TraceID`、`Claimed.TraceID`、
  `metrics.MetricQueueJobDuration`、`metrics.ObserveQueueJobDuration`
  （api-surface 已登记）。
- 表结构：rise_jobs 新增 trace_id 列（EnsureTables 自动 ALTER，
  存量部署升级后首次启动即生效）。
- 行为变更：AccessLog 新增 error_code 键（日志采集解析器需同步）；
  worker 失败日志新增 Warn 级 "job failed" 一条。
- **不做**：DB 层 OTel pgx 集成（总纲 §11.3 剩余项，v1.5 评估）；
  上游 traceparent 透传（需 otelhttp，v1.5）；payload 包裹式 trace
  （拒绝）。
