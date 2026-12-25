# 《RiseGo 模板系统专项重构与完善设计文档》

| 项目 | 内容 |
| --- | --- |
| 版本 | **V1.1**（2026-12-13 修订；V1.0 初稿） |
| 状态 | ADR-022 已采纳；v1.6.0 已交付 M1–M4（模板系统随 v1.6.0 发布） |
| 基线 | RiseGo **v1.5.0** 工作树（2026-12-13 源码核查） |
| 目标版本 | **v1.6.0**（minor，非破坏性） |
| 适用项目 | baibanser/risego |
| 文档位置 | `docs/template/design.md`（已并入仓库，受 `internal/doctest -strict` 门禁） |
| 上游文档 | `docs/01–06`（权威）、ADR-001/015/021、`AGENTS.md` |

## 修订记录

| 版本 | 日期 | 变更 |
| --- | --- | --- |
| V1.0 | — | 初稿：范围、技术路线、语法兼容、测试与验收框架 |
| V1.1 | 2026-12-13 | ① 现状判断改为**带证据的事实基线**，删除“待盘点”占位；②`View` 签名维持 `data any` 不变，删除变参提议；③ 新增“兼容性与版本决策”章节与 ADR 前置要求；④ 新增“编译方案”核心章节（文本级展开、行号映射、空值与类型语义）；⑤ 缓存/依赖追踪降级为 v2 规划，首期给最小实现；⑥ 错误模型由自建 `TemplateError` 改为 `*errs.Error` + 码表；⑦ CLI 命令归入 `cli` 包（对齐 `route:list`/`config:check`）；⑧ 删除 `Delimiters`/`Cache` 等未决配置项；⑨ 修正 Mermaid 围栏、阶段缩进与重复章节；⑩ 新增文档影响面清单与工作量量级估算 |

## 与既有文档的关系

| 既有文档 | 本文的关系 |
| --- | --- |
| `docs/03-API设计规范.md` §5.1（响应方法签名表） | 本文是 `View` 语义的**细化**，不改签名；落地后需在 §12 签名状态总表追加新公开 API |
| `docs/02-总体架构设计规范.md` §9（仓库结构） | 本文新建 `view/` 包，需**撤销**该节“`view/` 未建独立包”的偏差记录 |
| `docs/05-实施与质量验收规范.md` §8（兼容政策）/§5（doctest） | 本文所有 API 变更走 §8 流程；示例代码受 doctest 约束 |
| `docs/security-checklist.md` S02 | 本文维持“无通用的 `template.HTML` 直通”；V2.0/ADR-076 的唯一受控例外是应用层显式注册的 `paginate.Links` 等受信展示函数 |
| `AGENTS.md` 强制规则 2/7 | 错误一律 `*errs.Error`；公开 API 变更附 ADR |

---

## 一、项目背景与重构目标

RiseGo 的定位是：保留 ThinkPHP 5.1 简洁、易用的开发体验，同时采用 Go 的工程化思想，构建一套更适合现代 Go 项目、也更容易被 AI 理解和使用的 Web 开发框架。

模板系统不仅负责 HTML 页面渲染，还涉及模板组织、变量传递、继承、缓存、安全转义、开发调试与生产性能。

本专项**不是**从零建设模板系统，而是在已交付的 `ctx.View`（`html/template`）之上做**原位增强**：

1. 保留 `ctx.View(name, data)` 这一唯一渲染入口，不新增平行入口。
2. 补齐 loader / 名称解析 / 布局继承 / 空值语义 / 错误定位等真实缺口。
3. 保持默认自动转义与“无通用 `template.HTML` 直通”的安全结论（S02）；V2.0 仅对显式注册的受控分页输出开放 `template.HTML`。
4. 不为了兼容 PHP 而引入任意代码执行。

### 1.1 范围

| 范围 | 是否纳入 | 落点 |
| --- | --- | --- |
| HTML 页面模板渲染 | 必须 | 首期（P0） |
| 模板目录扫描与名称解析（含子目录） | 必须 | 首期（P0） |
| 变量输出与自动转义 | 必须 | 首期（P0） |
| 条件、循环 | 必须 | 首期（P0） |
| include / layout / extend / block | 必须 | 首期（P0） |
| 变量过滤器与自定义函数 | 必须 | 次期（P1） |
| 编译期错误定位（文件/行/列） | 必须 | 首期（P0） |
| 开发期热重载 | 必须 | 次期（P1） |
| 模板变量赋值 `ctx.Assign` | **不纳入首期** | 见 §5.3 |
| `raw` 过滤器 / `SafeHTML` 导出类型 | **不纳入首期** | 见 §10.3 |
| XML TagLib 完整兼容 | 暂不要求 | 见 §7.8 |
| PHP 原生代码执行 | 不实现 | — |
| ThinkPHP 全部历史语法逐项兼容 | 不作为目标 | 见 §16 |

### 1.2 核心设计原则

- **API 收敛**：同一功能只保留一种主要调用方式，不为兼容堆叠别名。
- **安全优先**：默认 HTML 自动转义，不允许模板任意执行 Go/PHP 代码。
- **原地增强**：不新建与 `ctx.View` 并行的渲染入口，不破坏已冻结签名。
- **语法边界明确**：`{{ }}` 归 Go，`{$...}`/`{tag ...}` 归 RiseGo，互不越界。
- **可定位**：任何模板错误都能回到原始文件、行、列。
- **职责分离**：页面模板、CLI 脚手架模板、邮件模板各自独立。

---

## 二、现状基线（2026-12-13 核查）

本节替代 V1.0 的“根据初步核查……应先做基线盘点”。基线核查已完成，结论如下。

### 2.1 已有能力（证据）

| 能力 | 证据 | 结论 |
| --- | --- | --- |
| 页面渲染入口 | `stream.go:119` `func (c *Context) View(name string, data any) error` | 已实装，走 `ExecuteTemplate` → `resp.body` |
| 模板注入 | `stream.go:336` `WithTemplates(*template.Template)`；`app.go:78` `templates *template.Template` | 已实装 |
| 签名冻结 | `docs/03-API设计规范.md:140` `View(name string, data any) error`（已定） | **不得改签名** |
| 兼容门禁 | `api-surface.json:775`（`WithTemplates`）、`:850`（`*Context.View`） | 受 ADR-015 机检保护 |
| 安全结论 | `docs/security-checklist.md:6` S02：自动转义、**无 `template.HTML` 直通** | 已验收 |
| 包结构偏差记录 | `docs/02-总体架构设计规范.md:189`：`view/` 未拆包，能力已交付 | 本文需撤销该记录 |
| 渲染缓冲 | `response.go:11-17`（D09：只记录意图，handler 返回后统一写出） | `View` 已符合边界 |
| 脚手架模板 | `internal/templates/templates.go:7`（`go:embed`） | 与页面模板完全隔离，正确 |
| Starter 用法（v1.5.0 发布时） | `internal/templates/starter/bootstrap/app.go.tmpl:29` `template.ParseGlob("view/*.html")`；`routes/web.go.tmpl:12` `c.View("home.html", nil)` | 平铺目录 + 带后缀名称 |
| CLI 子命令风格 | `cli/cli.go:99` `route:list`、`:118` `config:check` | `view:*` 应归此包 |

**结论：模板运行时能力已存在且已被契约冻结。本专项是增强，不是新建。**

> 基线差异：上表为 v1.5.0 发布时状态。本批已把 Starter 改为子目录约定
> （`loadViews` 递归注册 + `c.View("index/index")`，见 §8.1 与 CHANGELOG v1.6.0 段），
> 框架侧 `View` 与其双模解析保持不变。

### 2.2 真实缺口

| # | 缺口 | 影响 | 优先级 |
| --- | --- | --- | --- |
| G1 | `template.ParseGlob` 按**文件基名**注册，`index/index.html` 与 `user/index.html` 会静默互相覆盖 | 子目录不可用，属隐性正确性缺陷 | P0 |
| G2 | 无 loader/resolver：不支持子目录、不支持 `embed.FS`/`fs.FS` | 生产打包方式受限 | P0 |
| G3 | 无变量空值与多层路径语义：`{$user.name}` 在 `user` 为 nil 时执行报错 | 与 ThinkPHP 体验冲突 | P0 |
| G4 | 无布局/继承/include | 页面复用只能靠复制 | P0 |
| G5 | 无语法层（`{volist}`/`{if}`/`{$x}`） | 迁移体验缺失 | P0 |
| G6 | 错误无文件/行/列定位（`stream.go:126` 仅 `errs.Wrap` 一层文案） | 排障成本高 | P0 |
| G7 | 无开发期重载，改模板必须重启 | DX 差 | P1 |
| G8 | 无模板检查命令 | 上线前无法静态校验 | P1 |
| G9 | `View` 渲染失败统一 `internal_error`，无细分码 | 可观测性差 | P0 |

