# 模板系统（`view`）

RiseGo 页面模板：**Go `html/template` 负责转义与执行，RiseGo 负责加载、名称解析与受限的 ThinkPHP 风格语法编译。**

- 状态：**M1–M4 已交付**（v1.6.0）并完成 **V2.0 L2 子集与分页 HTML**（ADR-076/RG20-029：`switch/case/default`、`compare`、`range/in/notin/between/notbetween`、`volist offset/length/mod/empty`、`include var/value`、`paginate.PageInfo/Links` 与 Starter `pagination` 模板函数）
- 目标版本：**v1.6.0**（minor，无导出符号移除）
- 渲染入口：`ctx.View(name string, data any) error`（**签名不变**）

## 文档

| 文档 | 内容 | 状态 |
| --- | --- | --- |
| [design.md](design.md) | 专项设计（现状基线、API 契约、编译方案、语法、安全、测试与实施顺序） | 已建 |
| [ADR-022](../adr/ADR-022-模板系统能力增强与API契约.md) | 决策记录：API 契约、包结构、不引入项、兼容性 | 已采纳（M1–M4 落地） |
| [ADR-023](../adr/ADR-023-M4模板API边界与诊断扩展.md) | M4 边界：DevErrorHandler 归属、Globals 合并、CLI 与过滤器 | 已采纳（M4 落地） |
| [ADR-076](../adr/ADR-076-V2.0设计冻结-模板L2子集与分页输出.md) | V2.0 L2 子集、分页 HTML 输出与常量语义处置 | 已采纳（RG20-029 已落地） |
| [syntax.md](syntax.md) | 两层语法与词法边界（含 `{literal}`） | 已建（M2） |
| [variables.md](variables.md) | 变量、空值、多段路径与默认值 | 已建（M2） |
| [conditions.md](conditions.md) | 条件标签与受限表达式 | 已建（M2） |
| [loops.md](loops.md) | 循环标签与 `key` 语义 | 已建（M2） |
| [include.md](include.md) | 包含片段、深度与循环检测 | 已建（M2） |
| [layout.md](layout.md) | 布局语法、嵌套与关闭 | 已建（M3） |
| [inheritance.md](inheritance.md) | extend/block 继承与展开算法 | 已建（M3） |
| [errors.md](errors.md) | `view.*` 码表与排查手册 | 已建（M2/M3/M4） |
| [architecture.md](architecture.md) | 分层、编译流水线、错误模型 | 已建（M4） |
| [configuration.md](configuration.md) | `view.Config` 全字段与默认值、Globals 合并规则 | 已建（M4） |
| [api.md](api.md) | 渲染/装配/诊断 API 与内置子命令 | 已建（M4） |
| [functions.md](functions.md) | 模板函数注册与约束 | 已建（M4） |
| [filters.md](filters.md) | 内置过滤器全集、类型规则与不提供项 | 已建（M4） |
| [migration-thinkphp51.md](migration-thinkphp51.md) | ThinkPHP 5.1 迁移对照 | 已建（M4） |
| [ai-rules.md](ai-rules.md) | AI 代理模板使用规则 | 已建（M4） |
| [examples.md](examples.md) | `examples/template/` 可运行示例说明 | 已建（M4） |
| [i18n.md](i18n.md) | `view/i18n` 最小翻译函数适配（ADR-052） | 已建（v1.7.19） |
| [components.md](components.md) | 组件模式：include + extend/block 最小边界（ADR-052） | 已建（v1.7.19） |

## 当前可用的能力（v1.6.0 M1–M4 + V2.0 L2/分页）

