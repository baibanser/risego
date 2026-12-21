# 第 10 章 视图

RiseGo 的视图层负责“把数据交给模板并写出 HTML”，模板语法本身在第 11 章介绍。框架使用自有模板实现：编译期把 ThinkPHP 风格的受限标签转成 Go `html/template` 源码，运行期由标准库执行上下文转义。视图没有基类控制器，也没有 `assign`、`fetch`、`display` 方法；唯一渲染入口是 `ctx.View(name, data)`。

## 本章解决什么

- 在 bootstrap 中用 `WithViewConfig` 装配模板目录、全局数据与资源限制。
- 在 Handler 中通过 `ctx.View` 传递显式数据，并理解 `Globals` 的合并优先级。
- 为页面提供分页 HTML：数据由 `paginate.Result[T]` 生成，输出由受控模板函数完成。
- 使用 `view:check`、`view:list` 在开发期定位模板问题。
- 区分开发错误页与生产默认错误响应，避免把模板路径和源码片段泄漏给客户端。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 模板赋值 | `$this->assign('title', $v)` | `ctx.View("index/index", map[string]any{"title": v})` | 数据一次传入，没有可变上下文 |
| 渲染输出 | `$this->fetch('index/index')` | `return ctx.View("index/index", data)` | Handler 返回 error，响应由框架缓冲写出 |
| 模板目录 | `view_path` 配置 | `view.Config{Directory: "view"}` | 模板名是相对根目录路径 |
| 公共数据 | 基类控制器 `assign` | `Config.Globals` | 显式数据优先，Globals 启动后只读 |
| 布局 | `layout` 配置或模板指令 | 模板内 `{layout}` / `{extend}` | 没有全局布局开关 |
| 分页 | `{volist}` 加手工分页标记 | `paginate.Links` + 注册 `pagination` 函数 | `view` 包不依赖 `paginate` |
| 调试错误 | 调试模式异常页 | `DevErrorHandler{}` | 生产必须用默认处理器 |
| 诊断 | 无内置等价命令 | `view:check`、`view:list` | 编译期校验模板、依赖与命名 |

TP5.1 控制器常见写法如下；迁移时把“先 assign 再 fetch”收拢成一次 `View` 调用：

```php
<?php
class Index extends Controller
{
    public function index()
    {
        $this->assign('title', '首页');
        $this->assign('items', []);
        return $this->fetch('index/index');
    }
}
```

## RiseGo 用法

### 装配模板系统

在 bootstrap 中配置模板根目录。生产项目使用 `--template web` 或 `admin` 时，脚手架已经完成这一步；手写装配时不要同时使用 `WithTemplates`，该入口已标记 Deprecated，并会在 `New` 期与 `WithViewConfig` 冲突。

```go
package viewsetup

import (
	"html/template"
	"strings"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/paginate"
	"github.com/baibanser/risego/v2/view"
)

func NewApp() *risego.App {
	app := risego.New(
		risego.WithViewConfig(view.Config{
			Directory: "view",
			Suffix:    ".html",
			Globals:   map[string]any{"site_name": "RiseGo", "year": 2026},
		}),
		risego.WithViewFuncs(template.FuncMap{
			"shout": strings.ToUpper,
			"pagination": func(p paginate.PageInfo) template.HTML {
				return paginate.Links(p)
			},
		}),
	)
	app.Routes(func(r *risego.Router) {
		r.Get("/", func(ctx *risego.Context) error {
			return ctx.View("index/index", map[string]any{
				"title":      "首页",
				"Pagination": paginate.PageInfo{},
			})
		})
	})
	return app
}
```

`WithViewConfig` 与 `WithViewFuncs` 的书写顺序无关；函数重名、名称非法或配置错误会在 `risego.New` 阶段 panic，属于启动期 fail fast。生产必须保持 `DevReload: false`；开发期可临时打开热重载，重建失败会保留旧模板集合。

目录约定是模板名等于相对根目录的路径，可带也可不带后缀：`view/index/index.html` 对应 `index/index` 与 `index/index.html`。模板文件必须位于根目录内，不允许绝对路径或 `..`。

```text
view/
├── layout/base.html
├── partials/header.html
├── index/index.html
└── admin/index.html
```

### 在 Handler 中渲染

`ctx.View` 返回 error；成功时写出 `200` 与 `text/html; charset=utf-8`。响应先进入缓冲区，渲染失败不会把半截页面写给客户端。

```go
package viewhandler

import (
	"github.com/baibanser/risego/v2"
)

type IndexData struct {
	Title string
	Items []string
}

func Index(ctx *risego.Context) error {
	return ctx.View("index/index", IndexData{
		Title: "文章列表",
		Items: []string{"A", "B"},
	})
}
```

