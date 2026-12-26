# ADR 索引

| 编号 | 标题 | 状态 | 日期 | 影响文档 |
| --- | --- | --- | --- | --- |
| ADR-001 | 错误类型与哨兵下沉至 `errs` 包 | 已采纳 | 2026-12-11 | 02、03、04、06 |
| ADR-002 | QueryBuilder 选列方法正式名为 `Field`，不提供 `Select` 别名 | 已采纳 | 2026-12-11 | 03、04 |
| ADR-003 | 事务后事件派发显式传 tx，删除 ctx 自动检测 | 已采纳 | 2026-12-11 | 03、04 |
| ADR-004 | 时间戳/软删除默认列名与覆盖选项 | 已采纳 | 2026-12-11 | 04 |
| ADR-005 | `Limit(0)` 语义废止；`NoLimit()` 显式方法；`InsertGetID` 理由修正 | 已采纳 | 2026-12-11 | 03、04 |
| ADR-006 | `ctx.Input` 固定来源顺序，TP `param()` 差异文档化 | 已采纳 | 2026-12-11 | 03、04 |
| ADR-007 | config 包 API（Load[T]/MustLoad/Check，env 覆盖优先） | 已采纳 | 2026-12-12 | 02、cli、starter 模板 |
| ADR-008 | queue.Backend 抽象与 Redis 驱动（Worker 签名 BREAKING） | 已采纳 | 2026-12-12 | queue、cli |
| ADR-009 | ORM 关联 API = LoadHasMany 显式模式扩展 + Restore | 已采纳 | 2026-12-12 | 04、orm |
| ADR-010 | SQLite 驱动边界（仅 ORM/测试场景） | 已采纳 | 2026-12-12 | database、schema |
| ADR-011 | ORM UUID 主键（选项式 WithUUIDPK；签名 id any 软 BREAKING） | 已采纳 | 2026-12-12 | 04、orm、schema |
| ADR-012 | MySQL 方言与 Dialect 接口（toSQL/引号/LastInsertId/GET_LOCK） | 已采纳 | 2026-12-12 | database、schema、orm、migrate |
| ADR-013 | RBAC 表约定与 Policy 集成（四表/零配置打通/实时查 DB） | 已采纳 | 2026-12-12 | 04、auth/rbac |
| ADR-014 | 非 pgx 后端事务支持（SQLTx/TxStarter/SAVEPOINT 语义修正） | 已采纳 | 2026-12-12 | 04、database、sqlite、mysql、migrate |
| ADR-015 | API 兼容性门禁（api-surface diff，移除即失败） | 已采纳 | 2026-12-12 | 05 §8、internal/apisurface、ci.yml |
| ADR-016 | 开发体验批次（form 报错化/路由承诺落地/doctor 扩展） | 已采纳 | 2026-12-12 | 03、06、audit、cmd/rise、cli |
| ADR-017 | ORM 能力批次 B（透传补齐/批量操作/Scanner 读取） | 已采纳 | 2026-12-12 | 04、orm |
| ADR-018 | 队列事务性投递（Transactional Outbox，DispatchTx） | 已采纳 | 2026-12-12 | queue、docs/queue-contract.md、04 §7 |
| ADR-019 | 数据库方言体系集中化批次 C（副本消除/JSON 守卫/契约表） | 已采纳 | 2026-12-12 | database、schema、migrate、auth/rbac、docs/db-dialects.md |
| ADR-020 | 可观测性批次 E（Queue trace 贯穿/日志与指标补齐） | 已采纳 | 2026-12-12 | queue、metrics、middleware、docs/observability.md |
| ADR-021 | 插件机制（编译期链接 + 显式注册；v1.5.0 首个实现） | 已采纳（实验性） | 2026-12-13 | 02、03、05、storage、queue、cache、session、mail |
| ADR-022 | 模板系统能力增强与 API 契约（View 签名不变；双模命名；新建 `view` 包） | 已采纳（v1.6.0 M1–M4 落地） | 2026-12-13 | 02、03、05、06、docs/template、starter 模板 |
| ADR-023 | M4 模板 API 边界与诊断扩展（DevErrorHandler 归属、Globals 合并、view CLI 与过滤器） | 已采纳（v1.6.0 M4 落地） | 2026-12-15 | 02、03、06、docs/template、api-surface、cli |
| ADR-024 | 队列租约所有权与 v1.6.1 可靠性修复（FencedBackend/ClaimToken、Redis Lua 原子化、WithDB 收紧等） | 已采纳（v1.6.1） | 2026-12-16 | 02、04、queue、cache、storage、auth、config、view、docs/queue-contract、api-surface |
| ADR-025 | v1.7.0 架构加固与受控 API 变更（Policy、Rows/Result、ShutdownConfig/OnCommit 池、Session CAS、Plugin/Config 扩展、Lease Renewal 等） | 已采纳（v1.7.0） | 2026-12-16 | 02、03、04、auth、middleware、database、orm、queue、session、plugin、config、cli、schedule、mail、observability、api-surface |
| ADR-026 | v1.7.1 查询接口去 pgx（BREAKING）、真实 Redis 集成门禁、OnCommit 自动排空、Plugin 弱引用清理、config:check 输出明确化 | 已采纳（v1.7.1，受控 BREAKING） | 2026-12-16 | 02、03、04、database、sqlite、mysql、orm、cli、plugin、queue、docs/queue-contract、ci.yml、api-surface |
| ADR-027 | v1.7.2 正确性修复、请求体上限与游标查询扩展（Fresh 单锁、Redis 全局 seq、CursorPaginate 保留条件、占位符构建期化、Session 冲突合并、WithMaxUpload 总上限） | 已采纳（v1.7.2） | 2026-12-16 | 02、03、04、06、migrate、queue、database、orm、session、middleware、docs/db-dialects、docs/queue-contract、api-surface |
| ADR-028 | v1.7.3 安全基线：ServerConfig/安全头/CORS、双层登录限流、JWT 校验与轮换、Argon2 参数边界、CSRF/Session/readyz、上传/静态/SMTP 加固 | 已采纳（v1.7.3） | 2026-12-16 | 02、03、06、middleware、auth、crypt、session、mail、static、docs/security-checklist、docs/observability、api-surface |
| ADR-029 | v1.7.4 性能与可观测性：validate 去锁、中间件预编译、路由索引与固定标签、限流分片/O(1) Redis、数据层热路径、队列调度优化、Session 节流、错误映射前移 | 已采纳（v1.7.4） | 2026-12-16 | 02、03、04、06、docs/observability、docs/queue-contract、validate、middleware、database、orm、queue、schedule、session、api-surface |
| ADR-030 | v1.7.5 生命周期、ORM/DB 边界、适配器配置与错误映射、metrics 采集、config 严格化、脚手架安全接线、内部 upload 拆分 | 已采纳（v1.7.5） | 2026-12-16 | 02、03、04、06、docs/observability、database、sqlite、mysql、orm、metrics、config、cli、internal/templates、api-surface |
| ADR-031 | v1.7.7 企业级加固：阻断缺陷清零、`Context.ServeHTTP` 直写与 SemVer/发布治理 | 已采纳（v1.7.7） | 2026-12-16 | 02、03、04、06、observability、release-checklist、security-checklist、README、CHANGELOG、cmd/rise、api-surface、ci.yml |
| ADR-032 | v1.7.7 数据层正确性、并发语义与体验修复（P2/P3、Session 冲突策略、队列元数据、慢查询阈值与发布/供应链治理） | 已采纳（v1.7.7） | 2026-12-16 | 03、04、06、observability、database、orm、queue、session、middleware、mail、metrics、cli、api-surface |
| ADR-033 | 阶段 2 企业能力：审计、OIDC、MFA、OpenAPI、traceparent/队列运维、安全扫描与治理 | 已采纳（v1.7.7） | 2026-12-16 | 03、06、observability、security-checklist、release-checklist、SUPPORT、README、CHANGELOG、api-surface |
| ADR-034 | v1.7.9 评审整改与安全加固：正确性/稳定性、数据层默认值与显式选项、迁移 checksum、OIDC JWKS、API 语义门禁、Release 与 RBAC 边界 | 已采纳（v1.7.9） | 2026-12-16 | README、04、05、observability、security-checklist、release-checklist、db-dialects、coverage、api-surface、CHANGELOG |
| ADR-035 | PostgreSQL 单库收口与 MySQL/SQLite 兼容移除（删除适配器与 Dialect 抽象、PG-only 代码/测试/文档） | 已采纳（v1.7.10，BREAKING） | 2026-12-17 | README、01、02、04、05、db-dialects、queue-contract、release-checklist、security-checklist、coverage、api-surface、CHANGELOG、llms.txt、.agents/skills |
| ADR-036 | v1.7.11 企业级审查整改与 1.x API 冻结（错误映射、Remember panic、队列 drain、指标/审计/OIDC/Starter/状态码/边界校验；记录 v1.7.10 历史例外并恢复 tag API 门禁） | 已采纳（v1.7.11） | 2026-12-17 | README、02、03、04、06、observability、security-checklist、release-checklist、queue-contract、coverage、api-surface、CHANGELOG、.agents/skills、ci.yml |
| ADR-037 | 框架侧 P0 治理（PostgreSQL 16/18 兼容矩阵、嵌套事务 broken/清理/序列化语义、ORM After Hook 失败契约锁定、Outbox 标准与幂等规范/示例） | 已采纳（v1.7.13，替代未完成发布的 v1.7.12） | 2026-12-17 | README、04、05、queue-contract、idempotency、observability、release-checklist、en/quick-start、coverage、llms.txt、mkdocs.yml、ci.yml、examples |
| ADR-038 | v1.7.15 能力缺口整改与增量 API（Starter 日志/OTel、队列指标与 RunOnce、调度 Cron/槽位去重/pgrecorder、ORM 钩子与预加载/decimal、Session Flash、Cache 抖动/观测、OpenAPI Document、插件依赖排序、存储上限/权限、邮件重试、Skills 16 个、文档口径） | 已采纳（v1.7.15） | 2026-12-18 | README、docs/02、03、04、05、coverage、observability、audit-2026-12-18、storage/s3/README、.agents/skills、api-surface、CHANGELOG、mkdocs.yml |
| ADR-039 | v1.7.15 第二轮复审整改（Upsert 钩子回退、Flash 并发/CAS、ORM NULL/映射、调度 Cron/键/游标、队列认领/once、SMTP 重试阶段、Starter 配置/Skills/OpenAPI/文档/存储/pgrecorder/CI S3） | 已采纳（v1.7.15） | 2026-12-18 | CHANGELOG、README、docs/02-04、coverage、observability、security-checklist、audit-2026-12-18、.agents/skills、storage/s3、ci.yml、api-surface |
| ADR-040 | 路由复审整改与分组 API 增补（尾斜杠重定向安全/308、严格尾斜杠与多段通配 405 判定、分组前缀规范化与 Group Head/Options/Group/Static、构建后只读守卫、命名通配 URL、ParamInt64 文档） | 已采纳（v1.7.15 之后未发布） | 2026-12-18 | CHANGELOG、README、docs/03、api-surface、AD-040 |

