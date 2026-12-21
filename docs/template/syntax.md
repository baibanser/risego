# 语法与词法边界

RiseGo 模板有两层语法，编译产物仍是标准库 `html/template` 的 `{{ }}` 源码。

## 两层语法

```html
<!-- 第一层：Go 原生，原样透传 -->
<h1>{{ .Title }}</h1>

<!-- 第二层：RiseGo 语法，由 view 编译 -->
<h1>{$title}</h1>
```

- `{{` 到 `}}` 之间的内容**原样透传**，不参与 RiseGo 解析；透传区内部不得写 RiseGo 标签。
- 同一个模板可以混用两层语法，但不要把 Go 动作嵌进 RiseGo 标签属性值。
- 分隔符固定为 `{{ }}`，不提供配置项。

## 识别规则（避免误伤 CSS/JS）

源文件中的 `{` 只有在以下情形才会进入 RiseGo 解析：

| 形态 | 示例 | 处理 |
| --- | --- | --- |
| `{$` | `{$user.name}` | 变量输出 |
| `{/` | `{/if}` | 闭合标签 |
| `{literal}` … `{/literal}` | — | 内部内容原样输出，不解析 |
| `{__CONTENT__}` | — | 布局内容占位符 |
| `{` + 白名单标签名 + 空白/`}`/`/` | `{if condition="..."}` | 标签 |
| 其他 | `.a{color:red}`、`var o = {a:1}` | **普通文本** |

标签白名单是封闭集合（L1 + V2.0 L2 子集，ADR-076）：

```text
if  elseif  else  volist  foreach  include  extend  block  layout  literal
present  notpresent  empty  notempty
switch  case  default  compare  range  in  notin  between  notbetween
```

> 兼容提示：`{in ...}`/`{notin ...}`/`{between ...}`/`{notbetween ...}` 在 V2.0 前不在白名单，按普通文本输出；现在作为活动标签解析（语义见 [conditions.md](conditions.md)）。`{case}` 支持 TP5.1 标准的可选 `{/case}` 闭合标签，与省略闭合的写法等价（ADR-093）。

白名单之外的 `{...}` 一律按普通文本处理，因此内联 CSS/JS 不会被误判。

## `{literal}`

```html
{literal}
{$not_a_var}  <script>var x = {a: 1};</script>
{/literal}
```

`{literal}` 必须是精确写法；未闭合会报 `view.parse_failed`。

## 变量输出

完整语法：`{$path|filter="arg"}`。路径与过滤器语义见 [variables.md](variables.md)。

## 标签属性

属性写法为 `name="value"` 或 `name='value'`，值内可用反斜杠转义引号。
标签内未加引号的 `{` 会被拒绝（防注入与歧义）。

## 明确不提供的语法

| 语法 | 处理 |
| --- | --- |
| `{php}...{/php}` 或任意代码执行 | 不实现 |
| 动态函数名调用（`{$x\|$fn}`） | 不实现 |
| 任意表达式求值 | 不实现；条件只支持受限表达式（见 [conditions.md](conditions.md)） |
| `{load}` | 不实现；因不在白名单中，按普通文本输出 |
| `raw` / `html` 过滤器、`template.HTML` 直通 | 不提供（S02） |

## 阶段边界

- 当前已支持 L1 高频语法：变量输出、条件、`volist`/`foreach`、`include`、`layout`、`extend`/`block`、`present`/`notpresent`/`empty`/`notempty`。
- L2 子集（ADR-076）已实现：`switch`/`case`/`default`、`compare`、`range` 及 `in`/`notin`/`between`/`notbetween`，`volist` 的 `offset`/`length`/`mod`/`empty` 属性，`include` 的 `var`/`value` 数据传递；详见 [conditions.md](conditions.md)、[loops.md](loops.md)、[include.md](include.md)。
- 过滤器全集已可用：`default`/`upper`/`lower`/`trim`/`length`/`date`/`number_format`/`json`（见 [filters.md](filters.md)）；`raw`/`html` 不提供。
- 分页 HTML 由 `paginate.Result[T].PageInfo`/`paginate.Links` 及 Starter 显式注册的 `pagination` 模板函数提供；`view` 不依赖 `paginate`。