### 2.3 本文因此不做的事

- 不重写 `View` 签名（G3/G4 在编译层与 loader 层解决）。
- 不引入第二套模板引擎（见 §17）。
- 不建独立“编译产物缓存目录”：编译产物常驻内存是本设计的唯一形态（§9）。

---

## 三、兼容性与版本决策（ADR-022 前置）

**本专项的公开 API 变更必须先立 ADR-022《模板系统能力增强与 API 契约》。** 依据：`AGENTS.md:14`、`docs/05 §8`（第 4/5 条）、ADR-015。

### 3.1 决策表

| 决策项 | 决策 | 兼容性 | 依据 |
| --- | --- | --- | --- |
| `Context.View` 签名 | **保持** `View(name string, data any) error` | 无破坏 | `docs/03 §5.1:140` 已定 |
| 模板名称解析 | **双模**：先按注册键精确匹配（`"home.html"`），未命中再按无后缀映射（`"index/index"`） | 向后兼容 | 兼容已生成项目与历史平铺写法 |
| `WithTemplates` | **保留但 Deprecated**，手工装配/测试逃生口，v2.x 内保留兼容（后续 major 评审清退计划） | 无破坏 | 已有 `api-surface.json:775` |
| 新增 `WithViewConfig` | 新增，集中配置目录/FS/后缀/空值策略/限额 | 纯新增 | 本文 §5.2 |
| `WithTemplates` 与 `WithViewConfig` 同时使用 | **fail fast**（`view.config_invalid`），不静默择一 | 行为收紧 | 避免歧义配置 |
| `ctx.Assign` | **首期不引入** | 无变更 | §5.3 |
| `raw` 过滤器 / `SafeHTML` | **首期不提供** | 无变更 | §10.3、S02 |
| 包结构 | 新建 `view/` 包，撤销 `docs/02:189` 偏差记录 | 无破坏（新包） | §12 |
| 模板加载失败时机 | Start 期 fail fast（原为首次渲染报错） | 行为收紧 | §9.1 |
| 目标版本 | v1.6.0 | minor | 无符号移除 |

### 3.2 BREAKING 判定

**无符号移除或改名**，`internal/apisurface -diff` 预期通过（纯新增）。

但以下两条属**行为收紧**，必须在 CHANGELOG 记录，不需 `API_SURFACE_ALLOW_REMOVALS`：

1. 模板目录配置错误时启动即失败，不再拖到首次请求。
2. `WithTemplates` 与 `WithViewConfig` 并存时启动失败。

### 3.3 为什么不做变参 `View` 与 `ctx.Assign`

- 变参 `data ...any` 相对 `data any` 没有任何表达力增益（真正需要的是 `map[string]any`），却要改已定签名、触发兼容门禁人工评审、并给所有调用方带来阅读负担。
- `Context` 当前**没有通用数据容器**（`context.go:22-39` 仅有 `user/locale/sess` 等具名字段），新增 `Assign` 等于新增一条公开状态通道；而隐式累积状态与 D03“显式依赖”取向相悖。首期用 `View(name, data)` 显式传参 + 只读 `Globals`（§5.3）覆盖需求；若真实业务反复提出，再立 ADR 二审。

---

## 四、技术路线

### 4.1 选型

**以 Go `html/template` 为最终 HTML 渲染引擎，在其上实现受限的 ThinkPHP 风格语法。**

| 方案 | 优点 | 缺点 | 结论 |
| --- | --- | --- | --- |
| 直接用 `html/template` | 安全、成熟、标准库、并发 Execute 安全 | 与 TP 语法差异大 | 作为底层 |
| 自研完整 HTML 引擎 | 自由度高 | 安全与维护成本高 | 不推荐 |
| TP 语法编译到 Go 模板 | 兼顾迁移体验与生态 | 需自建词法/语法/转译 | **采用** |

### 4.2 两层语法与边界

```text
第一层（Go 原生，原样透传）
<h1>{{ .Title }}</h1>
{{ range .Articles }}<h2>{{ .Title }}</h2>{{ end }}

第二层（RiseGo 简化语法，由本专项解析）
<h1>{$title}</h1>
{volist name="articles" id="item"}<h2>{$item.title}</h2>{/volist}
```

边界规则（MUST）：

1. `{{` 起始到 `}}` 的一段**原样透传**，不由 RiseGo 解析；其中不得出现 `{tag}` 形式。
2. `{` 之后紧跟 `$`、`/` 或**标签白名单**名称时，才进入 RiseGo 解析；否则视为普通文本（见 §4.3）。
3. 同一文件允许两层混用，但不允许把 Go 动作嵌入 TP 标签属性值。

### 4.3 词法识别规则（解决 CSS/JS 大括号）

`{` 被识别为语法起始，仅当满足其一：

| 形态 | 示例 | 处理 |
| --- | --- | --- |
| `{$` 变量 | `{$user.name}` | 变量输出 |
| `{/` 闭合 | `{/volist}` | 闭合标签 |
| `{` + 白名单名 + 空白/`}` | `{if ...}`、`{include ...}` | 标签 |
| `{literal}` … `{/literal}` | — | 内容原样输出，不解析 |
| 其他 | `<style>.a{color:red}</style>`、JS 对象字面量 | **普通文本** |

标签白名单为**封闭集合**（`if`/`elseif`/`else`/`volist`/`foreach`/`include`/`extend`/`block`/`layout`/`literal`/`switch`/`case`/`default`/`present`/`notpresent`/`empty`/`notempty`/`compare`/`range`）。白名单外的一律按文本处理，因此内联 CSS/JS 不会被误判。新增标签必须同步白名单、文档与测试。

### 4.4 编译流水线

```mermaid
flowchart TD
    A["Loader 读取源文件<br/>记录原始行号"] --> B["Lexer<br/>区分透传区 / 标签 / 变量 / literal"]
    B --> C["Parser → AST<br/>每节点保留 file/line/col"]
    C --> D["结构展开<br/>extend / block / layout / include<br/>输出最终源码 + lineMap"]
    D --> E["语法转译<br/>AST 节点 → Go 动作<br/>逐行替换，行数不变"]
    E --> F["html/template.New(name).Funcs().Option().Parse"]
    F --> G["错误回填：产物行号 → 源文件行列"]
    G --> H["发布不可变 *template.Template"]
    H --> I["并发 Execute"]
```

约束：

- 继承/布局/include 的展开在 **AST 层**完成（§6.1、§6.2）。
- 转译**逐行替换**，保持行数一一对应（§6.3）。
- 编译产物不对外暴露，不写入用户可读目录。

### 4.5 保留字与冲突

| 语法 | 归属 | 说明 |
| --- | --- | --- |
| `{{ .Name }}` | Go | 透传 |
| `{$name}` | RiseGo | 编译为 `{{ __rgValue .name }}` |
| `{if ...}` `{/if}` | RiseGo | 编译为 `{{ if ... }}` |
| `{volist}` / `{foreach}` / `{range}` | RiseGo | `{range}` 与 Go `range` 关键字无关，因作用域不同 |
| `{block}` / `{extend}` / `{layout}` | RiseGo | 结构指令，编译期消除 |
| `{literal}` | RiseGo | 原文块 |

Go 模板分隔符**固定为 `{{ }}`，不提供配置**。V1.0 中的 `Delimiters` / `LeftDelimiter` / `RightDelimiter` 全部删除：RiseGo 语法由自有词法处理，翻译产物必然使用 `{{ }}`，暴露分隔符配置只会制造冲突面。

### 4.6 明确不做的语法

- `{php}...{/php}` 或任何嵌入式代码执行。
- 任意表达式求值（仅 §6.6 的受限表达式）。
- 动态函数名调用（`{$x|$fn}` 之类）。
- TP 的 `{load}`（语义含糊，与 include 混淆，见 §7.8）。