| ADR-041 | v1.7.18 P0 治理：ORM 整数映射与指针模型构造拒绝、默认错误日志 cause/分级、校验字段名与文档状态头（R-08 误报撤回） | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/01–06、03、04、06、observability、cmd/rise、api-surface（无变更） |
| ADR-042 | v1.7.18 第二阶段治理：ORM `default` 标签与默认值回填、`make:crud --field` 字段规格、OnCommit 队列满降级、严格输入读取器、Recover 错误回传 | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/03、04、06、observability、orm、database、middleware、validate、cmd/rise、api-surface |
| ADR-043 | v1.7.18 第三阶段治理：API 面未导出字段规则、weak map 旁路清理与有界 quoteCache、QueryBuilder 核心子集与类型化 Scan | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/03、04、05、observability、internal/apisurface、api-surface、orm、queue、schedule、session/memory、database |
| ADR-044 | v1.7.18 第三阶段续：Schema Builder 索引/外键/CHECK/注释与 DB/Queue OTel span | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/04、observability、schema、database、queue、api-surface |
| ADR-045 | v1.7.18 第四阶段治理：QueryBuilder 子查询/CTE/UNION/窗口表达式与 ORM 透传 | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/04、database、orm、api-surface |
| ADR-046 | v1.7.18 第五阶段治理：ORM 声明式关系、自动预加载与 N+1 检测 | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/04、05、observability、orm、api-surface |
| ADR-047 | v1.7.18 第六阶段治理：可选幂等键包、plugin 注册状态内聚与窗口固定 frame | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/02、04、05、idempotency、coverage、observability、idempotency 包、plugin、app、database、api-surface |
| ADR-048 | v1.7.18 第七阶段治理：多租户行级自动隔离（tenant 包/中间件/ORM 全路径/受保护 ScopeWhere/Join 边界/关联加载） | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/02、03、04、05、idempotency、security-checklist、tenant、context、middleware、database、orm、api-surface |
| ADR-049 | v1.7.18 第八阶段治理：ORM 变更列、乐观锁与类型化写路径 | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/04、05、orm、api-surface |
| ADR-050 | v1.7.18 第九阶段治理：OnCommit 溢出策略、失败观测与事件错误处理 | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/04、observability、queue-contract、idempotency、database、event、api-surface |
| ADR-051 | v1.7.18 第十阶段治理：PostgreSQL 高级能力评估与配方（COPY/LISTEN/NOTIFY/全文检索/pgvector） | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/pg-advanced.md、docs/04、05、db-dialects、release-checklist |
| ADR-052 | v1.7.18 治理收尾：Go 1.27 支持策略、v2 清退路线、采用证据与 view 最小适配 | 已采纳（v1.7.19） | 2026-12-18 | CHANGELOG、README、docs/01、02、04、05、release-checklist、security-checklist、adopters、template、view/i18n、api-surface |
| ADR-053 | v1.7.19 复核整改第一批：B-01~B-09 P1 修复（行锁/分页、Count 子查询、游标选列、cron 星号、上传生命周期、view nil 嵌入）与 schedule 优雅排空、P-01/P-04/P-05 热路径优化 | 已采纳（v1.7.23） | 2026-12-19 | CHANGELOG、docs/adr/README、docs/02、docs/observability、api-surface、database、orm、middleware、session、view、schedule |
| ADR-054 | v1.7.19 复核整改第二批/第三批：B-10~B-28（含 B-14 维持拦截契约）、P-02/P-03/P-06~P-15 性能治理与增量 API（audit.WithApp、queue.BatchClaimer、memory 上限选项、OnCommit 溢出上限） | 已采纳（v1.7.23） | 2026-12-19 | CHANGELOG、docs/adr/README、docs/04、docs/observability、docs/idempotency、docs/queue-contract、docs/template、docs/en/security、api-surface、database、orm、queue、cache、middleware、schedule、idempotency、view、auth、crypt、audit、storage、migrate |
| ADR-055 | v1.7.19 复审整改：Schema 索引命名与 63 字节截断、ScopeWhere 无 WHERE 写路径 fail-fast、空 WhereGroup 报错、Queue OTel 非 recording 快路径、4xx 错误日志级别 Info、docs/04 写路径决策矩阵与评审报告引用修正 | 已采纳（v1.7.23） | 2026-12-19 | CHANGELOG、README、docs/adr/README、docs/04、docs/06、docs/observability、docs/security-checklist、schema、database、queue、methods、error_log_test |
| ADR-056 | v1.7.19 复审整改（N-08 工程部分）：make:crud 扩展 decimal/uuid/time/jsonb 字段类型、按需模板 import、`:unique` 生成软删除部分唯一索引与 validate uuid 消息 | 已采纳（v1.7.23） | 2026-12-19 | CHANGELOG、README、docs/adr/README、docs/03、docs/04、cmd/rise、internal/scaffold、internal/templates/crud、validate |
| ADR-057 | v1.7.19 复审整改（N-08 续）：make:crud 外键 `ref=table.col` 与 BelongsTo `belongs=Struct` 生成（FK 约束、模型关系字段、Service WithBelongsTo） | 已采纳（v1.7.23） | 2026-12-19 | CHANGELOG、README、docs/adr/README、docs/04、cmd/rise、internal/scaffold、internal/templates/crud、database |
| ADR-058 | 阶段一治理：ORM/QueryBuilder 严格读范围模式（opt-in）与 `Limit`/`Page`/`NoLimit` 后调用覆盖契约 | 已采纳（v1.7.24） | 2026-12-19 | CHANGELOG、README、docs/adr/README、docs/03、docs/04、database、orm、api-surface |
| ADR-059 | 阶段一治理：租户关系加载 fail-closed（WithTenantExempt）与 ManyToMany 中间表显式租户过滤/全局例外 | 已采纳（v1.7.24） | 2026-12-19 | CHANGELOG、README、docs/adr/README、docs/03、docs/04、orm、api-surface |
| ADR-060 | 阶段二治理：PATCH 三态 DTO（Optional JSON/Text）、生成投影校验、`:nullable` 字段与关联脚手架边界 | 已采纳（v1.7.24） | 2026-12-19 | CHANGELOG、README、docs/adr/README、docs/03、docs/04、orm、form.go、internal/scaffold、internal/templates/crud、api-surface |
| ADR-061 | 阶段三治理：`make:module` 骨架、模块依赖边界、多模块示例与 ORM 文档示例 doctest 校验 | 已采纳（v1.7.24） | 2026-12-19 | CHANGELOG、README、docs/adr/README、docs/02、docs/04、docs/05、cmd/rise、internal/scaffold、examples/multi-module、docs/observability.md、docs_consistency_test.go |
| ADR-062 | v1.7.25 治理：api-surface 仅记录公开接收者方法、skillcheck 升级、文档契约止血与依赖/错误边界守卫 | 已采纳（v1.8.0） | 2026-12-19 | README、docs/adr/README、docs/02–06、docs/en、AGENTS.md、llms.txt、.agents/skills、api-surface、storage/s3/api-surface、internal/apisurface、internal/skillcheck、internal/archcheck、.golangci.yml、ci.yml |
| ADR-063 | 核心/可选/专业三层包边界与默认模板边界（package-layers.json 权威清单、符号例外、模板 core-only 门禁） | 已采纳（v1.8.0） | 2026-12-19 | docs/02、docs/architecture-boundaries.md、docs/package-layers.json、README、AGENTS、llms、CONTRIBUTING、mkdocs.yml、internal/archcheck、cmd/rise/docs_consistency_test.go |
| ADR-064 | 默认路径单一入口、新增抽象准入与读取范围决策（R5 默认表、Option/公开符号准入、LIMIT 0 与 Starter 严格模式） | 已采纳（v1.8.0） | 2026-12-19 | docs/04、README、AGENTS、llms、CONTRIBUTING、.github/PULL_REQUEST_TEMPLATE.md、docs/adr/README、.agents/skills、internal/templates/starter、internal/scaffold、cmd/rise/docs_consistency_test.go |
| ADR-065 | 字段映射收敛与数据类型边界（internal/fieldmap、ORM/raw Scan 策略、schema float 拒绝、JSONB/time/UUID 规则） | 已采纳（v1.8.0） | 2026-12-19 | docs/04、internal/fieldmap、orm、database、schema、cmd/rise/docs_consistency_test.go |
| ADR-066 | 生命周期职责、全局状态例外与兼容入口（App 不拥有资源、Stage hook 语义、auth 全局例外、WithTemplates 逃生口） | 已采纳（v1.8.0） | 2026-12-19 | docs/02、README、AGENTS、.agents/skills、cmd/rise/docs_consistency_test.go、lifecycle_internal_test.go、internal/scaffold、internal/templates/starter/routes/web.go.tmpl |
| ADR-067 | 入门模板分层与 onboarding（minimal 默认、api/web/admin 进阶，docs/quickstart.md 三层入口） | 已采纳（v1.8.0） | 2026-12-19 | README、docs/quickstart.md、docs/index.md、docs/en/quick-start.md、docs/en/routing.md、docs/02、docs/architecture-boundaries.md、mkdocs.yml、AGENTS、llms、cmd/rise、internal/scaffold、internal/templates、internal/archcheck、cmd/rise/docs_consistency_test.go |
| ADR-068 | 模块体验闭环（config/<module>.yaml 约定、接线片段、starter 边界测试、examples/multi-module ORM+PG 可选后端） | 已采纳（v1.8.0） | 2026-12-19 | docs/02、docs/quickstart.md、docs/architecture-boundaries.md、README、AGENTS、llms、config/config_test.go、internal/scaffold、internal/templates/{starter,crud}、examples/multi-module、.agents/skills |
| ADR-069 | CRUD 生成器质量修复与边界（BelongsTo 显式 Preload、PUT/PATCH 事务原子、生成 controller/routes 无 DB 测试、nullable/UUID 边界） | 已采纳（v1.8.0） | 2026-12-19 | docs/04、docs/quickstart.md、README、internal/scaffold、internal/templates/crud、e2e_rise_test.go、cmd/rise/docs_consistency_test.go |
| ADR-070 | 关联默认写法统一与 TP5.1 时间戳约定（With*+Preload 默认、Load* 降级、per-repo 时间戳选项、Schema 默认值说明） | 已采纳（v1.8.0） | 2026-12-19 | docs/04、docs/db-dialects.md、docs/en/orm.md、README、.agents/skills/risego-orm、schema 测试、cmd/rise/docs_consistency_test.go |
| ADR-071 | CRUD 生成器 UUID 主键支持（`make:crud --uuid`、orm.UUIDModel/WithUUIDPK、t.UUID+gen_random_uuid） | 已采纳（v1.8.0） | 2026-12-20 | docs/04、README、AGENTS、llms、docs/quickstart、docs/05、.agents/skills/risego-project、internal/scaffold、internal/templates、cmd/rise、e2e_rise_test.go、cmd/rise/docs_consistency_test.go |
| ADR-072 | v1.8.0 收口：WithTemplates 标 Deprecated（1.x 保留、v2.0 清退候选）与文档示例分类/示例编译边界 | 已采纳（v1.8.0） | 2026-12-20 | stream.go、docs/template、docs/02、docs/05、docs/package-layers.json、README、AGENTS、llms、.agents/skills、internal/templates/starter、internal/skillcheck、examples/snippets、cmd/rise/docs_consistency_test.go |
| ADR-073 | V2.0 设计冻结：模块显式生成注册表（修订 ADR-068 第 2 条） | 已采纳（V2.0 已落地：RG20-024/038） | 2026-12-20 | ADR-068、docs/02、docs/quickstart、docs/architecture-boundaries、internal/scaffold、internal/templates、internal/archcheck、cmd/rise、V2.0 规划与台账 |
| ADR-074 | V2.0 设计冻结：路由选项、路由级中间件、Fallback 与 Where（修订 ADR-040 与 docs/03 §7.2 第 8 条） | 已采纳 / 已实现（Accepted / Implemented；RG20-025/026） | 2026-12-20 | ADR-040、docs/03、docs/05、route_options.go、router.go、app.go、cli/cli.go、route_options_test.go、router_*_test.go、迁移文档/Skills |
| ADR-075 | V2.0 设计冻结：验证主路径、TP5.1 兼容层与实例验证器 | 已采纳（V2.0 已落地：RG20-027/028） | 2026-12-20 | docs/03 §9、docs/04、validate、form/context.Bind、示例/Skills、api-surface、package-layers、V2.0 设计契约 |
| ADR-076 | V2.0 设计冻结：模板 L2 子集、分页输出与常量语义处置 | 已采纳（V2.0 已落地：RG20-029） | 2026-12-20 | docs/template、view parser/compiler、paginate/links.go、internal/templates、Starter/示例、docs/package-layers、api-surface、V2.0 设计契约 |
| ADR-077 | V2.0 设计冻结：ORM 查询辅助、软删除与 Scope 语义 | 已采纳 / 已实现（Implemented；RG20-035；RG20-036/037 仅 P2 未实现） | 2026-12-20 | docs/04 §0.1/§4/§5.10/§6、database/query.go、orm/query.go、orm/query_helpers.go、orm/delete.go、database/scope_compare_test.go、orm/query_helpers_*_test.go、api-surface、PG 集成测试 |
| ADR-078 | V2.0 设计冻结：时间戳唯一默认与 TP5.1 预设（承接 ADR-070） | 已采纳（V2.0 已落地：RG20-033/038） | 2026-12-20 | docs/04 §2.1、orm/repository.go、orm/meta.go、schema/schema.go、生成器/迁移文档、api-surface |
| ADR-079 | V2.0 设计冻结：CLI 生成器所有权、make:resource/command/middleware 与 --auth=none | 已采纳（V2.0 已落地：RG20-038） | 2026-12-20 | docs/quickstart、README、docs/02/03、internal/scaffold、internal/templates、cmd/rise、cli/cli.go、e2e、文档/Skills |
| ADR-080 | V2.0 设计冻结：Hook 映射边界与 DevErrorHandler 调试体验 | 已采纳（V2.0 已落地：RG20-044） | 2026-12-20 | docs/02/03/05、app.go、dev_error.go、middleware、迁移指南、示例/Skills |
| ADR-081 | V2.0 设计冻结：AI 任务集 2.0（合并 TP5.1 场景）与文档能力证据门禁 | 已采纳（V2.0 已实施：套件/台账落地；首轮受控盲测 15/20=75%，r3 19/20=95% 达 ≥90% 目标；工作区裁剪+提示词级，非强隔离，强隔离复跑待执行） | 2026-12-20 | docs/ai-tasks、docs/ai-task-ledger、scripts/ai-tasks、examples/README、AGENTS、llms、docs/03-06、cmd/rise/docs_consistency_test.go |
| ADR-082 | V2.0 设计冻结：Session/Cookie 便利 API 与安全默认 | 已采纳（V2.0 已落地：RG20-043/045） | 2026-12-20 | docs/03/05、session/session.go、context.go、response.go、middleware/session.go、文档/Skills、api-surface |
| ADR-083 | V2.0 生命周期与 OnCommit 有界性加固（修订 ADR-054 P-14 默认上限说明） | 已采纳（V2.0 实施） | 2026-12-20 | database/oncommit.go、db.go、tx.go、lifecycle 测试、docs/02/04、docs/observability、docs/en/security、README、V2.0 审计与台账 |
| ADR-084 | V2.0 Worker / Queue 关闭与故障恢复加固（构造器 panic 隔离、续期协程 join、停机共享预算与 MaxAttempts 校验） | 已采纳（V2.0 实施） | 2026-12-20 | queue/worker.go、queue/queue.go、queue 测试、docs/queue-contract、docs/observability、README、V2.0 审计与台账 |
| ADR-085 | V2.0 默认 CRUD 与多模块生成闭环加固（模块配置占位、跨模块路由冲突预检、Quick Start 完整 CRUD/分页、独立模块配置） | 已采纳（V2.0 实施） | 2026-12-20 | internal/scaffold、e2e_rise_test、examples/multi-module、docs/quickstart/02/05、README/AGENTS/llms/Skills、V2.0 台账 |
| ADR-086 | V2.0 查询范围默认严格与兼容逃生口（默认严格、显式 NoLimit、`WithoutRequireQueryLimit` 仅恢复 LIMIT 0） | 已采纳（V2.0 实施；RG20-031） | 2026-12-20 | database/orm、Starter 模板、docs/03/04、docs/quickstart、README/AGENTS/llms、docs/en/orm、Skills、docs/package-layers.json、api-surface.json、CHANGELOG、V2.0 台账/设计契约 |
| ADR-087 | V2.0 分层依赖闭包治理与默认配置收敛（Starter 传递闭包守卫、各层约定、minimal 仅生成 database.yaml 与最小 .env.example） | 已采纳（V2.0 实施；RG20-010/011） | 2026-12-20 | internal/archcheck、internal/scaffold、internal/templates/starter-minimal、cmd/rise、docs/architecture-boundaries、docs/quickstart/02/05、README/AGENTS、V2.0 台账/差距矩阵/契约 |
| ADR-088 | V2.0 关联查询预算验证与 PostgreSQL 18 类型/事务验证（关系预算/N+1/投影测试、PG 数组切片转换、WithTxGuard 前置、PG18 类型/并发事务集成） | 已采纳（V2.0 实施；RG20-032/034） | 2026-12-20 | internal/fieldmap、database/query*.go、orm/relation_budget_integration_test、database/pg18_*_integration_test、orm/pg_types_pg18_integration_test、docs/04/05、CHANGELOG、V2.0 台账/契约/差距矩阵 |
| ADR-089 | V2.0 AI 项目上下文统一入口与 Skills 一致性门禁（docs/ai-context 导航、子目录 AGENTS、Skills 结构/围栏/版本/符号守卫、首个可编译 Skill 示例） | 已采纳（V2.0 实施；RG20-050/051） | 2026-12-20 | docs/ai-context.md、AGENTS/CLAUDE/README/llms/index/ai-tasks/mkdocs、.agents/skills、internal/templates/AGENTS.md、internal/skillcheck、cmd/rise/docs_consistency_test、docs/05、CHANGELOG、V2.0 台账/差距矩阵 |
| ADR-090 | V2.0 文档信息架构、迁移指南与示例质量门禁（guides/reference/migration 枢纽、TP5.1→RiseGo 与 v1.x→v2.0 迁移指南 doctest、示例推荐路径与 CI 静态门禁） | 已采纳（V2.0 实施；RG20-055/060/061） | 2026-12-20 | docs/{guides,reference,migration}、docs/index/quickstart/ai-context/README/llms/mkdocs、internal/examplecheck、examples/blog-api、CI、cmd/rise/docs_consistency_test、docs/05、CHANGELOG、V2.0 台账/差距矩阵 |
| ADR-091 | V2.0 AI 任务集 2.0 扩展（T06–T15 夹具/隐藏验收/参考解、runner 15 任务守卫）与台账回归规程（失败归因/受影响复跑/夹具变更/类型统计） | 已采纳（V2.0 实施；RG20-052/053；首轮受控盲测 15/20=75%，r3 19/20=95% 达 ≥90% 目标；工作区裁剪+提示词级，非强隔离，强隔离复跑待执行） | 2026-12-20 | docs/ai-tasks.md、docs/ai-tasks/T06…T15、scripts/ai-tasks/{manifest.tsv,lib.sh,testdata/T06…T15}、docs/ai-task-ledger.md、docs/ai-task-runs/README.md、仓库外 V2.0 历史任务记录（未随仓库版本化）、cmd/rise/docs_consistency_test、docs/05、CHANGELOG |
| ADR-092 | V2.0 发布主版本：模块路径 v2 与 17 项签名兼容裁决（`/v2`、Version `v2.0.0`、GitHub Variables 放行；tag `v2.0.0` 指向 `6099fc4`；GitHub Release 已发布；CI/Docs/Security/Release 工作流 success，经 GitHub API 2026-12-21 查证） | 已采纳（Accepted；V2.0 发布治理） | 2026-12-20 | go.mod、storage/s3/go.mod、全仓 import/模板/夹具/脚本、api-surface.json、README、docs/01–06、llms.txt、AGENTS/.agents/skills、CHANGELOG、docs/migration/v1-to-v2.md、docs/package-layers.json、.golangci.yml、.github/workflows/ci.yml、Release v2.0.0 |
| ADR-093 | V2.0 审查整改：tp51 关系子仓储传播、belongs 目标预检、模板 {/case}、Where 注册期校验、分页窗口 WithWindow、make:module 幂等 | 已采纳（2026-12-21 实施） | 2026-12-21 | internal/scaffold、internal/templates/crud、view/internal/parser、router.go、route_options.go、paginate/links.go、api-surface.json、docs/03-04、docs/template、README、llms.txt、.agents/skills/risego-orm、CHANGELOG |
| ADR-094 | V2.0.2 审查整改：分页 BaseURL 本地路径白名单、ForUpdate/ForShare 非事务拒绝、doctest 系统临时模块与 archcheck 豁免、示例密钥/secret-scan 全历史扫描、stress 统计口径 | 已采纳（2026-12-25 实施，v2.0.4 发布） | 2026-12-25 | paginate/links.go、database/query.go、database/query_render.go、internal/doctest、internal/archcheck、examples/blog-api、.gitleaks.toml、.github/workflows/security.yml、stress_test.go、docs/03-04、docs/template、docs/manual/07-database.md、docs/adr/README.md、README、llms.txt、.agents/skills、CHANGELOG |
| ADR-095 | API 兼容性门禁重构（go/types 全深度扫描、x/exp/apidiff 语义比对、模块主版本真实递增放行，废止仓库常驻放行变量） | 已采纳 | 2026-12-25 | ci.yml、internal/compatgate、internal/apisurface、internal/apicheck、api-surface.json、docs/package-layers.json、release-checklist |
| ADR-096 | ORM WithExecutor 事务重绑与 Preload 时间戳列继承、WithoutRequireQueryLimit 正式弃用 | 已采纳 | 2026-12-25 | orm、database、api-surface.json、docs/04、migration/README、CHANGELOG |
| ADR-097 | 应用侧 AI 资产交付（AGENTS.md/CLAUDE.md/16 编译验证 Skills）、rise ai:sync 与 CLI --json / rise docs | 已采纳 | 2026-12-25 | internal/templates、scaffold、cmd/rise、cli、ci.yml、docs/ai-context、CHANGELOG |
| ADR-098 | v2.1.1 复审治理：.env 运行时显式加载、skillcheck/ai:sync 版本与签名门禁对齐、发布先验证后打 tag 与 .release-baseline、AGENTS/config:check/--json 补齐、minimal CRUD 前置校验与分层元数据 | 已采纳 | 2026-12-25 | config/dotenv.go、templates、cli、cmd/rise、internal/{skillcheck,scaffold,apisurface,archcheck}、scripts、release.yml、docs、AGENTS/llms、CHANGELOG |
| ADR-099 | 数据层专项审查治理：迁移双向 checksum 与预检、软删除受保护层、写路径 fail-closed、JSONPath 类型化、缓存锁独立命名空间、观测行生命周期与 Schema 结构化列 | 已采纳 | 2026-12-25 | migrate、database、orm、schema、cache、cli、docs/04、db-dialects、manual、Skills、api-surface、CHANGELOG |
| ADR-100 | v2.1.3 数据层专项审查治理：队列并发 RequeueExpired、TxGuard Raw/QueryRaw、Upsert 冲突谓词与部分唯一索引、Cursor/Chunk keyset、observedRows.Err 与 wrapDB、错误默认状态与透传、迁移只读 Status 与多 schema 版本表、标识符/Default/观测/锁 TTL 与软删 updated_at | 已采纳 | 2026-12-26 | queue、database、orm、migrate、schema、cache、session、auth/rbac、errs、docs/04、docs/06、observability、db-dialects、README、llms、Skills、api-surface、CHANGELOG |
| ADR-101 | v2.1.3 数据层复审残余项治理：事务内 Upsert 42P10 快速失败、Join 分页/分块显式 Field 守卫、钩子批量写主键归一 | 已采纳 | 2026-12-26 | database、orm、docs/04、docs/06、db-dialects、Skills、ADRs、CHANGELOG |
| ADR-102 | 架构/性能/统一性综合审查治理：中间件基础设施链与业务链分离（/healthz /readyz /metrics 隔离、Starter 双链）、Abandon 实体头清理、SSE 归一清洗、RequestTimeout/Trace Context 恢复、BodyLimit 根因治理、Compress 错误包络、插件路由组合契约与 Version 定位、Setter/限流/405/dotenv/Static/MaxUpload 与基准覆盖率门禁 | 已采纳 | 2026-12-26 | app、router、context、response、stream、static、middleware、config、plugin、scripts、workflows、docs/02–03、manual、performance、coverage、Skills、Starter、api-surface、CHANGELOG |
| ADR-103 | 四维评审治理（正确性/安全/性能/可维护性）：OIDC 令牌交换禁止重定向/同源策略与 ECDSA 曲线匹配、Context 身份统一写入/restore 保留身份零拷贝与 Request().Context() 惰性物化、SetUser(nil) 清除旧权限、MFA 重放 key 摘要与 TTL 覆盖窗口、Period 整秒校验、MFA AttemptLimiter 内置失败锁定、调度硬超时与 RunOnce 取消透传及 App.OnShutdown 错误汇总、BodyLimit 精确边界、Session nil Values、rbac 缓存上限/切片隔离、基础设施 405 链、coverage/bench 脚本、复杂度 lint 基线约束与文档漂移 | 已采纳 | 2026-12-26 | auth/oidc、auth/mfa、auth、middleware、context、session、schedule、auth/rbac、router、app、scripts、examples、.golangci.yml、docs/02–03、manual/17、performance、security-checklist、api-surface、CHANGELOG |

