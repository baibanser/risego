# 模板错误码与排查

模板错误一律返回 `*errs.Error`，默认 HTTP 状态码 500（模板缺陷属构建/部署问题，不向终端用户暴露细节）。
**文件/行列/源码片段/调用链只通过 `WithCause` 携带，仅日志与开发排障可见，MUST NOT 放入 `Meta`**
（根包 `DefaultEncoder` 会把 `Meta` 序列化进响应 `data`，见 S17）。

## 错误码表（M1–M3 已实现）

| 码 | 触发场景 | 排查方向 |
| --- | --- | --- |
| `view.not_found` | 模板名未注册/非法；include/extend/layout 引用目标不存在 | 检查名字拼写、后缀与目录；确认文件位于模板根内 |
| `view.config_invalid` | 配置非法：目录/FS 不可用、后缀非法、MissingKey 越界、函数名冲突 | 检查 `view.Config` 与启动 panic 文案 |
| `view.parse_failed` | 词法/语法/转译/表达式编译失败；`html/template` 解析失败；不支持/未闭合标签、非法属性、过滤器未支持 | 看 cause 中的 `File/Line/Column` 与 `Template:` 源码片段 |
| `view.render_failed` | `html/template` 执行失败（含 struct 字段不存在、`missingkey=error` 的 Go 原生动作） | 检查数据结构、字段名与模板访问路径 |
| `view.missing_key` | `MissingKeyError` 模式下 RiseGo 语法取不到变量 | 补数据或改回默认 `MissingKeyEmpty` |
| `view.cycle` | include / extend / layout 循环引用 | 检查片段/继承/布局引用链 |
| `view.depth_exceeded` | 超过 `MaxIncludeDepth` 或 `MaxExtendDepth` | 拆分层级或显式调大配置 |
| `view.too_large` | 单文件超过 `MaxTemplateSize`（默认 1 MiB） | 检查模板文件大小 |
| `view.unknown_block` | 子模板覆盖了父模板中不存在的 block | 检查 block 名与父模板定义 |
| `view.duplicate_block` | 同一模板内 block 重名 | 删除重复定义 |
| `view.ambiguous_name` | 两个源文件映射到同一注册名（如 `a.html` 与 `a.html.html`） | 重命名冲突文件 |
| `view.func_invalid` | 模板函数名非法/以 `__rg` 开头/非函数/签名非法/重复注册 | 检查 `WithViewFuncs` 与 `Config.Funcs` |
| `view.expr_type` | 表达式类型不匹配（如非数字字符串与数字字面量比较、非法有序比较） | 检查条件表达式两侧类型 |
| `view.filter_type` | 过滤器类型不匹配（`upper`/`length`/`date`/`number_format`/`json` 等收到不支持的类型或序列化失败） | 检查变量实际类型与 [filters.md](filters.md) 的类型要求 |

开发环境可装配 `risego.WithErrorHandler(risego.DevErrorHandler{})` 查看转义 HTML 错误页：包含 `request_id`（若已写入）、
路由模板/方法/路径、HTTP 状态、错误码、验证字段、完整 `cause` 链与文件/行列/片段/包含链；非 `view.*` 错误保持默认
JSON 包络与状态码，并在顶层附加 `debug`（request_id/路由/路径/方法/状态/错误码/验证字段/cause）。流式已 commit 后不覆盖
响应。生产 MUST 使用默认处理器，仅返回 `code`/`message`，不泄漏 SQL/堆栈/内部路径。

## 定位格式

编译错误的 cause 输出类似：

```text
Template Error

File:   view/index/index.html
Line:   18
Column: 12

Error:  ...
Template:
   16 | ...
   17 | ...
  > 18 | ...

Included from:
  - view/index/index.html
```

- RiseGo 语法（标签/变量/表达式）错误由自研解析器给出精确行列。
- 经 `html/template.Parse` 暴露的错误由编译产物的行映射（`lineMap`）回填到原始模板文件与源行；
  include / extend / layout 展开后仍能定位到真实源文件。
- 生产响应只包含 `{"code":"view.*","message":"..."}`，不含路径、行列、堆栈或模板片段。

## 常见问题

- **模板目录配置错误**：启动期（`risego.New`）即 panic，属于预期 fail fast。
- **开发期改模板**：`view.Config{DevReload: true}` 会在下次渲染前比对文件集合与 mtime 并重建；
  重建失败保留旧集合（日志 warn），不会让线上页面变空。
- **局部页面失败**：渲染使用缓冲响应（D09），失败时不会输出半截 HTML。
