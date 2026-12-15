# ADR-022：模板系统能力增强与 API 契约

- 状态：已采纳
- 日期：2026-12-13
- 落地状态：**M1–M4 已完成**（v1.6.0 已发布）——`view` 包（loader/名称解析/启动编译/
  `DevReload`/错误码）、`WithViewConfig`/`WithViewFuncs`、Starter 迁移；
  ThinkPHP 语法层（`{$x}`/`{if}`/`{volist}`/include/layout/extend/block）与行号定位；
  M4 过滤器全集/`Globals`/`view:check`/`view:list`/bench 已完成；
  `DevErrorHandler` 归属调整见 ADR-023（根包 `risego.DevErrorHandler{}` + `view.Location`）。
- 影响文档：02 §9、03 §4.2/§5.1/§12、05 §8、06 §7、security-checklist S02、
  `docs/template/`、`internal/templates/starter*`、`api-surface.json`

## 背景

`ctx.View` 已在 M2 交付并冻结签名（`stream.go:119`、docs/03 §5.1:140），
生产用法是「外部 `template.ParseGlob` + `risego.WithTemplates` 注入」。
该形态覆盖了渲染与转义，但存在九个已核实的缺口：

| # | 缺口 | 后果 |
| --- | --- | --- |
| G1 | `ParseGlob` 按文件基名注册 | 子目录同名模板静默互相覆盖 |
| G2 | 无 loader/resolver | 不支持子目录、`embed.FS` |
| G3 | 无空值语义 | `{$user.name}` 在 `user` 为 nil 时渲染失败 |
| G4 | 无 layout/extend/include | 页面复用靠复制 |
| G5 | 无 ThinkPHP 风格语法层 | 迁移体验缺失 |
| G6 | 错误无文件/行/列 | 排障成本高 |
| G7 | 无开发期重载 | 改模板必须重启 |
| G8 | 无静态检查命令 | 上线前无法预检 |
| G9 | 渲染失败统一 `internal_error` | 可观测性差 |

同时存在三条硬约束：公开 API 改动需 ADR 且受 `internal/apisurface -diff` 约束
（ADR-015）；S02 已验收「自动转义、无 `template.HTML` 直通」；错误一律
`*errs.Error`（ADR-001、AGENTS.md 规则 2）。

专项设计全文见 `docs/template/design.md`（V1.1）。

## 选项

| 方案 | 优点 | 缺点 | 结论 |
| --- | --- | --- | --- |
| A 维持现状 | 零改动 | G1–G9 全部保留 | 不选 |
| B 自研完整 HTML 引擎 | 语法自由 | 转义与维护成本极高，重复造轮子 | 不选 |
| C 在 `html/template` 上做受限语法编译 + `view` 包增强 | 复用标准库转义与并发安全；可控复杂度 | 需自建词法/语法/转译与行号映射 | **选定** |
| D 引入第三方模板引擎（pongo2 等） | 上手快 | 新增依赖与转义面，与 Go 生态脱节 | 不选 |
| E 改 `View` 为变参 `data ...any` | 表面灵活 | 无表达力增益，破坏已冻结签名 | 不选 |

## 决策

### 1. API 契约

```text
保持（已定，不改签名）
  func (c *Context) View(name string, data any) error

新增（纯新增，v1.6.0）
  risego.WithViewConfig(view.Config)
  risego.WithViewFuncs(template.FuncMap)
  view.Config / view.Renderer / view.DevErrorHandler

保留（逃生口，不删除）
  risego.WithTemplates(*template.Template)
```

- **名称解析双模**：先按注册键精确匹配（`"home.html"`），未命中再按无后缀映射
  （`"index/index"` → `index/index.html`）。注册键为相对模板根目录的路径，
  不再使用文件基名。
- `WithTemplates` 与 `WithViewConfig` **同时出现即启动失败**
  （`view.config_invalid`），不静默择一。

### 2. 明确不引入

| 项 | 决策 | 理由 |
| --- | --- | --- |
| `ctx.Assign` | 不引入 | `Context` 无通用容器；隐式状态累积与 D03 显式装配相悖；`View(name, data)` + 只读 `Globals` 已覆盖 |
| `raw` 过滤器 | 不提供 | 打开转义旁路，且模板层无法判断可信度 |
| `SafeHTML` 导出类型 | 不提供 | 维持 S02「无 `template.HTML` 直通」 |
| `{php}`/动态函数调用/任意表达式求值 | 不实现 | 安全边界 |
| `{load}` 标签 | 不实现 | 语义含糊（URL / 标签 / 依赖三义），收益低于歧义成本 |
| 多引擎抽象 | 不建 | 首期只有 HTML 页面模板 |

