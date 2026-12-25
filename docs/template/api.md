# 装配与诊断 API

## 渲染入口

```text
func (c *risego.Context) View(name string, data any) error
```

- 签名不变（ADR-022）；`name` 支持精确注册名（`index/index.html`）与去后缀名（`index/index`）。
- 渲染成功：200、`Content-Type: text/html; charset=utf-8`，写入缓冲响应（D09）。
- 渲染失败：返回 `*errs.Error`（`view.*`），不写出半截 body。

## 根包装配选项

| API | 说明 |
| --- | --- |
| `risego.WithViewConfig(view.Config)` | 启用 `view` 模板系统（推荐） |
| `risego.WithViewFuncs(template.FuncMap)` | 追加模板函数，与 `Config.Funcs` 合并，重名 panic |
| `risego.WithTemplates(*template.Template)` | **Deprecated（v2.x 内保留兼容，后续 major 评审清退计划）** 手工装配逃生口，与 `WithViewConfig` 互斥；新代码用 `WithViewConfig` |
| `risego.WithErrorHandler(risego.DevErrorHandler{})` | 开发环境转义 HTML 错误页 + 非 view JSON 顶层 `debug`（request_id/路由/状态/字段/cause）；生产 MUST 用默认处理器 |
| `(*risego.App).ViewManager() *view.Manager` | 返回模板管理器（未启用为 nil），供 `view:check`/`view:list` 等诊断 |

## `view` 包公开符号

| 符号 | 说明 |
| --- | --- |
| `view.New(cfg) (*Manager, error)` | 校验配置并完成首次编译 |
| `(*Manager).Render(w, name, data)` | 渲染（实现 `view.Renderer`） |
| `(*Manager).Templates() []TemplateInfo` | 当前已编译模板元数据（按 Name 排序、返回副本） |
| `(*Manager).Check() error` | 按当前 FS 重新校验（不替换当前集合） |
| `(*Manager).Compiled(name) (string, bool)` | 编译产物源码（排障；`view:check --dump` 使用） |
| `view.ErrorLocation` / `view.Location(err)` | 提取模板错误定位（文件/行列/片段/调用链） |
| `view.Config` / `view.Default()` | 配置与默认值 |
| `view.MissingKeyEmpty` / `MissingKeyError` | 缺失变量策略 |
| `view.Code*` | `view.*` 错误码常量 |
| `view.Renderer` | 根包依赖的最小渲染接口 |
| `view.TemplateInfo` | `{Name, Alias, File, Dependencies}` |

`Parse(name, source)` 这类外部喂源码接口**不对外**。

## 内置子命令

| 命令 | 说明 |
| --- | --- |
| `view:check [--dump]` | 校验编译/依赖/命名；`--dump` 显式输出编译产物；失败退出码非 0；未启用模板系统时跳过（返回 0） |
| `view:list [--tree]` | 列出主注册名、带后缀别名、源文件与依赖；`--tree` 递归展示依赖树 |

## 渲染取消与超时边界

- `html/template.Execute` 不接收 `context.Context`，模板渲染一旦开始无法被外部强制中断。
- 框架**不承诺**“渲染超时”能力；不得用 goroutine + 超时返回的方式包装渲染来冒充取消（该方式不会终止仍在运行的模板执行，只会泄漏后台 goroutine 与资源）。
- 自定义模板函数若执行 I/O 或长耗时计算，必须自行检查上下文/设置超时并控制工作量；渲染函数签名不含渲染 context，需由注册方在函数内使用自身受控的客户端/超时策略。
- 调用方应通过控制输入数据规模、模板复杂度以及已配置的资源限制（如 `MaxTemplateSize`、`MaxIncludeDepth`、`MaxExtendDepth`）控制渲染成本。
- 若未来需要真正的协作式取消，必须新增可传递 context 的执行路径并单独形成 ADR，而不是更改现有 `Render`/`View` 的静默语义。