传入 `map[string]any` 时，键应与模板路径一致，例如 `{$title}`、`{$user.name}`。配置 `Globals` 后，Globals 会与显式数据合并成新 map，显式数据同名键覆盖 Globals；原 map 和 Globals 都不会被修改。若显式数据是 struct 且 Globals 非空，struct 会按导出字段转成 map，方法在模板中不可用。

### 分页 HTML

分页数据与展示分离：仓储的 `Paginate` 返回 `paginate.Result[T]`，`Result.PageInfo(baseURL)` 生成 `paginate.PageInfo`，受控函数 `paginate.Links` 输出 `<ul class="pagination">`。默认当前页左右各显示 2 页，首尾页与省略号折叠其余页码；`WithWindow`、`WithPageParam`、`WithPrevNextLabels` 可调整。

```html
<ul class="articles">
  {volist name="items" id="item"}
    <li>{$item.title}</li>
  {/volist}
</ul>
{{ pagination .Pagination }}
```

`Links` 会转义 URL、查询参数、页码与文案，保留非页码查询参数，并把越界页码钳制到合法范围；无数据或单页返回空 HTML。只有应用层显式注册的 `pagination` 可以返回 `template.HTML`，普通变量仍由 `html/template` 自动转义。不要在模板中自行拼接分页标签，也不要寻找 `raw` 过滤器。

### 诊断与开发错误页

应用二进制内置两个视图诊断命令：

```bash
go run . view:check
go run . view:list --tree
go run . view:check --dump
```

`view:check` 校验编译、依赖和命名，失败返回非零退出码；`--dump` 打印编译产物。未启用模板系统时命令直接返回 0。开发期可以临时装配 `risego.WithErrorHandler(risego.DevErrorHandler{})`，`view.*` 错误会显示转义 HTML 页面，包含 request_id、路由、错误码、cause 链与文件行列。

```go
package viewdev

import "github.com/baibanser/risego/v2"

func DevApp() *risego.App {
	return risego.New(
		risego.WithErrorHandler(risego.DevErrorHandler{}),
	)
}
```

该装配只能用于开发。生产默认错误处理器只返回稳定的 `code` 与 `message`；模板文件、行列、源码片段和 include 调用链只进入日志 cause，不能写进响应 `Meta`。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    - `assign()`、`fetch()`、`display()` 在 RiseGo 中不存在；页面数据通过 `ctx.View(name, data)` 一次传入。
    - `WithTemplates` 是 1.x 手工装配逃生口，已 Deprecated；新代码统一用 `WithViewConfig`。
    - TP5.1 常把站点常量放在基类控制器；RiseGo 使用 `Config.Globals`，并要求启动后只读。
    - 分页不是模板标签生成的：需要应用层注册 `pagination`（`paginate.Links`），`view` 包本身不 import `paginate`。
    - 不要在模板里使用 `{php}`、`raw`、`html` 或通用 `template.HTML` 直通；开发错误页也不能部署到生产。
    - `html/template.Execute` 不接收 context，渲染开始后不能强制中断；不要用 goroutine 加超时伪装取消。

## 常见错误与排查

| 现象 | 可能原因 | 处理 |
| --- | --- | --- |
| 启动时 panic 并提示模板配置非法 | 目录不存在、后缀非法或函数重名 | 检查 `view.Config` 与启动日志 |
| 返回 `view.not_found` | 模板名拼错或文件不在根目录内 | 用 `view:list` 查看注册名 |
| 返回 `view.parse_failed` | 标签未闭合、属性非法或过滤器未知 | 用 `view:check` 看文件行列与源码片段 |
| 返回 `view.missing_key` | 开启 `MissingKeyError` 后数据缺键 | 补数据，或回到默认 `MissingKeyEmpty` |
| 返回 `view.expr_type` | 条件两侧类型不兼容 | 先判空，或统一字面量类型 |
| 页面出现转义后的 HTML | 用户数据按上下文转义 | 属于预期行为；不要接入 raw 直通 |
| 分页区域为空 | 总数不足两页或未注册 `pagination` | 检查 `PageInfo` 数据与 `WithViewFuncs` |
| 生产响应出现模板路径 | 误装了 `DevErrorHandler` | 移除开发处理器，使用默认错误处理器 |

## 相关章节

[第 11 章 模板](10-template.md) · [第 6 章 响应](06-response.md) · [第 12 章 错误和日志](11-errors-logging.md) · [第 18 章 附录](18-appendix.md)
