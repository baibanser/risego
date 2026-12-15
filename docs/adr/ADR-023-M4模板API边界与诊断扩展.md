# ADR-023：M4 模板 API 边界与诊断扩展（过滤器/Globals/DevErrorHandler/CLI）

- 状态：已采纳
- 日期：2026-12-15
- 落地状态：v1.6.0 M4 已实现
- 影响文档：02、03、06、docs/template、api-surface.json、cli
- 修订：ADR-022 §11.3 中 `DevErrorHandler` 的归属表述

## 背景

M4 需交付过滤器全集、`Config.Globals`、开发错误页、`view:check`/`view:list` 与基准/文档。
实施前存在两处与既有设计冲突或未定义的边界：

1. design §11.3 要求 `view.DevErrorHandler` 实现根包 `ErrorHandler`（`Handle(*risego.Context, error)`），
   但 ADR-022 §5.4、AGENTS 规则 1 与 depguard 均规定 `view` MUST NOT 依赖根包。
2. `Globals` 合并规则只覆盖 map/nil，未定义与 struct 数据组合时的行为；
   `view` 编译产物与元数据为私有，CLI 无法在不新增访问面的前提下实现 `view:check`/`view:list`。

## 决策

### 1. DevErrorHandler 归属

- 选项：A 允许 `view` 导入根包（破坏分层）；B 在 view 侧复制 `Context` 形状（无法满足接口）；
  C 根包实现处理器 + view 提供只读诊断 API（选定）。
- 根包新增 `risego.DevErrorHandler{}`（实现 `ErrorHandler`），用法
  `risego.WithErrorHandler(risego.DevErrorHandler{})`；非 `view.*` 错误委托 `DefaultErrorHandler`。
- `view` 新增只读 `ErrorLocation{File, Line, Col, Snippet, IncludedFrom}` 与 `Location(err) (ErrorLocation, bool)`；
  处理器仅通过该 API 读取定位，所有动态文本经 `html.EscapeString` 输出。
- 生产 MUST NOT 装配 `DevErrorHandler`；`Context.View` 缓冲与默认处理器行为不变。

### 2. `Globals` 合并语义

- `Globals` 为空：`data` 原样透传，保留 struct 方法。
- `Globals` 非空：`nil`/`map[string]any`/字符串键 map/struct 与 Globals 合并为新 map（显式数据优先）；
  struct 按导出字段转 map，方法在模板中不可用；其他类型返回 `view.config_invalid`。
- `New` 时冻结 `Globals` 的浅拷贝；`Render` 永不修改 Globals 或调用方 map。

### 3. 模板元数据与 CLI

- `view.Manager` 新增只读方法：`Templates() []TemplateInfo`、`Check() error`、`Compiled(name) (string, bool)`；
  公开 `TemplateInfo{Name, Alias, File, Dependencies}`。
- 根包新增 `(*App).ViewManager() *view.Manager`（未启用为 nil）。
- `cli` 新增应用内置子命令：
  - `view:check [--dump]`：重新校验当前 FS（不替换线上集合），失败返回非 0；未启用视图打印跳过并返回 0；
    `--dump` 显式输出编译产物（仅排障）。
  - `view:list [--tree]`：输出注册键、别名、源文件与依赖树。
- 不新增落盘缓存/`view:clear`/`view:compile`（维持 ADR-022 决策）。

### 4. 过滤器与 `view.filter_type`

- 过滤器集合冻结为：`default`、`upper`、`lower`、`trim`、`length`、`date`、`number_format`、`json`；
  **不提供** `raw`/`html`（S02）。
- `upper`/`lower`/`trim` 仅接受 string/`[]byte`/nil；`date` 仅接受 `time.Time`/`*time.Time`，
  格式子集 `Y m d H i s` 编译期校验；`number_format` 小数位 0..10、四舍五入 half away from zero；
  `json` 输出经 `html/template` 转义。
- 新增错误码 `view.filter_type`（500，定位信息仍只进 cause）。

## 影响

| 范围 | 动作 |
| --- | --- |
| `view` | 新增 `info.go`（`TemplateInfo`/`Templates`/`Check`/`Compiled`）、`diagnostics.go`（`ErrorLocation`/`Location`）、`data.go`（Globals 合并）；更新 `config.go`/`errors.go`/`runtime.go`/`manager.go` |
| 根包 | 新增 `dev_error.go`（`DevErrorHandler`）与 `App.ViewManager()` |
| `cli` | 新增 `view:check`/`view:list` 子命令 |
| docs/template | 新增 architecture/configuration/api/functions/filters/migration-thinkphp51/ai-rules/examples；更新 README/syntax/variables/errors/design |
| 文档 | `docs/02`、`docs/03`、`docs/06`（`view.filter_type`）、security-checklist、CHANGELOG、mkdocs |
| 门禁 | `api-surface.json` 再生成；doctest `-strict`、skillcheck 保持通过 |
