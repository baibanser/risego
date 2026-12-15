# 可运行示例

官方示例：`risego/examples/template/`（独立可运行、参与根模块 `go build ./...` 与 doctest 门禁）。

## 内容

```text
examples/template/
├── main.go                         极薄入口 → bootstrap.Execute()
├── bootstrap/app.go                显式装配 WithViewConfig(Globals) + WithViewFuncs + 中间件 + 路由
├── app/controller/home.go          ctx.View("index/index", data)
└── resources/view/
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