---

## 五、API 设计

### 5.1 渲染入口（签名不变）

```text
func (c *Context) View(name string, data any) error
```

语义（增强部分用粗体标出）：

- `name`：模板名称。**先按注册键精确匹配**（如 `"home.html"`），未命中再按无后缀映射（如 `"index/index"` → `index/index.html`）。
- `data`：`nil`、`map[string]any` 或 struct。**为 nil 时等价于空 map**。
- 渲染成功：`Content-Type: text/html; charset=utf-8`、状态 200、写入缓冲 body（D09 不变）。
- 渲染失败：返回 `*errs.Error`（码见 §11.1），**不写入部分 body**。

控制器写法不变：

```text
func (c *HomeController) Index(ctx *risego.Context) error {
    return ctx.View("index/index", map[string]any{
        "title": "RiseGo",
        "name":  "World",
    })
}
```

### 5.2 装配 API

```text
（目标 API；随 ADR-022 落地后才可复制使用）

app := risego.New(
    risego.WithViewConfig(view.Config{
        Directory: "view",
        Suffix:    ".html",
        MissingKey: view.MissingKeyEmpty, // 缺失变量输出空串
        DevReload:  true,                 // 仅开发环境
        Globals: map[string]any{
            "site_name": "RiseGo",
        },
    }),
)
```

`view.Config` 字段（分批落地：M1 前六项与 `Funcs`；M2/M3 深度限制；M4 `Globals`）：

| 字段 | 类型 | 默认 | 状态 | 说明 |
| --- | --- | --- | --- | --- |
| `Directory` | `string` | `"view"` | M1 | 模板根目录；`FS` 为 nil 时读取该磁盘目录 |
| `FS` | `fs.FS` | `nil` | M1 | 非 nil 时**直接作为模板根**（需子目录由调用方 `fs.Sub`）；支持 `embed.FS`/`fstest.MapFS` |
| `Suffix` | `string` | `".html"` | M1 | 模板后缀，必须以 `.` 开头 |
| `MissingKey` | `MissingKeyPolicy` | `MissingKeyEmpty` | M1 | `MissingKeyEmpty` / `MissingKeyError`（开发严格） |
| `DevReload` | `bool` | `false` | M1 | 内部 200ms 节流比对文件集合与 mtime（P-15），变化则重建并原子替换 |
| `MaxTemplateSize` | `int64` | `1 << 20`（1 MiB） | M1 | 单模板文件上限 |
| `Funcs` | `template.FuncMap` | `nil` | M1 | 与 `WithViewFuncs` 叠加，重名报错 |
| `MaxIncludeDepth` | `int` | `32` | M2（已实现） | include 展开深度上限 |
| `MaxExtendDepth` | `int` | `8` | M3（已实现） | extend/layout 继承链上限 |
| `Globals` | `map[string]any` | `nil` | M4（已实现） | 启动期只读全局数据，渲染时合并新 map（struct 合并见 ADR-023） |

函数注册（另一种写法，二者等价）：

```text
（目标 API）

app := risego.New(
    risego.WithViewConfig(view.Config{Directory: "view"}),
    risego.WithViewFuncs(template.FuncMap{
        "format_date": func(t time.Time) string { return t.Format("2006-01-02") },
    }),
)
```

`WithViewFuncs` 在 `risego.New(...)` 装配阶段注册；`New()` 之后再调用直接 panic（§9.2）。注册校验规则见 §10.4。

已删除项及理由：

| V1.0 字段 | 处置 | 理由 |
| --- | --- | --- |
| `Delimiters` + `LeftDelimiter`/`RightDelimiter` | 删除 | 分隔符固定 `{{ }}`（§4.5） |
| `Cache bool` | 删除 | 编译产物常驻内存是唯一形态；“关缓存”=每请求重新 Parse，属反模式 |
| `AutoReload` | 改名 `DevReload` | 语义明确为“开发期重载”，生产 MUST 关闭 |

### 5.3 变量传递与优先级

```text
优先级（高 → 低，同名键后者被前者覆盖）
1. View(name, data) 显式传入
2. Config.Globals 全局只读数据
```

规则（MUST）：

- 合并产生**新 map**，禁止修改 `Globals` 或调用方传入的 map（并发安全）。
- **不提供** `ctx.Assign`。理由见 §3.3；若未来引入，必须复用 `Context` 请求级字段（`SEC-004` 已取消池化，见 `context.go:41-44`），并按 `View > Assign > Globals` 合并。
- 禁止在模板函数内修改全局状态（§10.4）。

### 5.4 与 D09 / Response 的边界

模板引擎只**产生渲染结果**；HTTP 生命周期由 Context 负责：

| 责任 | 归属 |
| --- | --- |
| 读取模板、编译、Execute | `view` 包 |
| 设置状态码/Header、写入缓冲、生产错误脱敏 | 根包 `Context` |
| 响应写出时机 | 框架统一写出（D09，`docs/03 §5.2`） |

`view` 包 **MUST NOT** 依赖根包（避免循环依赖，与 `database/orm/validate` 同一分层规则）；根包只依赖 `view` 的公开接口。

### 5.5 ThinkPHP 5.1 API 映射

| ThinkPHP 5.1 | RiseGo | 处理 |
| --- | --- | --- |
| `view()` / `fetch()` | `ctx.View()` | 单一入口，不提供 `Display/Render/Fetch` |
| `assign()` | `View(name, data)` 显式传参；常量走 `Globals` | 首期无 `ctx.Assign` |
| `display()` | 不提供 | 不建议增加别名 |
| 模板变量输出 | `{$name}` | 编译实现 |
| `volist` / `foreach` / `include` / `layout` / `extend` / `block` | 同名 | 编译实现 |
| 模板过滤器 | 受控过滤器 | 常用语义，`raw` 除外 |

---

## 六、编译方案（本专项技术核心）

### 6.1 为什么必须在 Parse 前做文本级展开

`html/template` 自带 `{{block}}`/`{{template}}` 组合能力，且转义上下文会随调用传播，简单场景可行。本设计仍选择在 Parse 前做文本级展开，理由是三处具体摩擦，而非“标准库无法做到”：

| 摩擦点 | `{{block}}`/`{{template}}` 方案 | 文本级展开方案（本设计） |
| --- | --- | --- |
| layout 占位 | 需在 `{__CONTENT__}` 处生成 `{{template "__content"}}`，并额外管理这些内部模板名 | 直接内联，不引入内部模板名 |
| 错误坐标 | 每个切片是独立具名模板，报错为（模板名, 行），需再映射回源文件 | 单一产物 + `lineMap`，行列直接对应源文件（§6.3） |
| 多上下文复用 | 同一 block 复用于文本/属性/脚本时，转义随调用点推导，从源模板位置难以判断结果 | 每次都在实际位置内联，转义与源位置严格对应 |

另一个现实因素：TP 的 `{block}` 允许出现在任意位置（含属性值与内联脚本）。若要求每个 block 都成为独立模板，就得让业务改写 `href="{block name='link'}/home{/block}"` 这类写法——而这正是迁移体验要保留的部分。

因此本设计要求：**在 `html/template.Parse` 之前，把 extend/block/layout/include 展开成一份完整源码**，让上下文分析在完整、闭合的 HTML 结构上一次完成。取舍是必须实现并测试 `lineMap`（§6.3），成本已计入 §13.3。

**“文本级展开”与“禁止字符串替换”不矛盾**，两者的区别必须写进实现文档：

| 允许 | 禁止 |
| --- | --- |
| AST 驱动、逐行拼接、每行可追溯到源文件 | 用正则表达式对整文件做替换拼出继承结构 |
| 展开结果参与 Parse，行数一一对应 | 先 Parse 再用 `{{template}}` 拼装切片 |
| 结构指令（extend/block/layout）在展开期消除 | 在渲染期做结构判断 |

### 6.2 展开算法

1. 读取入口模板，解析为 AST。
2. 若存在 `{extend name="X" /}`：递归加载 X（深度 ≤ `MaxExtendDepth`，链上出现重复即 `view.cycle`），收集子模板的 block 定义。
3. 自顶向下展开父模板：遇到 `{block name="n"}` 时，用子模板同名 block 的**子树**替换父模板中的对应节点；无覆盖则保留父默认内容。
4. `{layout name="L" /}` 模式下，页面模板的整体内容替换 L 中的 `{__CONTENT__}`；**同一模板 MUST NOT 同时使用 `layout` 与 `extend`**（编译期报错）。
5. `{include file="p" /}`：内联展开 p 的 AST，数据上下文不变；深度 ≤ `MaxIncludeDepth`，循环引用即 `view.cycle`。
6. `{literal}...{/literal}` 内容原样保留。

