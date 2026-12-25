# 可运行示例

官方示例：`risego/examples/template/`（独立可运行、参与根模块 `go build ./...` 与 doctest 门禁）。

## 内容

```text
examples/template/
├── main.go                         极薄入口 → bootstrap.Execute()
├── bootstrap/app.go                显式装配 WithViewConfig(Globals) + WithViewFuncs + 中间件 + 路由
├── app/controller/home.go          ctx.View("index/index", data)
└── view/
    ├── layout/base.html            {block} + {__CONTENT__}
    ├── index/index.html            {extend} + 变量/条件/循环/过滤器 + Go 原生动作
    └── partials/footer.html        {include} 片段
```

## 运行

```bash
go run ./examples/template serve
curl http://localhost:8080/
```

从示例目录内运行也可（`cd examples/template && go run . serve`）；可用环境变量 `TEMPLATE_DIR` 指定模板目录。

## 模板门禁

```bash
go run ./examples/template view:check
go run ./examples/template view:list --tree
go run ./examples/template view:check --dump
```

示例展示的要点：

- `Config.Globals` 提供 `site_name` / `year`，页面数据显式传入并覆盖同名键；
- 过滤器链 `{$a.title|trim}`、`{$a.author|lower}`、`{$a.views|number_format}`、`{$updated_at|date="Y-m-d H:i"}`；
- 条件/循环/默认值/空值分支；
- `WithViewFuncs` 自定义 `shout` 与 Go 原生 `{{ shout .title }}` 混用；
- 开发错误页：在 `bootstrap.New` 中追加 `risego.WithErrorHandler(risego.DevErrorHandler{})` 即可。


## 分页 HTML 示例（Starter）

Web/Admin Starter 在 `bootstrap/app.go` 经 `risego.WithViewFuncs` 注册 `pagination`（组合 `paginate.Links`）；控制器/路由传入 `paginate.PageInfo` 后模板可写：

```text
{{ pagination .Pagination }}
```

`PageInfo` 可由 `result.PageInfo("/posts")` 构造，`Links` 只生成受控结构并转义全部动态值，默认页码窗口为当前页前后各 2 页并以首尾页与省略号折叠其余页码（`WithWindow` 可调）；`BaseURL` 仅允许站内本地路径/查询，禁止传入请求 `URL.Path`/Referer/query 等不可信值或外部 URL（带 scheme/host 时回退为 `?page=N`，ADR-094）；其余变量输出继续保持自动转义。
