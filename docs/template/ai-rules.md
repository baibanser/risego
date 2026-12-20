# AI 使用规则（模板系统）

1. 页面模板统一位于 `view/`，后缀 `.html`；模板名 = 相对根目录路径（去后缀或带后缀）。
2. 控制器统一 `ctx.View(name, data)`；不要使用不存在的 `Assign`/`Fetch`/`Display`。
3. 数据显式传递；站点常量放 `Config.Globals`，模板不查库、不写业务逻辑。
4. 默认使用 RiseGo 语法（`{$x}`/`{if}`/`{switch}`/`{volist}`/`{include}`/`{extend}`）；L2 条件/循环/包含属性见 docs/template/。需要原生能力时用 `{{ }}`，不要在一个标签属性值里嵌 Go 动作。
5. 用户数据依赖 `html/template` 自动转义；**不存在 `raw`/`SafeHTML` 或通用 `template.HTML` 直通**，不要尝试绕过；仅应用层显式注册的受控函数（Starter 的 `pagination` → `paginate.Links`）可返回 `template.HTML`。
6. 过滤器使用内置清单（`default`/`upper`/`lower`/`trim`/`length`/`date`/`number_format`/`json`）；
   未知过滤器或非法参数会在编译期报 `view.parse_failed`。
7. 模板函数只做格式化/展示辅助，禁止读写文件、命令、网络、数据库或修改全局状态；注册名不得以 `__rg` 开头。
8. 新增标签/过滤器/函数必须同步：编译器实现、文档、单测/golden、`api-surface.json` 与 `skillcheck` 门禁。
9. 改动模板后运行 `go run . view:check`（失败非 0）；排查用 `view:list --tree` 与 `view:check --dump`。
10. 开发环境可装配 `risego.WithErrorHandler(risego.DevErrorHandler{})`；生产 MUST 使用默认错误处理器，
    不得把 cause/定位信息写入响应 `Meta`。