### 3. 包结构与分层

- 新建 `view/` 包（config/loader/resolver/render/data/funcs/filters/runtime/errors/dev + `parser/` + `compiler/`）。
- `view` **MUST NOT** 依赖根包；根包只依赖 `view.Renderer`，与
  `database/orm/validate` 同一分层规则（AGENTS.md 规则 1）。
- 撤销 docs/02 §9:189 的「`view/` 未建独立包」偏差记录。

### 4. 编译与错误

- extend/block/layout/include 在 `html/template.Parse` **之前**展开为一棵完整源码
  （AST 驱动、逐行拼接，禁止正则替换），以保证转义上下文与源位置一致；
  同时维护 `lineMap` 把产物行号映射回源文件行列。
- 错误一律 `*errs.Error`，码表 `view.*`（not_found / parse_failed / render_failed /
  missing_key / cycle / depth_exceeded / too_large / unknown_block /
  duplicate_block / ambiguous_name / func_invalid / expr_type / filter_type）。
- **定位信息 MUST NOT 放入 `Meta`**：`DefaultEncoder.EncodeError`
  （`response.go:63-69`）会把 `Meta` 序列化为响应 `data`，放进去即违反 S17。
  定位信息经 `WithCause` 携带，开发期由 `view.DevErrorHandler` 呈现。

### 5. 缓存与热重载

- 生产：启动编译一次，`atomic.Pointer` 发布，请求路径零锁、零 `Stat`。
- 开发：`Config.DevReload` 校验依赖 mtime，重建成功后原子替换；编译失败保留旧集合。
- 编译产物落盘、依赖图持久化、快照版本链 **不在 v1.6.0**，触发条件写入设计文档 §9.3。

### 6. CLI

`view:check` / `view:list` 归入 `cli` 包（应用二进制子命令），与
`route:list`（`cli.go:99`）、`config:check`（`cli.go:118`）一致；不提供
`view:clear`/`view:compile`。

### 7. 版本与兼容

- 目标 **v1.6.0**（minor）。
- 无导出符号移除或改名，`apisurface -diff` 预期通过。
- 两处**行为收紧**须记入 CHANGELOG：模板配置非法时启动即失败；
  `WithTemplates` 与 `WithViewConfig` 并存时启动失败。

## 影响

| 范围 | 动作 |
| --- | --- |
| docs/02 §9 | 更新仓库结构与偏差记录 |
| docs/03 §4.2 | 明示「不提供 `ctx.Assign`」 |
| docs/03 §5.1/§12 | `View` 行补充名称解析；签名总表新增三项 |
| docs/05 §8 | 引用本 ADR，登记两处行为收紧 |
| docs/06 | 追加 `view.*` 码；说明定位信息不进 `Meta` |
| security-checklist S02 | 结论不变，用例指向新增回归测试 |
| `api-surface.json` | 再生成 |
| `llms.txt` / `docs/en/` | 新增 `view` 能力与 `View` 语义 |
| `docs/template/` | 新增设计文档与语法/API/安全文档（Go 围栏受 doctest `-strict` 约束，目标 API 统一用 text 围栏） |
| `internal/templates/starter*` | 页面模板改为子目录约定（`resources/view/index/index.html`） |
| `.agents/skills/risego-controller` | 示例改用 `ctx.View("index/index", ...)` |

## 迁移

- **已有项目**：无需改动。`View` 签名不变、`WithTemplates` 保留、名称双模兼容
  `ctx.View("home.html")`。
- **新生成项目**：`rise new --template web|admin` 生成子目录结构，bootstrap 递归
  注册相对路径名称；旧平铺写法仍可用。
- **编译失败即启动失败**：若模板目录配置错误，原行为是首次请求报错，升级后启动即退出——
  属预期收紧，需在发布说明中提示。

## 后续（不在本 ADR 范围）

1. 落盘编译缓存与依赖图（触发条件：启动编译耗时超预算）。
2. XML TagLib 的 Go 风格扩展。
3. `ctx.Assign` 二审（触发条件：真实业务反复提出显式累积需求）。
4. `raw`/`SafeHTML`（触发条件：富文本业务确有需求，且需改写 S02 与用例）。
