# ADR-040：路由复审整改与分组 API 增补

- 状态：已采纳（v1.7.15 之后未发布增量）
- 日期：2026-12-18
- 影响文档：CHANGELOG、README、docs/03-API设计规范、api-surface.json、mkdocs.yml（导航不变）

## 背景

路由功能复审发现：`WithTrailingSlashRedirect` 存在反斜杠开放重定向；405 判定对尾斜杠与 `{path...}` 多段通配处理与 `ServeMux` 语义不一致；分组前缀尾斜杠导致注册期 unclean path panic；Group 缺少 Head/Options/Group/Static；Router 构建后仍可被写入产生竞态与过期 405 索引；命名路由不支持 `{path...}` 反向生成。

## 决策

1. **重定向安全**：尾斜杠重定向目标必须通过站内绝对路径校验（拒绝 `//`、`\`、控制字符、解析出 scheme/host）且目标存在已注册路由；GET/HEAD 用 301，其他方法用 308 保留方法语义；不安全目标回落 404 包络。
2. **匹配语义对齐**：`matchMethods`/`patternMatches` 保留尾部空段严格区分 `/a` 与 `/a/`；支持 `{name}` 单段非空与 `{name...}` 多段通配；多段通配 pattern 进入独立候选桶（`methodIndex[-1]`），不改变 Router 结构体；未知路径/未知方法遵循既有 404/405 JSON 包络与固定 RoutePattern 标签。
3. **分组前缀规范化与增量 API**：经原路由与 `Groups` 的 prefix 加入 helper `joinGroupPath`/`normalizeGroupPrefix`，分组前缀须以 `/` 开头、禁止 `//`、去尾斜杠（`"/”` 归一为空前缀）；子路径须 `/` 开头或空串（分组根）。新增 `(*Group).Head`、`(*Group).Options`、`(*Group).Group`（继承父前缀与父中间件快照，父→子→路由顺序）、`(*Group).Static`（挂载父前缀并沿用父中间件）。`Static` 拒绝空/根 prefix；`/prefix/` 通配余段为空时按 `index.html` 处理，与 `/prefix` 一致。路由级中间件仍不支持（由全局或分组承担，文档明确）。
4. **构建后只读守卫**：`ensureMutable` 复用 `App.mu/routing/built`（不新增 Router 字段），在 register/registerNamed/Group 创建/Group.Use/Static 前校验；构建后注册或修改 panic 清晰提示，避免数据竞争与 405 索引过期。
5. **命名通配 URL**：`URL` 支持 `{name...}`，普通参数按段 `PathEscape`，多段通配保留 `/` 分段并逐段转义，拒绝空段/`.`/`..` 与首尾斜杠；缺失/多余参数仍返回 `invalid_argument`。
6. **参数兼容语义**：保持 `Context.ParamInt64` 返回 0 的 1.x 行为，补充 godoc 说明其与合法 0 不可区分，严格校验请先 `Param` + `strconv` 或使用 `ParamUUID`。

## 兼容性

- 未修改 Router/Group/App/Context 结构体布局与既有函数签名；仅新增 Group 的四个方法（api-surface 相对 v1.7.15：新增符号、0 移除、0 签名变更）。
- 行为变化：未知路径/405 判定更严格；尾斜杠重定向仅对存在路由生效且非 GET/HEAD 使用 308；非法分组前缀/构建后注册改为清晰 panic；通配命名 URL 行为为增量支持。