展开完成后得到**一棵完整 AST**，再进入转译。

### 6.3 行号与列映射

承诺的错误定位（§11.2）依赖以下机制，实现时不得省略：

- 每个 AST 节点携带 `file`、`line`、`col`（源文件坐标）。
- 展开时维护 `lineMap []SourcePos`：`lineMap[产物行] = {文件, 源行}`。
- 转译逐行替换，**不增删行**；行内偏移记录在 `colDelta`。
- `html/template` 报错经 `template.ErrorContext`（含模板名与行号）回填：产物行 → `lineMap` → 源文件行列。
- 展开后行数可能增加（多文件拼接），`lineMap` 必须同步增长；不允许“按比例估算行号”。

### 6.4 转译规则

| 源语法 | 产物 | 说明 |
| --- | --- | --- |
| `{$x}` | `{{ __rgValue .x }}` | 空值安全，见 §6.5 |
| `{$a.b.c}` | `{{ __rgDig . "a" "b" "c" }}` | 多层安全取值，见 §6.5 |
| `{$x\|default="游客"}` | `{{ __rgDefault (__rgValue .x) "游客" }}` | 仅 nil/空串生效 |
| `{$t\|date="Y-m-d"}` | `{{ date .t "Y-m-d" }}` | PHP 格式串在编译期校验 |
| `{if condition="..."}` | `{{ if <expr> }}` | 表达式见 §6.6 |
| `{elseif condition="..." /}` | `{{ else if <expr> }}` | — |
| `{else /}` | `{{ else }}` | — |
| `{volist name="xs" id="v" key="k"}` | `{{ range $__i, $__v := .xs }}{{ $v := $__v }}{{ $k := __rgKey .xs $__i $__v }}` | key 语义见 §7.3 |
| `{foreach name="xs" item="v"}` | `{{ range $__i, $__v := .xs }}{{ $v := $__v }}` | — |
| `{empty name="xs"}` | `{{ if __rgEmpty .xs }}` | TP `empty()` 语义 |

内部函数统一前缀 `__rg`，**用户不可调用**：`WithViewFuncs`/`Config.Funcs` 中以 `__rg` 开头的名字直接拒绝（`view.func_invalid`）。

### 6.5 空值与多层取值语义

Go 的原生行为与“缺失变量输出空值”冲突，必须显式处理：

| 场景 | Go 默认（`html/template`） | 本设计 |
| --- | --- | --- |
| `map` 缺键（单段） | `missingkey=zero` 输出**空串**（`text/template` 才输出 `<no value>`） | `__rgValue` 归一并保持空串 |
| 中间层为 `nil`（`{$user.name}` 且 `user` 未设置） | **执行错误**：nil pointer evaluating | `__rgDig` 返回 `""` |
| struct 字段不存在 | 执行错误 | 保持错误（struct 是编译期已知类型，拼错应尽快暴露） |

补充说明（M1 实测）：`html/template` 在 `missingkey=zero` 下把缺失键渲染为**空串**，
单层输出已符合预期；真正需要语法层补齐的是**多层路径的中间层 `nil`**（执行报错）
与 `MissingKeyError` 的严格模式。因此：

- 单段取值走 `__rgValue`（`nil → ""`）快路径。
- 多段取值走 `__rgDig`（反射遍历，`nil/缺键 → ""`）。对 `map[string]any` 数据走类型断言快路径，非 map 才反射。
- 开发模式 `MissingKeyError`：`__rgValue`/`__rgDig` 遇到缺失直接返回 `*errs.Error`（`view.missing_key`），由 §11.3 的错误页呈现。
- `MissingKeyEmpty` 是**默认值**，对应“模板不因数据缺失而整页失败”。

### 6.6 受限表达式

条件属性值是一个受限表达式，编译为对内部比较/逻辑函数的调用，**不翻译成 Go 语法后交给 `text/template` 求值**（避免注入）。

| 类别 | 支持 | 类型规则 |
| --- | --- | --- |
| 比较 | `==` `!=` `>` `<` `>=` `<=` | 一侧为数字字面量：两侧数值化（`string` 可解析则转换，失败报 `view.expr_type`）；一侧为字符串字面量：两侧字符串化；否则按 TP 宽松比较 |
| 逻辑 | `&&` `\|\|` `!` | 两侧按真值表 |
| 括号 | `()` | 优先级：`!` > 比较 > `&&` > `\|\|` |
| 常量 | 字符串、数字、`true`/`false`/`nil` | — |
| 变量 | `$user.id` | 走 `__rgDig` |
| 函数 | 仅注册表中的无副作用函数 | 禁止任意动态调用 |

真值表（对齐 TP `empty()`）：`nil`、`""`、`0`、`"0"`、`false`、空切片/空 map 为假，其余为真。

### 6.7 编译产物

- 产物是内存中的 `*template.Template`，**不落盘**、不暴露给用户。
- 开发错误页展示**源模板**片段与源行列，不展示产物。
- 产物内容对排障有价值时，通过 `view:check --dump` 显式输出（§11.4），不默认打印。

---

## 七、ThinkPHP 5.1 高频语法（L1）

### 7.1 变量输出

```text
<h1>{$title}</h1>
<p>{$user.name}</p>
<p>{$user.profile.nickname}</p>
<p>{$list.0}</p>
<p>{$user.nickname|default="游客"}</p>
```

- 支持 map 键、struct 字段、切片索引；**不生成方法调用**（避免副作用）。
- 输出经 `html/template` 上下文转义（§10.1）。

### 7.2 条件标签

```text
{if condition="$user.id > 0"}
    <p>欢迎回来</p>
{elseif condition="$user.id == 0" /}
    <p>资料待完善</p>
{else /}
    <p>请登录</p>
{/if}
```

同时支持 `present` / `notpresent` / `empty` / `notempty` 作为独立标签（编译为 `__rgPresent`/`__rgEmpty`）。

### 7.3 循环标签

```text
{volist name="articles" id="item" key="key"}
    <article><h2>{$item.title}</h2><span>{$key}</span></article>
{/volist}

{foreach name="articles" item="item"}
    <p>{$item.title}</p>
{/foreach}
```

- `name` 支持点路径（`$data.list` 形态不提供，统一用 `.a.b` 无 `$` 属性写法，与 TP `name="list"`/`name="data.list"` 对齐）。
- `key` 语义：切片/数组为**从 1 开始的序号**，map 为**键本身**，由 `__rgKey` 统一实现。
- map 迭代顺序：**依赖标准库行为**——Go 模板对基本类型键的 map 已按键排序遍历，无需自行排序；非基本类型键（如 struct）顺序不确定，文档中 MUST 声明“需要稳定输出时改用有序切片”。
- 空集合：`range` 不输出内容，不报错；如需“无数据”分支用 `{empty}`。
- 嵌套循环、深度上限：嵌套仅受模板体量约束，无独立深度限制（无递归）。

### 7.4 include

```text
{include file="partials/header" /}
```

- 路径相对模板根目录，经 §8.2 的安全校验。
- 编译期内联展开，共享当前数据上下文。
- **V2.0/ADR-076**：支持 `var`/`value` 显式数据传递（仅字面量或 `$` 简单路径，作用域限于片段内）；其余未列明属性仍忽略。

### 7.5 layout

```text
布局： <body>{__CONTENT__}</body>
页面： {layout name="layout/base" /} <h1>首页</h1>
```

- 支持布局嵌套。
- 布局关闭：**固定为模板内 `{layout name="" /}`**；不提供 `Config.DisableLayout` 之类的全局开关（避免两处控制同一行为）。
- 首期**不提供**全局默认布局配置；布局由页面显式声明，等真实需求出现再加。
- 布局与 extend **互斥**（§6.2）。

### 7.6 extend / block

```text
父： <title>{block name="title"}RiseGo{/block}</title>
子： {extend name="layout/base" /}
     {block name="title"}首页{/block}
```

