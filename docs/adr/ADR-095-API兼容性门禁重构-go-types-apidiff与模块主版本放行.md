# ADR-095：API 兼容性门禁重构——go/types 全深度扫描、x/exp/apidiff 语义比对与模块主版本真实递增放行

- 状态：已采纳（Accepted，v2.x 兼容治理整改）
- 日期：2026-12-25
- 实现状态：已实现（Implemented；`internal/compatgate`、`internal/apisurface`、`internal/apicheck`、`.github/workflows/ci.yml` 与 `docs/package-layers.json` 已落地并通过单测与真实 v2.0.4 基线对比验证）
- 影响文档：`.github/workflows/ci.yml`、`internal/compatgate/gate.go`、`internal/apisurface/main.go`、`internal/apicheck/main.go`、`internal/skillcheck/main.go`、`internal/archcheck/layers_test.go`、`api-surface.json`、`storage/s3/api-surface.json`、`docs/package-layers.json`、`AGENTS.md`、`docs/release-checklist.md`、`docs/architecture-boundaries.md`、`docs/ai-context.md`、`docs/adr/ADR-092-V2.0发布-模块路径v2与兼容性裁决.md`、`docs/adr/README.md`、`CHANGELOG.md`
- 关联 ADR：ADR-015、ADR-031、ADR-092

## 背景

2026-12-25 对框架开发目标的独立评审在 v2.0.4 基线上实证出原 API 兼容性门禁的三处结构性漏洞：

1. **跨包同名“假移动”豁免**：旧 `internal/apisurface` 基于 AST 文本与浅层目录遍历收集符号，并维护跨包全局同名索引 `curGlobal`。把导出符号 `pkgA.Foo` 删除并在 `pkgB` 新增同名 `Foo`（或换包路径同名替换）会被误判为“包内移动”而放行，外部 import 与类型身份实际已破坏。
2. **扫描深度不足与元数据缺失**：旧扫描仅覆盖固定目录深度，漏掉 `queue/driver/redisbackend`（需靠 `docs/package-layers.json` 的 `surface_exempt` 豁免）等公开包；同时 `api-surface.json` 缺少包名、`core/optional/professional` 层级、`Deprecated` 弃用标记、非默认路径标记与 `plugin` 实验状态，AI 编程工具难以据此辨别推荐路径与受限 API。
3. **仓库常驻变量放行敞口**：旧放行条件只要求 `go.mod` 模块路径 major ≥ 2（即 `/v2` 已满足），叠加 `.github/workflows/ci.yml` 直接读取仓库 Settings → Variables 的常驻 `API_SURFACE_ALLOW_REMOVALS=1` 与 `API_SURFACE_BREAKING_ADR=ADR-092`，导致整个 v2.x 生命周期内任何签名破坏或符号删除都会被静默放行。评审中用签名变更复现脚本在 `v2.0.4` 上验证为“放行 exit 0”。

## 决策

1. **共享严格放行判定 `internal/compatgate`**：
   - BREAKING 放行必须同时满足：
     - 显式环境变量 `API_SURFACE_ALLOW_REMOVALS=1`（仅限单次手动触发或本地受控评审，不来自仓库常驻 vars）；
     - 基线目录 `baseRoot` 可读且其 `go.mod` 模块路径主版本为 `baseMajor`，当前 `go.mod` 模块路径主版本为 `modMajor`，且 **`modMajor > baseMajor`**（模块路径 `/vN` 后缀真实递增；无 `/vN` 视为 1）；
     - `API_SURFACE_BREAKING_ADR` 非空、不含路径分隔符、`ADR-` 前缀、**不得以 `ADR-092` 为前缀**（该 ADR 仅授权 v1.8.x → v2.0.0 窗口），且在 `root/docs/adr/<ADR>*.md` 存在真实文件。
   - 由于 v2.x 的 minor/patch 不改变模块路径 `/v2`，`modMajor > baseMajor` 在数学上恒为 false，v2.x 内不可能通过环境变量放行 BREAKING。