来源：2026-12-11 对《RiseGo Framework 建设方案》v1.0 的对照 TP5.1 源码审查（P0-1、P1-2、P1-3、P1-4、P2-5、P2-6、P2-8）。总纲 §2.2 的 6 处草稿矛盾裁决（D 系列决策）不重复立 ADR，以总纲为准。

规则：任何公开 API 或分层规则变更 MUST 新增一条 ADR（背景/选项/结论/影响），编号递增，不回收。

## 行为变更记录口径（ADR-094）

- 公开 API 增删/改名/签名/语义变更与分层规则变更仍 MUST 新增一条 ADR（编号递增，不回收）。
- 不新增或改名公开符号、仅对错误配置或不安全输入 fail-fast 的补丁级行为收紧，须在 `CHANGELOG.md` 与升级说明中明确记录；可归并记录在对应审查整改 ADR 或版本整改条目中，不必为每个子项单独立 ADR（例：ORM-005 归入 v2.0.2 整改说明，P2-01/P2-02/P2-03 等归入 ADR-094）。

## ADR 状态与编写规范（RG201-P1-005）

适用范围：本规范约束本轮新增/修改的 ADR（ADR-074、ADR-077、ADR-092）及后续新增 ADR；不为统一格式批量改写历史 ADR。现有 ADR 头部保留 `状态` 与 `实现状态` 两个中文字段，按以下映射兼容使用：Proposed（提案中，尚未形成最终决策）、Accepted（决策已通过，不代表实现完成）、Implemented（已实现，必须有代码/测试或经核实的文档/发布证据）、Partially Implemented（部分实现，必须说明边界）、Superseded（已被后续 ADR 取代，标明关联替代者）、Rejected（已明确拒绝）、Deprecated（已弃用，说明替代方案）。既有“已采纳”对应 Accepted，“已落地/已实施”对应 Implemented 或 Partially Implemented；不得引入两套互相矛盾的标注。

编写规则：

1. 状态与最终决策分开写；Accepted 不等于 Implemented；Implemented 必须列出真实存在的实现文件和测试/检查证据（允许迁移指南、Release 等发布证据，不得伪造路径）。
2. 实现状态必须写明已实现、部分实现和未实现边界；计划能力不得描述为已交付能力；历史“规划/未实现”过程只放在“历史过程说明”，不得与最终结论混写。
3. 发布事实引用真实 Tag、GitHub Release 与可追溯工作流证据（注明查证日期与方式）；无法证明的检查标注“未验证”，不推测补齐。
4. ADR 被取代或废弃时标记关联关系；修改状态或索引行时同步更新本索引与相关文档守卫测试。