- 支持多级继承（深度 ≤ 8）、父默认内容、嵌套 block。
- 区块名重复：**同一模板内重复即编译错误**（`view.duplicate_block`），不静默后者覆盖。
- 循环继承：`view.cycle`。
- 未被子模板定义的 block 保留父默认内容；子模板定义的未知 block 名报 `view.unknown_block`（早暴露拼写错误）。

### 7.7 过滤器（P1）

首期清单：

| 过滤器 | 签名 | 说明 |
| --- | --- | --- |
| `default` | `default(v, d)` | 仅 `nil`/`""` 时取 d |
| `upper` / `lower` / `trim` | 字符串 | — |
| `length` | 切片/字符串/map 长度 | 其他类型返回 `view.filter_type` |
| `date` | `date(v, phpLayout)` | PHP 格式子集 `Y m d H i s`，编译期校验格式串 |
| `number_format` | `number_format(v, dec)` | 千分位，`dec` 默认 0 |
| `json` | `json(v)` | 输出经 HTML 转义（**不是** `template.JS`） |

`raw` 与 `html` 过滤器**不提供**，理由见 §10.3。

### 7.8 辅助标签（P2）

`switch` / `case` / `default` / `compare` / `range` 与 `in/notin/between/notbetween` 已按 V2.0/ADR-076 实现，语义见 `syntax.md`、`conditions.md`、`loops.md`、`include.md`。

`{load}` **不实现**：它同时可能表示“输出 URL”“插入资源标签”“登记依赖”三种语义，与 include 混淆，收益低于歧义成本。

### 7.9 XML TagLib

不兼容 TP 的 XML 标签库。后续如需要，提供 Go 风格扩展：

```text
（目标 API）
app.RegisterViewTag("permission", permissionTag)
```

自定义标签 MUST：参数类型明确、无副作用、不访问文件/网络/数据库、不修改全局状态、有单测与错误约定。

---

## 八、目录与命名

### 8.1 目录结构

```text
project/
├── app/
│   ├── controller/
│   ├── model/
│   └── service/
├── view/
│   ├── layout/
│   │   └── base.html
│   ├── index/
│   │   ├── index.html            # 首页：ctx.View("index/index")
│   │   └── detail.html
│   ├── admin/
│   │   └── index.html            # 后台：ctx.View("admin/index")
│   └── partials/
│       ├── header.html
│       └── footer.html
├── config/
└── main.go
```

Starter（`rise new --template web|admin`）即按此结构生成；框架侧同时兼容历史的平铺写法
（`view/home.html` + `ctx.View("home.html")`，§8.2）。

### 8.2 名称解析与注册键

```text
"home.html"      → 精确匹配注册键 home.html           （历史平铺写法）
"index/index"    → 补后缀 → index/index.html
"index/index.html" → 精确匹配
```

规则（MUST）：