| 能力 | 用法 |
| --- | --- |
| 页面渲染 | `ctx.View("index/index", map[string]any{...})` / `ctx.View("index/index.html", ...)` |
| 模板系统装配 | `risego.WithViewConfig(view.Config{Directory: "view"})` |
| 模板函数 | `risego.WithViewFuncs(template.FuncMap{...})`（与 `Config.Funcs` 合并，重名报错） |
| 手工装配（已 Deprecated，v2.x 内保留兼容） | `risego.WithTemplates(tpl)`；与 `WithViewConfig` 互斥；新代码用 `WithViewConfig` |
| 开发期热重载 | `view.Config{DevReload: true}`（生产 MUST 关闭） |
| 变量输出 | `{$title}` / `{$user.name}` / `{$list.0}` / `{$name\|default="游客"}` |
| 条件 | `{if condition="..."}` / `{elseif ... /}` / `{else /}`、`{present}`/`{notpresent}`/`{empty}`/`{notempty}`、L2 `{switch}`/`{case}`/`{default}`/`{compare}`/`{range}`/`{in}`/`{notin}`/`{between}`/`{notbetween}` |
| 循环 | `{volist name="xs" id="item" key="k"}`（L2 支持 `offset/length/mod/empty`）/ `{foreach name="xs" item="item"}` |
| 片段包含 | `{include file="partials/header" /}`（支持 `var`/`value` 显式数据传递，作用域限于片段内） |
| 布局 | `{layout name="layout/base" /}` + `{__CONTENT__}`（支持嵌套；`{layout name="" /}` 关闭） |
| 继承 | `{extend name="layout/base" /}` + `{block name="title"}...{/block}`（多级继承、默认内容、嵌套 block） |
| 过滤器 | `default` / `upper` / `lower` / `trim` / `length` / `date` / `number_format` / `json`（无 `raw`/`html`） |
| 全局数据 | `view.Config{Globals: map[string]any{...}}`（显式数据优先；合并产生新 map） |
| 开发错误页 | `risego.WithErrorHandler(risego.DevErrorHandler{})`（仅开发；生产 MUST 默认处理器） |
| CLI 诊断 | `view:check [--dump]`、`view:list [--tree]`（应用二进制内置子命令） |
| 自动转义 | 默认开启；无 `raw`/`html` 过滤器或通用 `template.HTML` 直通（S02）；仅应用层显式注册的受信函数（如 `paginate.Links` 经 `pagination`）可返回 `template.HTML` |
| 分页 HTML | `paginate.Result[T].PageInfo(baseURL)` + `paginate.Links(PageInfo, opts...)`（受控 `<ul class="pagination">`，默认页码窗口 ±2、首尾页/省略号、`WithWindow` 可调，参数转义/越界钳制，`BaseURL` 仅本地路径/查询、不可信值回退 `?page=N`，ADR-094）；Web/Admin Starter 已注册 `pagination` 模板函数 |
| 深度限制 | `Config.MaxIncludeDepth`（默认 32）、`Config.MaxExtendDepth`（默认 8） |

```text
app := risego.New(
    risego.WithViewConfig(view.Config{
        Directory:       "view", // 默认值，可省略
        DevReload:       true,             // 仅开发环境
        MissingKey:      view.MissingKeyEmpty,
        MaxIncludeDepth: 32,
        MaxExtendDepth:  8,
        Globals:         map[string]any{"site_name": "RiseGo"},
    }),
)
```

配置或模板编译失败在 `risego.New` 期 panic（启动即失败），panic 文案带文件定位。
模板错误统一为 `*errs.Error`（码 `view.*`，见 [errors.md](errors.md)），并按 D09 缓冲写出；
渲染失败不会写出半截页面；文件/行列/片段只进 cause，不进响应 `Meta`（S17）。

## 目录约定

```text
view/
├── layout/base.html          # 布局
├── partials/header.html      # 片段
├── index/index.html          # 首页（ctx.View("index/index")）
└── admin/index.html          # 后台（ctx.View("admin/index")）
```

- 模板名 = 相对模板根目录的路径（不含后缀），也接受带后缀的精确写法。
- 模板文件 MUST 位于 `view/` 内，不允许绝对路径或 `..`。
- 后缀默认 `.html`，由配置决定。

## 语法速览

```html
{layout name="layout/base" /}
<h1>{$title}</h1>
{if condition="$user.id > 0"}
  <p>欢迎回来，{$user.name|default="游客"}</p>
{else /}
  <p>请登录</p>
{/if}
{volist name="articles" id="item" key="k"}
  <a href="/article/{$item.id}">{$k}. {$item.title}</a>
{/volist}
{include file="partials/footer" /}
```

Go 原生 `{{ ... }}` 动作原样透传，可与 RiseGo 语法混用；CSS/JS 中的普通大括号按文本保留。
`{php}`、动态函数名、`raw` 过滤器、`{load}` 等明确不支持（见 [syntax.md](syntax.md)）。

## 门禁说明

本目录位于 `docs/` 内，参与 CI 的 **doctest `-strict`** 校验：

- 只有含 `package ` 声明的 `go` 围栏会被提取编译；
- `-strict` 下存在无 `package` 的 `go` 围栏即失败，因此**目标 API 示例统一使用 `text` 围栏**；
- 模板示例使用 `html` / `text` 围栏。

`docs/adr/README.md` 索引与 ADR 文件一致性由同一个 doctest 命令校验。
