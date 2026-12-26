# plugin-hello 示例

演示 RiseGo 实验性 `plugin` 包的最小插件注册、依赖声明与路由组合：

- `helloPlugin`：经 `Register` 注册响应头中间件；`auditPlugin` 实现 `plugin.Dependent` 声明依赖 `hello`；
- `plugin.Register` 对插件做稳定拓扑排序（示例逆序声明 `audit, hello`，实际注册顺序为 `hello, audit`）；
- 插件不在 `Register` 内调用 `app.Routes`，路由通过导出的 `registerHelloRoutes(r *risego.Router)`
  在应用唯一一次 `app.Routes` 中显式组合（ADR-102）；
- 缺失依赖/循环依赖/重复名称由 `plugin.Register` 返回 `invalid_argument` 快速失败。

`plugin` 属于实验性能力，v2.x 内接口仍可能调整，新项目默认不需要使用。

## 运行测试

```bash
go test ./examples/plugin-hello/... -count=1
```

## 对应 AI 任务

本示例不直接对应 AI 任务；示例矩阵见 [examples/README.md](../README.md)，
任务说明见 [docs/ai-tasks.md](../../docs/ai-tasks.md)。