2. **全深度类型化 `api-surface.json`（`internal/apisurface`）**：
   - 顶层为带版本号的对象（`schema_version: 2`、`module`、`generated_by`、`packages[]`；`skillcheck`/`archcheck`/`apisurface -diff` 兼容历史裸数组基线）。
   - 使用 `golang.org/x/tools/go/packages`（`Tests: false`）与 `go/types` 加载全部公开包（排除 `internal`、`examples`、`cmd`、`docs`、`scripts`、`site`、隐藏目录与嵌套 module），任意包存在类型/编译错误即非零退出，拒绝产出残缺清单。
   - `package` 字段使用完整导入路径（如 `github.com/baibanser/risego/v2/orm`），同时新增 `name`（Go 包名，供 `skillcheck` 解析）、`layer`（读取 `docs/package-layers.json` 的 core/optional/professional；嵌套 module 向上查找仓库分层清单）、`status`（非 stable 时输出，`plugin` 标 `"experimental"`，稳定包省略该字段）、`deprecated`（解析 AST `Doc` 的 `Deprecated:` 段，含接口方法与导出结构体方法）与 `non_default`（两源合并：`docs/package-layers.json` 的 `symbol_exceptions` 提供分层/默认关闭符号，`docs/migration/README.md` §2 表格提供 `migration`/`deprecated` 规则；按包作用域解析，键使用真实导出符号名，方法使用 `*Type.Method` / `Type.Method` 全键；类别优先级 `deprecated > restricted > migration > advanced`）元数据。仅含 `_test.go` 的测试专用目录不进入事实源。
   - 移除 `curGlobal` 假移动豁免：缺失符号一律计入 `removed`，跨包同名出现仅作提示文本。
   - 读取旧版短键基线（如 `"orm"`）时自动归一为完整导入路径键并跳过字符串格式差异比较（语义兼容交由 `apicheck` 判定）。
3. **类型语义门禁 `internal/apicheck`**：
   - 使用官方 `golang.org/x/exp/apidiff.ModuleChanges`（基于 `go/types` 判断 Go 源码/方法值/结构体字面量兼容性）对比 `git archive <base>` 解压出的干净基线源码树与当前工作区（避免旧工作区脏改动污染基线）。
   - 收集所有 `!c.Compatible` 变更及新增公开包统计；存在不兼容项时委托 `compatgate.CheckBreakingAllowed` 裁决，未通过则 exit 1。
4. **CI 与发布流程收口（废止 ADR-092 §3 常驻变量方案）**：
   - `.github/workflows/ci.yml` 移除 `API_SURFACE_ALLOW_REMOVALS: ${{ vars.API_SURFACE_ALLOW_REMOVALS }}` 与 `API_SURFACE_BREAKING_ADR: ${{ vars.API_SURFACE_BREAKING_ADR }}` 环境注入，仓库 Settings 中遗留的同名 Variables 不再有任何效力（建议管理员删除以免误导）。
   - 需要 major BREAKING 时，仅通过 `workflow_dispatch` 或 `workflow_call` 的显式入参 `breaking_adr` 传入新 ADR 编号（经步骤 `env: BREAKING_ADR` 传递，不直接插值进 shell 脚本）；CI 脚本先独立比较当前与基线 `go.mod` 的 `/vN` 主版本，确认 `cur_major > base_major` 后才临时导出放行变量运行 `apicheck`。`apicheck` 放行时会打印 ADR 标题并提示人工确认“该 ADR 为本次变更新增/更新、经 ADR CODEOWNERS 评审通过”（门禁只校验文件存在且非 ADR-092，不校验新近性）。
5. **层级与元数据同步**：`docs/package-layers.json` 的 `surface_exempt` 清零（改为 `{}` 保留 schema 键），`queue/driver/redisbackend` 正常纳入 `api-surface.json`；`internal/archcheck` 与 `internal/skillcheck` 适配完整导入路径键与 `name` 字段。`apisurface -diff` 的基线目录可通过 `API_SURFACE_BASE_DIR` 指定（仅本地/受控 diff 路径使用，CI 主门禁为 `apicheck`）；字段契约见 `docs/architecture-boundaries.md`。

## 替代方案

- **保留仓库常驻 vars + 人工审核**：评审已证明常驻变量一旦设置便对后续所有 v2.x 提交长期生效，人工 reviewer 容易忽略 CI 日志中的“放行”提示，拒绝。
- **以 tag 名称（如 `v3.0.0`）判定 major**：tag 可在任意 commit 上打且 PR 阶段不存在 tag，会导致 major 分支开发期 PR 无法自测，改用 `go.mod` 模块路径主版本更可靠。

## 兼容性与影响

- 对框架外部使用者无 Go API 变更；对仓库贡献者，公开 API 变更须重新生成 `api-surface.json`（现含 `name`/`layer`/`status`/`deprecated`/`non_default` 字段）并保证 `internal/apicheck` 对基线无 `!Compatible` 报告。
- 历史基线（短键 `api-surface.json`）首次对比时仅检查符号存在性；跨大版本或基线可编译时统一由 `apicheck` 做语义裁决。
- ADR-092 中关于“v2.x 仓库 Variables 配置 `API_SURFACE_ALLOW_REMOVALS`/`API_SURFACE_BREAKING_ADR`”的建议自本 ADR 起废止（ADR-092 的 v2.0.0 发布事实与历史裁决保持原样）。