1. 注册键 = **相对模板根目录的路径**（统一 `/` 分隔），不是文件基名。这直接修复 G1（`ParseGlob` 基名覆盖）。
2. 同时注册无后缀别名 `index/index`；别名冲突（如存在 `a.html` 与 `a` 两个键）→ 启动失败 `view.ambiguous_name`，**不静默覆盖**。
3. 模板名 MUST NOT 含绝对路径、`..`、盘符；解析结果必须仍在根目录内（`fs.ValidPath` + 逐段校验，对齐 S11 的静态资源处理思路）。
4. 文件名仅在 `[A-Za-z0-9._-]` 内（不含空格与路径分隔符），否则启动失败。
5. 后缀由 `Config.Suffix` 决定；调用方传了后缀则不再补。
6. Windows/Linux 分隔符统一：入参 `\` 归一化为 `/`。
7. 目录下非后缀文件忽略；符号链接默认不跟随（与 `r.Static` 的包含性检查一致）。

### 8.3 模板分组

首期不做模块化模板体系。后续如需 `view/admin/*`、`view/frontend/*`，使用子目录即可（注册键天然带前缀），不引入额外“分组查找优先级”，避免同名模板随机命中。

---

## 九、缓存与热重载

### 9.1 首期最小实现

```mermaid
flowchart LR
    A["启动：Loader 扫描全部模板<br/>编译成一个不可变集合"] --> B["atomic.Pointer[viewSet]"]
    B --> C["请求：Load() → Execute<br/>无锁、无 Stat"]
    D["DevReload=true：请求前校验依赖 mtime"] --> E{"变化？"}
    E -->|是| F["重建新集合<br/>成功后 atomic Store"]
    E -->|否| C
    F --> C
```

- **生产**：启动编译一次，`atomic.Pointer` 发布；请求路径零锁、零 `Stat`、零 Hash。
- **开发**：`DevReload=true` 时校验入口模板及其依赖（include/extend/layout 集合）的 mtime；变化则重建，**重建成功才替换**（编译失败保留旧集合，旧集合继续服务）。
- `*template.Template` 本身并发 `Execute` 安全，无需额外加锁。
- 依赖集合在编译期已知（展开时记录），不需要运行期推断。

### 9.2 并发安全要求

- 多个请求并发执行同一已编译模板（标准库保证）。
- 模板函数注册表在启动后**只读**；`New()` 之后再调用 `WithViewFuncs` **直接 panic**（与路由注册期冲突 panic 的处理方式一致，见 `docs/03 §7.2`），不静默忽略。
- 缓存替换不得影响正在执行的渲染（旧引用由请求持有）。
- 渲染期间 MUST NOT 修改共享模板对象或 `Globals`。
- 数据合并产生新 map（§5.3），不同请求之间无共享可变状态。

### 9.3 v2 规划（明确不在首期）

| 项目 | 说明 | 触发条件 |
| --- | --- | --- |
| 编译产物落盘 | 进程重启免解析 | 启动编译耗时实测超过预算（接 §14.4） |
| 依赖图持久化 | 跨进程失效判断 | 同上 |
| 快照版本链（V1/V2 并行） | 灰度期多版本共存 | 出现真实灰度需求 |
| `view:clear` 命令 | 清理落盘缓存 | 仅在落盘缓存落地后 |

V1.0 的 `Dependency` 结构、Snapshot V1/V2 生命周期图属于本阶段，**首期不实现**，避免为未验证需求付出复杂度。

---

## 十、安全设计

### 10.1 自动转义（维持 S02）

- HTML 渲染 MUST 使用 `html/template`，MUST NOT 使用 `text/template`。
- 上下文覆盖：HTML 文本、属性、URL、JS、CSS。
- MUST NOT 用 `html.EscapeString()` 代替上下文感知转义。
- 维持 `security-checklist.md:6` 的结论：**不提供通用 `template.HTML` 直通**；V2.0 起仅 `paginate.Links` 经应用层显式注册的受信 `pagination` 函数返回受控 `template.HTML`。

### 10.2 边界表

| 风险 | 防护 |
| --- | --- |
| XSS | `html/template` 自动转义；无 `HTMLEscapeString` 替代 |
| 路径穿越 | 注册键为相对路径 + `fs.ValidPath` + 逐段校验 + 符号链接不跟随 |
| 任意代码执行 | 无 `{php}`、无动态函数调用、无表达式求值器 |
| 任意函数调用 | 仅注册表内函数；`__rg` 前缀保留 |
| 无限递归 | `MaxExtendDepth`/`MaxIncludeDepth` + 循环检测 |
| 超大模板 | `MaxTemplateSize` + 渲染缓冲上限（沿用既有响应机制） |
| 恶意表达式 | 受限表达式编译（§6.6），不交给 Go 求值 |
| 并发竞争 | 不可变集合 + `atomic.Pointer` |
| 缓存污染 | 编译失败不替换旧集合 |
| 错误泄漏（S17） | 生产只回 `code/message`，路径/行列/片段进日志 |

### 10.3 `raw` 与安全 HTML 的决策

**首期不提供 `raw` 过滤器，不导出 `SafeHTML` 类型。**

理由：S02 以“无通用 `template.HTML` 直通”为验收结论；引入 `raw` 等于打开转义旁路，且模板层无法判断内容是否可信。分页输出由受控 `paginate.Links` 生成；业务如确有富文本需求，仍应在数据层清洗后按既有安全边界评审，不新增 `raw` 过滤器。

若未来确需框架级支持，必须：新增 ADR → 改写 S02 结论与用例 → 提供显式 API（如 `view.TrustedHTML`）并禁止字符串到 `SafeHTML` 的通用转换。

### 10.4 模板函数约束

模板函数 MUST NOT：读写任意文件、执行命令、访问网络、修改数据库、修改全局状态。函数应只做格式化/转换/展示辅助。注册表校验（§11.1 `view.func_invalid`）：

- 名称合法（`^[A-Za-z_][A-Za-z0-9_]*$`，且不以 `__rg` 开头）。
- 重复注册拒绝（不静默覆盖）。
- 签名校验：参数/返回值为模板可处理类型（基础类型、`any`、`error` 的有限组合）；`func() (T, error)` 允许，错误按 §11.1 映射。

---

## 十一、错误与开发体验

### 11.1 错误模型（对齐 ADR-001）

模板错误一律 `*errs.Error`（`AGENTS.md:9`），不新建 `TemplateError` 类型。

**关键约束：定位信息 MUST NOT 放进 `Meta`。** `DefaultEncoder.EncodeError`（`response.go:63-69`）会把 `Meta` 原样序列化为响应包络的 `data`，一旦把路径/行列/源片段放入 `Meta`，生产响应就会泄漏服务器路径，直接违反 S17。`Meta` 在模板错误中保持为空。

定位信息经 `WithCause` 携带（`cause` 仅日志可见，见 `errs/errs.go:17`、`docs/06`）：

```text
// 形态示意（内部实现，非公开 API）
type posError struct { file string; line, col int; snippet string; err error }
func (p *posError) Error() string   // 供日志与开发错误页

return errs.NewError("view.parse_failed", "模板语法错误").WithCause(&posError{...})
```

码表：

| 码 | 默认状态 | 触发 |
| --- | --- | --- |
| `view.not_found` | 500 | 模板不存在（开发配置错误，不作为 404） |
| `view.config_invalid` | 500 | 配置非法/互斥选项并存 |
| `view.parse_failed` | 500 | 词法/语法/转译失败 |
| `view.render_failed` | 500 | `Execute` 失败 |
| `view.missing_key` | 500 | `MissingKeyError` 模式下的缺变量 |
| `view.cycle` | 500 | include/extend 循环 |
| `view.depth_exceeded` | 500 | 超出 include/继承深度 |
| `view.too_large` | 500 | 超出 `MaxTemplateSize` |
| `view.unknown_block` / `view.duplicate_block` | 500 | 区块名问题 |
| `view.ambiguous_name` | 500 | 注册键冲突 |
| `view.func_invalid` | 500 | 函数注册校验失败 |
| `view.expr_type` / `view.filter_type` | 500 | 类型不匹配 |

说明：全部为服务端错误，因为模板问题属构建/部署缺陷，不向终端用户暴露细节；状态码统一 500 并走既有错误处理链（`DefaultErrorHandler`）。

### 11.2 错误信息格式

```text
Template Parse Error

File:   view/index/index.html
Line:   18
Column: 12

Error:  unexpected closing tag "volist" (found "{/foreach}")

Template:
    16 | {volist name="articles" id="item"}
    17 |     {$item.title}
    18 | {/foreach}
```

要求：`File/Line/Column` 来自 §6.3 的映射；`Template` 片段取错误行前后各 2 行；多文件叠加（继承链）时额外给出 `Included from:` 链。

### 11.3 开发 / 生产分流

| 环境 | 呈现 |
| --- | --- |
| 开发 | 完整错误页：文件、行列、原因、源片段、include/extend 调用链、依赖文件列表 |
| 生产 | 统一错误页 + 日志（`view.*` + `file`/`line`/`column` 进日志，不进响应） |

实现方式（不新增错误输出通道）：

- **生产**：沿用 `DefaultErrorHandler`（`methods.go:110`）。模板错误的 `Meta` 为空、`cause` 不进响应，因此响应只含 `code`/`message`。
- **开发**：提供根包 `risego.DevErrorHandler{}`（实现既有 `ErrorHandler` 接口，`response.go:72`），由应用在开发配置下 `risego.WithErrorHandler(risego.DevErrorHandler{})` 装配；它经 `view.Location(err)` 取出定位并渲染转义后的 HTML 错误页。（ADR-023：`view` 不允许依赖根包，原 `view.DevErrorHandler` 归属修订为根包。）
- 二者都经 `middleware.Recover` 与既有错误写出链路，MUST NOT 在 `Context.View` 内部直接写错误页。

### 11.4 CLI（`cli` 包，非 `cmd/rise`）

命令归入**应用二进制内置子命令**，与 `route:list`（`cli/cli.go:99`）、`config:check`（`:118`）一致：

| 命令 | 功能 | 说明 |
| --- | --- | --- |
| `view:check` | 编译全部模板 + 校验依赖与命名冲突 | 上线前门禁，退出码非 0 即失败 |
| `view:list` | 输出模板注册键与依赖关系 | 支持 `--tree` |
| `view:check --dump` | 输出编译产物（排障） | 显式开启 |

不提供 `view:clear`（无落盘缓存）；不提供 `view:compile`（启动即编译）。V1.0 中的 `risego view:*` 命名与二进制前缀均为笔误，本章为准。

---

## 十二、源码目录

### 12.1 新增 `view/` 包

```text
risego/
├── app.go context.go response.go stream.go
├── view/
│   ├── doc.go           # ✔ M1 包边界与依赖约束
│   ├── config.go        # ✔ M1 Config/默认值/校验（含函数名校验）
│   ├── errors.go        # ✔ M1 码表与构造器（定位走 cause，不进 Meta）
│   ├── loader.go        # ✔ M1 fs.FS 扫描、大小限制、mtime 快照
│   ├── resolver.go      # ✔ M1 名称校验、双模注册、别名冲突
│   ├── manager.go       # ✔ M1 编译、Render、DevReload、Renderer 接口
│   ├── data.go          # ✔ M4 data/Globals 合并
│   ├── info.go          # ✔ M4 模板元数据/Check/Compiled
│   ├── diagnostics.go   # ✔ M4 ErrorLocation/Location
│   ├── filters.go       # M4 内置过滤器（实现并入 runtime.go）
│   ├── runtime.go       # M2 __rgValue/__rgDig/__rgKey/__rgEmpty/__rgDefault
│   ├── dev.go           # M4 开发错误页（按 ADR-023 落在根包 dev_error.go）
│   ├── parser/          # M2 lexer/parser/AST/表达式
│   └── compiler/        # M3 extend/block/layout/include 展开 + lineMap
```

- `view` 包 **不依赖根包**；根包通过 `view.Renderer` 接口调用，符合分层规则（`AGENTS.md:8`）。
- 不建 `view/engines/html/` 子目录：首期只有一个引擎，多引擎抽象是过度设计（§17）。
- 实现落位说明（M2）：`parser/`、`compiler/` 与共享错误 `tmplerr/` 放在 `view/internal/` 下，
  避免 AST/编译器符号进入冻结的 `api-surface.json`（ADR-015）；属内部结构，不影响公开 API。

### 12.2 接口

```text
// view 包对外接口（根包只依赖这一层）
// data 为 any：View(name, data any) 的 struct 数据必须原样透传，不能收窄成 map。
type Renderer interface {
    Render(w io.Writer, name string, data any) error
}
```

`Parse(name string, source []byte) error` 这类“外部喂源码”的接口**不对外**：模板只能从 `Config` 指定的 FS/目录加载，避免绕过命名与安全检查。

### 12.3 与脚手架模板隔离

| 模板类型 | 用途 | 引擎 |
| --- | --- | --- |
| 页面模板 | Web HTML | `html/template` + RiseGo 语法（本专项） |
| 脚手架模板 | 生成项目文件 | 现有 `internal/templates` + `internal/scaffold`（`text/template`） |
| 邮件/文本模板 | 后续 | 独立扩展 |

`internal/templates`（`templates.go:7`）继续只服务 CLI，不改造为页面模板系统。

---

## 十三、阶段与优先级

### 13.1 阶段

| 阶段 | 优先级 | 目标 | 交付 | 状态 |
| --- | --- | --- | --- | --- |
| 一 基础渲染 | P0 | loader/名称解析/配置/启动编译/错误码 | `WithViewConfig`、`WithViewFuncs`、`view.Manager`、`view.*` 码表、`DevReload` | **已交付（M1）** |
| 二 语法与结构 | P0 | 可写真实业务页 | Lexer/Parser/AST、变量输出、条件、循环、include | **已交付（M2）** |
| 三 布局继承与定位 | P0 | 页面复用与排障 | layout/extend/block、`lineMap`、include/继承深度限制 | **已交付（M3）** |
| 四 体验与生产化 | P1 | 稳定性与易用性 | 过滤器、`Globals`、`DevErrorHandler`、`view:check`/`view:list`、基准与 fuzz | **已交付（M4）** |

### 13.2 依赖关系

```mermaid
flowchart TD
    A["ADR-022 批准 + API 定稿"] --> B["loader/resolver + 名称解析"]
    B --> C["WithViewConfig + 启动编译"]
    C --> D["lineMap + errs 错误映射"]
    D --> E["Lexer / Parser / AST"]
    E --> F["变量输出 + __rgValue/__rgDig"]
    F --> G["条件 + 受限表达式"]
    G --> H["循环"]
    H --> I["include"]
    I --> J["layout + extend/block 展开"]
    J --> K["过滤器 + WithViewFuncs"]
    K --> L["DevReload 原子替换"]
    L --> M["golden / fuzz / 基准 / 安全用例"]
    M --> N["文档 + api-surface + skillcheck + 发布"]
```

### 13.3 工作量量级（仅供参考，不用于承诺排期）

| 模块 | 量级（LOC） | 复杂度 |
| --- | --- | --- |
| loader/resolver/manager | 400–600 | 中（路径安全、别名冲突） |
| lexer/parser/ast | 900–1300 | 高 |
| 受限表达式 | 300–500 | 高（类型语义） |
| 展开 + lineMap | 400–600 | 高（继承切片与行号） |
| 转译器 | 500–700 | 中高 |
| 运行时函数与过滤器 | 250–400 | 中 |
| 错误与 CLI | 200–300 | 低 |
| 测试（含 golden/fuzz） | 1500+ | 中 |

**结论：这是 3–5 人周量级的专项（单人），不建议与其它功能混在同一版本。**

---

## 十四、测试与验收

### 14.1 功能测试（含 golden）

| 类别 | 验收 |
| --- | --- |
| 变量输出 | 单段/多段/索引；缺失变量为空串；`MissingKeyError` 下报错 |
| golden 对比 | 每组用例 = 源模板 + 数据 + 期望 HTML，存 `view/testdata/golden/`；转译回归靠此拦截 |
| 条件 | `if/elseif/else`、`present/empty`、类型矩阵各分支 |
| 循环 | 切片/map/嵌套；`key` 语义（1 起序号 vs 键） |
| include | 内联展开、共享上下文、深度上限、循环检测 |
| layout | 内容替换、嵌套、与 extend 互斥 |
| extend/block | 多级继承、覆盖、默认内容、重复/未知区块报错 |
| 命名 | 精确匹配、无后缀映射、子目录、别名冲突 fail fast |
| 错误定位 | 断言 `Meta` 中 file/line/column 与源文件一致 |

golden 用例 MUST 覆盖“同一模板在两个不同上下文出现”（例如 `href` 与文本节点同时使用），用于验证 §6.1 的展开策略。

### 14.2 安全测试

1. HTML 文本 / 属性 / URL / JS / CSS 上下文 XSS。
2. 路径穿越（`../`、绝对路径、Windows 分隔符、符号链接）。
3. include/extend 循环。
4. 超大模板、过深嵌套。
5. 恶意表达式（尝试注入 Go 语法、函数名动态调用）。
6. 确认 `raw`/`template.HTML` 无直通路径（S02 回归用例）。
7. **fuzz**：`FuzzLexer`、`FuzzParser`、`FuzzExpr`——自研词法与表达式解析器是攻击面，必须常驻 fuzz 用例（V1.0 缺失）。

### 14.3 并发测试

```bash
go test ./... -race -count=1
go test ./view/... -race -run TestConcurrent -count=10
```

覆盖：同模板并发、不同模板并发、`DevReload` 重建期间的并发渲染、请求间数据不串（`View` 传入 map 不被修改）。

### 14.4 性能测试（接既有基线）

- 基准写入 `view/bench_test.go`，结果并入 `docs/perf-baseline.txt` 与 `docs/performance.md`，遵循既有预算与棘轮机制（`docs/05 §4`）。
- 比较项：启动编译耗时、缓存命中渲染、单/多层 include、多级继承、高并发。
- 不预设未经测量的目标数字；先基线后优化。
- 重点关注 `__rgDig`（反射）开销：要求 map 快路径命中率可观测，必要时提供 `--tags` 级优化评估。

### 14.5 门禁

| 门禁 | 要求 |
| --- | --- |
| `go test ./... -race` | 全绿 |
| `internal/apisurface` | 再生成无 diff；`-diff` 无移除 |
| `internal/doctest` | 本文并入 `docs/` 后，示例代码块必须可编译 |
| `internal/skillcheck` | `.agents/skills` 中对 `ctx.View` 的引用与新 API 一致 |
| 覆盖率棘轮 | 新包纳入既有机制 |

### 14.6 发布验收

- P0 功能全绿；golden 用例全绿。
- 所有输出经上下文自动转义；S02 回归通过。
- 继承/布局/include 无循环，深度与体量上限生效。
- 模板数据不跨请求污染（`-race` 零告警）。
- `view:check` 在 Starter 的 `web`、`admin` 两种模板上均通过（`api` 模板无页面模板，跳过）。
- 文档、示例、AI 规则齐全；示例可直接运行。
- 生产错误响应不含路径、行列、堆栈、源片段。

---

## 十五、文档与 AI 规范

### 15.1 新增文档

```text
docs/template/
├── README.md              # 索引（已建）
├── design.md              # 本设计文档（已建）
├── architecture.md        # 分层、编译流水线、边界
├── configuration.md       # Config 全字段与默认值
├── api.md                 # View / WithViewConfig / WithViewFuncs
├── syntax.md              # 两层语法与词法边界（含 literal）
├── variables.md           # 空值、多段、类型语义
├── conditions.md
├── loops.md
├── include.md
├── layout.md
├── inheritance.md         # 展开算法与错误定位
├── functions.md
├── filters.md
├── security.md            # S02 与 raw 决策
├── errors.md              # 码表与排查手册
├── migration-thinkphp51.md
├── ai-rules.md
└── examples.md
```

除 `README.md` 与 `design.md` 外，其余文档随 v1.6.0 各阶段落地时补齐（顺序见 §19）。

### 15.2 文档影响面（必须同步更新）

| 文件 | 改动 |
| --- | --- |
| `docs/02-总体架构设计规范.md` §9 | 删除/更新 `:189` 的 `view/` 偏差记录；仓库结构中 `view/` 标注为已建 |
| `docs/03-API设计规范.md` §5.1 | `View` 行补充名称解析与错误码指向（签名不变） |
| `docs/03-API设计规范.md` §12 | 签名状态总表新增 `WithViewConfig`/`WithViewFuncs`/`view.Config` |
| `docs/03-API设计规范.md` §4.2 | 明示“不提供 `ctx.Assign`”及其理由（避免被当成遗漏） |
| `docs/05-实施与质量验收规范.md` §8 | 引用 ADR-022；记录两条行为收紧 |
| `docs/06-错误模型与错误码规范.md` | 附录新增 `view.*` 码；说明定位信息不得进 `Meta`（会被序列化进响应） |
| `docs/security-checklist.md` S02 | 保持结论；用例指向新增回归测试 |
| `api-surface.json` | 再生成（`go run ./internal/apisurface . api-surface.json`） |
| `llms.txt` / `docs/en/` | 新增 `view` 能力条目与 `View` 语义 |
| `.agents/skills/risego-controller/SKILL.md` | 控制器示例改为 `ctx.View("index/index", ...)` 并说明双模命名 |
| `internal/templates/starter-*` | **已改**：页面模板改为子目录（`view/index/index.html`、`view/admin/index.html`），bootstrap 递归注册相对路径名称 |
| `CHANGELOG.md` | v1.6.0 段：新增能力 + 两条行为收紧 |
| `docs/index.md` / `mkdocs.yml` | 导航新增 `template/` 分组（否则 `mkdocs build --strict` 报页面未入 nav） |

### 15.3 AI 规则要点（`docs/template/ai-rules.md`）

1. 页面模板统一放 `view/`，后缀 `.html`。
2. Controller 统一 `ctx.View(name, data)`；不使用不存在的 `Assign`/`Fetch`/`Display`。
3. 数据显式传递；站点常量用 `Config.Globals`，不在模板中查库。
4. 默认 RiseGo 语法；需要原生能力时用 `{{ }}`，不混写自定义语法。
5. 用户数据依赖自动转义；不存在 `raw`，不要尝试绕过。
6. 模板不写业务逻辑；复杂计算放 Service。
7. 新增标签/函数必须同步：白名单、文档、单测、`api-surface.json`。

### 15.4 示例与 doctest 约束

- 示例目录：`examples/template/`（`main.go` + `app/controller/home.go` + `view/...`），MUST 可 `go run`。
- 本文已位于 `docs/` 内，CI 以 `go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills` 校验：
  - 只有含 `package ` 声明的 `go` 围栏会被提取编译；
  - `-strict` 下**存在无 `package` 的 `go` 围栏即失败**，因此本文与 `docs/template/*` 的**目标 API 统一用 text 围栏**（`docs/05 §5:90`）；
  - 禁止写“看起来能编译但实际不存在”的 `go` 代码块；API 落地后再改为 `go` 围栏并保证可编译。

---

## 十六、兼容性分级

| 级别 | 定义 | 目标 |
| --- | --- | --- |
| L1 高频兼容 | 变量输出、条件、循环、include、layout、extend/block | 必须（v1.6.0） |
| L2 扩展兼容 | 辅助标签、过滤器、模板函数、自定义标签 | 逐步（v1.6.x / v1.7） |
| L3 历史兼容 | `{php}`、完整 XML TagLib、任意表达式求值 | 不承诺 |

不兼容项（明确）：模板内 PHP/Go 代码执行、任意函数动态调用、任意文件读取、隐式数据库查询、`{load}`。

### 16.1 对照测试集

```text
view/compat/thinkphp51/
├── variable_test.go condition_test.go loop_test.go
├── include_test.go layout_test.go extend_test.go
└── filter_test.go error_test.go
```

每个用例包含：TP 原始语法、RiseGo 写法、期望输出、兼容说明、不支持项说明。

---

## 十七、风险

| 风险 | 影响 | 应对 |
| --- | --- | --- |
| 解析器膨胀成编程语言 | 周期失控 | 语法白名单 + 表达式受限 + L1/L2 分级 |
| 继承实现与标准库组合语义不匹配 | 命名冲突、错误坐标失真 | Parse 前文本级展开（§6.1）+ `lineMap` + golden 覆盖跨上下文用例 |
| 行号映射失真 | 错误定位失效 | 逐行替换 + `lineMap` 断言测试（§6.3） |
| `__rgDig` 反射开销 | 渲染变慢 | map 快路径 + benchmark 入基线 |
| 空值语义与 Go 原生不一致 | 使用困惑 | 文档明示三张表（§6.5）+ 默认宽松/开发严格 |
| 命名双模带来歧义 | 查找不确定 | 精确优先 + 别名冲突 fail fast（§8.2） |
| 与 Starter 现有用法漂移 | 生成项目报错 | 双模命名 + `view:check` 在三种 Starter 上回归 |
| 错误码与 errs 体系割裂 | 可观测性差 | 统一 `*errs.Error` + 码表（§11.1） |
| 缓存设计过度 | 首期延期 | 首期最小实现，落盘/快照列 v2（§9.3） |

### 特别关注的三点

1. **不要把这套解析器做成完整的编程语言。** 条件和循环够用即可，复杂计算留在 Go。
2. **不要为兼容牺牲 Go 的安全模型。** 继承的可预测性优先于语法相似度。
3. **不要为未来需求提前抽象。** 单引擎、无落盘缓存、无多引擎接口——等真实需求出现再扩展。

---

## 十八、最终决策表

| 决策项 | 决策 |
| --- | --- |
| 渲染引擎 | Go `html/template`（唯一） |
| 语法 | RiseGo 简化语法 + `{{ }}` 原生透传 |
| 渲染入口 | `ctx.View(name string, data any) error`（**签名不变**） |
| 名称解析 | 注册键精确优先，其次无后缀映射（双模） |
| 装配 | `WithViewConfig(view.Config)`；`WithTemplates` 已 Deprecated（v2.x 内保留兼容逃生口，后续 major 评审清退计划），二者互斥 |
| 目录 | `view/`，支持子目录 |
| 后缀 | `.html` |
| 变量传递 | `View(name, data)` + `Config.Globals`；**无 `ctx.Assign`** |
| 空值 | 默认输出空串；开发可切严格模式 |
| 转义 | 默认自动转义；**无 `raw`/`SafeHTML`** |
| 继承 | Parse 前文本级展开（AST 驱动，非正则替换） |
| 错误 | `*errs.Error` + `view.*` 码表 + 定位信息走 cause（不进 `Meta`） |
| 缓存 | 启动编译 + `atomic.Pointer`；落盘/快照列 v2 |
| 热重载 | `DevReload`（开发专用） |
| CLI | `cli` 包内 `view:check` / `view:list` |
| 包结构 | 新建 `view/`，撤销 `docs/02:189` 偏差记录 |
| 脚手架模板 | 与页面模板完全隔离 |
| 版本 | v1.6.0（ADR-022 已采纳；M1 已落地） |

### 最终判断

**ThinkPHP 5.1 的易用性 + Go `html/template` 的安全性 + 可定位的编译展开 + 最小并发模型。**

这套设计保住老 TP 开发者的迁移手感，也不让 RiseGo 失去类型、安全与工程化优势；同时把“会拖垮专项”的复杂度（落盘缓存、多引擎、完整 TagLib）明确排除在首期之外。

---

## 十九、实施顺序

**进度（v1.6.0 已交付）**：步骤 0–15 已完成（M1：步骤 0–3 与 `WithViewFuncs`/`DevReload`；M2：词法/语法、变量、条件、循环、include 与默认过滤器；M3：layout/extend/block、`lineMap` 与深度限制；M4：过滤器全集、`Globals`、根包 `DevErrorHandler`+`view.Location`、`view:check`/`view:list`、bench 与文档；步骤 15：版本/CHANGELOG/发布清单/覆盖率发布准备已完成）。

> M4 实现说明：过滤器实现并入 `view/runtime.go`（另新增 `view/data.go`、`view/info.go`、`view/diagnostics.go`）；`DevErrorHandler` 归属、Globals struct 合并与 CLI 访问面见 ADR-023。

| # | 步骤 | 产出 | 前置 |
| --- | --- | --- | --- |
| 0 | 基线核查 | ✅ 已完成（§2） | — |
| 1 | ADR-022 批准 | API 契约、行为收紧说明、码表 | §3 |
| 2 | loader/resolver + 名称解析 | `view.Loader`/`Resolver`、冲突 fail fast | ADR-022 |
| 3 | `WithViewConfig` + 启动编译 | 不可变集合 + `atomic.Pointer` | 步骤 2 |
| 4 | 错误映射 + `lineMap` 骨架 | `errs` 码表、定位测试 | 步骤 3 |
| 5 | Lexer/Parser/AST | 语法骨架、fuzz 起步 | 步骤 4 |
| 6 | 变量输出 + 空值语义 | `__rgValue`/`__rgDig` | 步骤 5 |
| 7 | 条件 + 受限表达式 | 类型矩阵测试 | 步骤 6 |
| 8 | 循环 | `key` 语义测试 | 步骤 7 |
| 9 | include | 深度/循环检测 | 步骤 8 |
| 10 | layout + extend/block 展开 | golden 跨上下文用例 | 步骤 9 |
| 11 | 过滤器 + `WithViewFuncs` | 注册校验 | 步骤 10 |
| 12 | `DevReload` | 原子替换 + 并发测试 | 步骤 3、10 |
| 13 | `view:check`/`view:list` | CI 门禁接入 | 步骤 10 |
| 14 | 文档 + 影响面同步 | `docs/template/`、01–06 更新、`api-surface` | 步骤 11 |
| 15 | 发布验收 | §14.6 全绿 | 全部 |

**建议：步骤 1–4 必须一次做扎实再进语法层。** 名称解析与错误定位是后续所有工作的地基，返工成本最高。
