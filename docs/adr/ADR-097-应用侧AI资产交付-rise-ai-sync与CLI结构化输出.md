# ADR-097：应用侧 AI 资产交付、rise ai:sync 与 CLI 结构化输出（--json / rise docs）

- 状态：已采纳（Accepted，评审整改 P0/P1）
- 日期：2026-12-25
- 实现状态：已实现（Implemented；`internal/templates/appskills`、`starter/AGENTS.md.tmpl`、`CLAUDE.md.tmpl`、`internal/scaffold/ai_context.go`、CLI 命令与测试已落地）
- 影响文档：`internal/templates/templates.go`、`internal/templates/starter/AGENTS.md.tmpl`、`internal/templates/starter/CLAUDE.md.tmpl`、`internal/templates/appskills/**`、`internal/scaffold/scaffold.go`、`internal/scaffold/ai_context.go`、`cmd/rise/main.go`、`cmd/rise/json.go`、`cli/cli.go`、`.github/workflows/ci.yml`、`docs/ai-context.md`、`README.md`、`docs/quickstart.md`、`llms.txt`、`AGENTS.md`、`CHANGELOG.md`
- 关联 ADR：ADR-089、ADR-091、ADR-095

## 背景

评审发现“AI 资产断链”：

1. `docs/ai-context.md` 声称生成项目遵循“自身 `AGENTS.md`”，但 `rise new` 实际只生成 `.risego-version`、代码与 README，**没有生成 `AGENTS.md`、`CLAUDE.md` 或任何 `.agents/skills`**。
2. 框架仓库的 `.agents/skills/` 16 个 Skill 是给**框架仓库维护者**使用的（含 `go test ./orm/...`、修改导出符号须同步 `api-surface.json`、补 ADR、`doctest -strict ./docs ... .agents/skills` 等指令），且「正确 API」大量用 ` ```text ` 伪代码块（无 `package` 声明，`doctest` 直接跳过，仅 `skillcheck` 用正则核对符号名，参数个数/类型/返回值不匹配均发现不了）。若直接塞进业务项目，会误导 AI 代理在业务仓库里改框架元数据。
3. AI 编程工具依赖稳定机器输出：`rise doctor`、`rise new`、`make:*`、`app route:list` 只输出人类可读文本；`rise docs` 只打印两行固定文案（`文档仓库：risego/docs...`），AI 无法据此读到与当前依赖版本一致的文档。

## 决策

1. **仓库技能与应用技能物理分离**：
   - `.agents/skills/` 继续服务框架仓库维护（保留既有 `docs_consistency_test.go` 契约与守卫），不混入应用项目。
   - 新增应用专用技能源目录 `internal/templates/appskills/<name>/SKILL.md`（同为 16 个领域名，经 `//go:embed all:appskills` 打包进 CLI 二进制，文件名是 `.md` 而非 `.tmpl`，原样复制不经 `text/template` 渲染）。每个技能：
     - 只写业务应用开发内容，不含框架维护者指令，不用链接指向业务仓库中不存在的相对路径；
     - 保留 `适用版本：vX.Y.Z+`、`## 模块用途`、`## 正确 API`、`## 常见反例`、`## 参考` 结构以兼容 `skillcheck`；
     - 「正确 API」的每个 ` ```go ` 块都是带 `package` 声明的完整可编译包（`doctest -strict` 16/16 通过、0 跳过），「常见反例」用 `text` 或自然语言表述。
   - CI quality 门禁同时跑应用技能的 `doctest -strict`（Doctest 步骤）与 `skillcheck`（Skills 版本绑定步骤，对 `api-surface.json` + `storage/s3/api-surface.json`），集成侧同时覆盖仓库侧与 `internal/templates/appskills`，杜绝应用技能与公开 API 漂移。
2. **`rise new` 默认交付应用 AI 资产 + `rise ai:sync` 持续同步**：
   - `renderProjectFiles` 自动包含 `AGENTS.md`（由 `starter/AGENTS.md.tmpl` 渲染模块名与版本）、`CLAUDE.md`（指向并 `@AGENTS.md` 引入）与 16 个 `.agents/skills/<name>/SKILL.md`。
   - 新增 `internal/scaffold.SyncAIContext(root, version string, force bool) (AISyncResult, error)` 与 CLI `rise ai:sync [--force] [--json]`：
     - 版本以项目 `go.mod` 的 risego 依赖版本（或 `.risego-version` 标记）为准；调用方 CLI 版本低于项目依赖版本时拒绝同步并提示升级 CLI；`AGENTS.md` 渲染项目实际版本；
     - 16 个框架托管 `.agents/skills` 以 CLI 内嵌版本刷新；应用项目 `.agents/skills/` 目录内的 `.risego-manifest.json` 记录上次写入哈希，用户本地改过的托管 Skill 默认跳过，`--force` 才覆盖；
     - `AGENTS.md`/`CLAUDE.md` 默认仅缺失时创建，已存在则跳过（保护用户本地规则定制），`--force` 覆盖前先写 `<file>.bak` 备份；结果区分 `created/updated/unchanged/skipped`。
3. **CLI `--json` 机器可读契约（各命令本地 flag，非全局共享变量）**：
   - `rise new --json`：输出 `{ok, root, module, version, template, files[], modified[]}`；`root` 为绝对路径，`files` 仅列本次创建的文件。
   - 全部 `rise make:* --json`：统一包装器用执行前后文件 SHA-256 快照 diff 计算并输出 `{ok, command, root, created[], modified[]}`（静默生成器原有的 stdout 文本日志）。
   - `rise doctor --json`：输出 `{ok, version, failed, checks[{name,status,detail}]}`（status 为 `pass`/`fail`/`skip`/`info`），**失败时仍输出完整 JSON 并以 exit code 1 结束**（通过内部哨兵错误 `errJSONReported` 阻止 cobra 二次打印 Usage 或纯文本错误）；同时核对项目 `go.mod` risego 依赖版本与 CLI / `.risego-version` 的一致性。
   - 应用内建子命令 `app route:list --json`：在 `cli` 包内输出 `{ok: true, count, routes[{method,pattern,name,route_name,middleware_count}]}`（错误时输出 `{ok:false,error,code,status}` 并静默非零退出，不再混入 cobra 文本错误）；不改动公开 `RouteInfo` 结构体 tag。
   - 上述命令在 `--json` 出错时统一输出 `{"ok": false, "error": "<message>", "code": "...", "status": 400, "meta": {...}}`（`*errs.Error` 结构化字段；非 `*errs.Error` 退化为 `{ok:false,error}`）并返回非零退出码。
4. **`rise docs [--topic kw] [--json]` 实用化**：
   - 优先识别当前目录所属模块本身就是框架仓库（本地开发）；否则用 `go mod download -json github.com/baibanser/risego/v2` 定位模块缓存解压目录（兜底 `go list -m`，修复 `TrimSpace` 吃掉末尾 tab 导致 `.Dir` 与 `.Version` 错位的解析陷阱）。
   - 基于真实文件存在性返回预置主题（quickstart/guides/migration/tp51/orm/architecture/...）的绝对路径映射；`--topic` 支持关键字过滤并额外搜索 `docs/adr/` 下匹配文件名；输出 `module_dir`、`version`、`pkg_go_dev` 与 `docs[]`。

## 兼容性与影响

- 无既有公开 Go API 变更；CLI 仅新增 `--json`/`ai:sync`/`docs` 能力，默认不带 `--json` 的输出格式保持原样。
- `rise new` 生成目录多出 `AGENTS.md`、`CLAUDE.md` 与 `.agents/skills/`（均为文档文件，不参与编译，不影响 `archcheck` 的 Starter core-only 闭包守卫）。
- 应用侧 `AGENTS.md` 与框架仓库根 `AGENTS.md` 职责完全分离，避免规则互相污染。
