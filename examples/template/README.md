# examples/template 官方模板系统示例

展示 RiseGo 页面模板系统（ADR-022/023）的最小可运行应用：

- `view/layout/base.html`：布局/基础模板（`{block}` + `{__CONTENT__}`）
- `view/index/index.html`：`{extend}` 继承 + 变量/条件/循环 + 过滤器
- `view/partials/footer.html`：`{include}` 片段
- `bootstrap/app.go`：`WithViewConfig`（`Globals`）与 `WithViewFuncs` 显式装配，基础设施中间件经 `UseInfrastructure` 装配

## 运行

```bash
go run ./examples/template serve
curl http://localhost:8080/
```

从示例目录内运行也可（`cd examples/template && go run . serve`）；可用环境变量 `TEMPLATE_DIR` 指定模板目录，
`RISEGO_APP_ADDR`（兼容 `APP_ADDR`）指定监听地址。

## 模板门禁与诊断

```bash
go run ./examples/template view:check         # 编译全部模板 + 依赖/命名校验
go run ./examples/template view:list --tree   # 注册键与依赖树
go run ./examples/template view:check --dump  # 输出编译产物（排障）
```

开发环境可把 `risego.WithErrorHandler(risego.DevErrorHandler{})` 装配到 `New` 中，
模板错误会返回带 request_id/路由/状态/验证字段/cause 链与文件/行列/片段的转义 HTML 错误页；
非 view 错误保留默认 JSON 包络并附顶层 `debug`（生产 MUST 使用默认处理器）。

## 对应 AI 任务

模板展示不直接对应 AI 任务；任务集总入口见 [docs/ai-tasks.md](../../docs/ai-tasks.md)，
示例矩阵见 [examples/README.md](../README.md)。
