# include 片段包含

```html
{include file="partials/header" /}
```

- 在**编译期**内联展开被包含模板的 AST，与当前模板共享数据上下文。
- `file` 为相对模板根目录的路径；与 `ctx.View` 一样支持双模命名：
  `partials/header` 与 `partials/header.html` 均可。
- 路径经统一白名单校验：不允许绝对路径、`..`、隐藏文件、非 `[A-Za-z0-9_./-]` 字符。
- L2 支持显式数据传递（ADR-076）：`{include file="partials/header" var="title" value="$page_title" /}`。
  - `var` 为片段内变量名（合法标识符、不得以 `__` 开头）；`value` 只接受字面量字符串或以 `$` 开头的简单数据路径（不支持 `:` 动态表达式/函数调用）。
  - `var`/`value` 必须成对出现；绑定仅在本次包含片段内生效，不泄漏到外层；片段仍可读取外层数据，嵌套 include 继承当前作用域。
  - 字面量与非可信变量在片段中仍由 `html/template` 按所在 HTML 上下文自动转义。
- 被包含模板可包含变量、条件、循环、嵌套 include 与普通文本；
  **不支持**在片段内声明 `{extend}` / `{layout}`（编译期报错）。

## 展开与转义

include 在 `html/template.Parse` 之前展开，转义上下文由内容最终所在的 HTML 位置决定：

```html
<a href="{include file="partials/url" /}">链接</a>
<p>{include file="partials/url" /}</p>
```

同一片段在 URL 属性中按 URL 上下文转义，在文本节点按 HTML 文本转义。

## 错误码与限制

| 场景 | 错误码 |
| --- | --- |
| 缺少 `file` 属性 | `view.parse_failed` |
| 目标模板不存在或名称非法 | `view.not_found` |
| 循环引用（A include A / A→B→A） | `view.cycle` |
| 展开深度超过 `Config.MaxIncludeDepth`（默认 32，`<=0` 取默认值） | `view.depth_exceeded` |
| 片段内出现 `{extend}` / `{layout}` | `view.parse_failed` |
| `var`/`value` 缺失成对、非法变量名、非法路径或 `:` 动态值 | `view.parse_failed` |

编译错误定位使用原始片段文件的行列，并在 cause 中给出 `Included from:` 调用链（仅日志可见）。
