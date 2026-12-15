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
| `risego.WithTemplates(*template.Template)` | 手工装配逃生口，与 `WithViewConfig` 互斥 |
| `risego.WithErrorHandler(risego.DevErrorHandler{})` | 开发环境 HTML 模板错误页（生产 MUST 用默认处理器） |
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
