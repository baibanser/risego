# 第 11 章 模板

RiseGo 模板是自有实现：加载器把 ThinkPHP 风格的受限标签编译成标准库 `html/template` 源码，再由标准库负责上下文转义和执行。它保留了 TP5.1 常用的变量输出、条件、循环、`include`、`layout`、`extend` 与过滤器，但不提供 `{php}`、任意表达式、`raw`/`html` 过滤器或通用安全 HTML 直通。视图装配和分页数据见第 10 章，本章只讲模板写法。

## 本章解决什么

- 用 `{$path|filter}` 输出变量，理解点路径、数组索引与默认值。
- 用受限条件表达式和 L1/L2 条件标签表达分支，避免把 PHP 逻辑搬进模板。
- 用 `volist`、`foreach` 遍历数据，并正确使用 `offset`、`length`、`mod`、`empty`。
- 用 `include` 拆片段，用 `layout` 或 `extend`/`block` 复用页面骨架。
- 明确哪些 TP5.1 标签不再可用，以及编译错误如何定位。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 变量输出 | `{$user.name}` | `{$user.name}` | 支持 map、struct 导出字段与切片索引 |
| 默认值 | `{$name|default="游客"}` | 同名 | 仅 `nil` 与空串触发默认值 |
| 条件 | `{if condition="..."}` | 同名 | 条件是受限表达式，不是 PHP 代码 |
| 空值判断 | `{present}`、`{empty}` | 同名 | `name` 是不带 `$` 的数据路径 |
| 循环 | `{volist name="xs" id="v"}` | 同名 | 支持 `offset`、`length`、`mod`、`empty` |
| 片段 | `{include file="partials/header" /}` | 同名 | 支持 `var`/`value`，不支持片段内 layout |
| 布局 | `{layout}` 与 `{__CONTENT__}` | 同名 | 与 `{extend}` 互斥 |
| 继承 | `{extend}` 与 `{block}` | 同名 | 多级继承、默认内容与未知 block 检查 |
| 分支标签 | `{switch}`、`{compare}`、`{range}` | 同名 | L2 已实现；属性值只接受字面量或 `$` 简单路径 |
| 原样文本 | `{literal}` | 同名 | 内部内容不解析 |
| 不安全直通 | `{php}`、`raw`、`html` | 不提供 | 用户数据默认自动转义 |
| 资源标签 | `{load}` | 不提供 | 按普通文本保留 |

TP5.1 模板常把 PHP 控制流与模板标签混在一起，迁移时应把判断条件改成受限表达式：

```php
<?php if ($user['id'] > 0): ?>
<p>{$user['name']}</p>
<?php endif; ?>
{volist name="articles" id="item"}{$item.title}{/volist}
```

## RiseGo 用法

### 两层语法与变量输出

Go 原生 `{{ ... }}` 动作原样透传；RiseGo 标签使用 `{$...}` 与白名单标签。不要在一个 RiseGo 标签属性值里嵌入 `{{ }}`。

```html
<h1>{$title}</h1>
<p>{$user.nickname|default="游客"}</p>
<li>{$list.0}</li>
<h2>{{ .NativeTitle }}</h2>
```

路径以 `.` 分隔，首段是合法标识符，后续段可以是字段名或数字索引。它支持 map 键、struct 导出字段和切片索引，不会调用方法。字段名的匹配包含精确匹配、`json`/`db` 标签名以及唯一的大小写不敏感匹配。

默认模式 `MissingKeyEmpty` 下，缺失键、nil 中间层或越界索引最终输出空串；`MissingKeyError` 模式下渲染返回 `view.missing_key`。struct 字段拼错始终是 `view.render_failed`。输出由 `html/template` 按所在位置转义：HTML 文本、属性、URL、JS 与 CSS 使用各自上下文规则。

### 条件与 L2 分支

`condition` 支持比较（`==`、`!=`、`>`、`<`、`>=`、`<=`）、逻辑（`&&`、`||`、`!`）、括号、字符串/数字/布尔/nil 常量、`$` 变量路径，以及已注册的模板函数调用。它不支持链式比较、任意 Go 表达式或 `{{ }}` 内置函数。

```html
{if condition="$user.id > 0 && ($name == 'tom' || !$flag)"}
  <p>欢迎回来，{$user.name|default="游客"}</p>
{elseif condition="$user.id == 0" /}
  <p>资料待完善</p>
{else /}
  <p>请登录</p>
{/if}

{present name="items"}有数据{/present}
{notpresent name="items"}无数据{/notpresent}
{empty name="items"}列表为空{/empty}
```

`present`/`notpresent`/`empty`/`notempty` 的 `name` 不带 `$`，真值规则对齐 TP 的 `empty()`：`nil`、`""`、`0`、`"0"`、`false`、空切片/数组/map 为假。非数字字符串与数字字面量比较会返回 `view.expr_type`，应先判空再比较。

L2 条件标签与 TP5.1 名称保持一致，适合迁移旧模板：

```html
{switch name="status"}
  {case value="1"}草稿{/case}
  {case value="2|3"}已发布或归档{/case}
  {case value="$target"}命中变量{/case}
  {default /}其他
{/switch}

{compare name="age" value="18" type="egt"}成年{/compare}
{range name="id" value="1,2,3" type="in"}在列表内{/range}
{between name="score" value="60,100"}及格{/between}
```

`switch` 的 `default` 最多一个且位于最后；`case` 的 `{/case}` 可省略，也可以显式闭合。`compare` 的 `type` 支持 `eq`、`neq`、`gt`、`egt`、`lt`、`elt` 等；`range` 支持 `in`、`notin`、`between`、`notbetween`，也有对应语法糖标签。属性值只接受字面量或 `$` 简单路径，函数调用与动态表达式会被拒绝。

`{defined}` 与 `{notdefined}` 检查 PHP 常量，RiseGo 不实现；数据存在性改用 `{present}`、`{notpresent}`、`{empty}`、`{notempty}`。

### 循环

`volist` 的 `key` 在切片/数组上从 1 开始，在 map 上是键本身；`foreach` 使用 `item` 属性而不是 `id`。

```html
{volist name="articles" id="item" key="k"}
  <article><h2>{$k}. {$item.title}</h2></article>
{/volist}

{volist name="logs" id="log" offset="1" length="5" mod="2" empty="暂无日志"}
  <li class="row-{$mod}">{$log.message}</li>
{/volist}

{foreach name="tags" item="tag" key="idx"}
  <span>{$idx}: {$tag.name}</span>
{/foreach}
```

L2 属性只对 `volist` 生效：`offset` 跳过前 N 条，`length` 限制输出条数，`mod` 在循环体内暴露 0 起的取模变量，`empty` 是集合为空时的纯文本。切片窗口内的 `key` 重新从 1 开始；map 按基本类型键排序后切窗并保留原键。循环变量只在循环体内有效，同名内层变量会遮蔽外层。

标签独占一行时，标签后的换行属于模板文本，会随每次迭代输出，这与 TP 模板的行为一致。需要稳定顺序时，在 Handler 中把 map 转成有序切片。

### include、layout 与继承

`include` 在编译期展开片段 AST，与当前模板共享数据上下文；路径相对模板根目录，不允许绝对路径、`..` 或隐藏文件。

```html
{include file="partials/header" /}
{include file="partials/header" var="page_title" value="$title" /}
```

L2 的 `var`/`value` 必须成对出现，`value` 只接受字符串字面量或以 `$` 开头的简单路径；绑定仅在本次包含片段内生效。被包含模板不能声明 `{extend}` 或 `{layout}`。循环引用报 `view.cycle`，展开超过 `MaxIncludeDepth` 报 `view.depth_exceeded`。

只需要统一外壳时用 `{layout}`，页面主体替换布局中的 `{__CONTENT__}`：

```html
<!-- view/layout/base.html -->
<!doctype html>
<html>
<head><title>{block name="title"}RiseGo{/block}</title></head>
<body>{__CONTENT__}</body>
</html>

<!-- view/index/index.html -->
{layout name="layout/base" /}
<h1>{$title}</h1>
```

需要保留多个父块默认值并局部覆盖时用 `{extend}`：

```html
{extend name="layout/base" /}
{block name="title"}{$title}{/block}
{block name="body"}<article>{$title}</article>{/block}
```

`layout` 与 `extend` 在同一模板中互斥。`{layout name="" /}` 可关闭布局；没有布局的模板里的 `{__CONTENT__}` 输出为空。子模板覆盖不存在的 block 报 `view.unknown_block`，同模板 block 重名报 `view.duplicate_block`。

### 过滤器、函数与转义边界

内置过滤器链从左到右执行：`default`、`upper`、`lower`、`trim`、`length`、`date`、`number_format`、`json`。`date` 只接受 `time.Time`/`*time.Time` 和 `Y m d H i s` 格式子集；`json` 先序列化再按 HTML 上下文转义，不是 `template.JS`。

```html
<p>{$title|trim|upper}</p>
<p>{$amount|number_format="2"}</p>
<p>{$updated_at|date="Y-m-d H:i"}</p>
<pre>{$payload|json}</pre>
```

模板函数通过 `WithViewFuncs` 或 `Config.Funcs` 显式注册，只用于格式化与展示；不得读写文件、执行命令、访问网络/数据库或修改全局状态。注册名不能以 `__rg` 开头。分页函数由应用层注册，模板中调用：

```text
{{ pagination .Pagination }}
```

不存在 `raw`、`html` 过滤器，也不支持动态函数名 `{$x|$fn}`。唯一受控例外是应用层显式注册、自行保证全部动态值转义的函数，例如 `paginate.Links` 返回的 `template.HTML`。富文本应在业务层清洗并经评审后再传入。

### 编译诊断

```bash
go run . view:check
go run . view:list --tree
go run . view:check --dump
```

编译错误 cause 会给出源文件、行列、源码片段和 include 调用链，生产响应只保留错误码与通用消息。开发环境可用 `DevErrorHandler{}` 查看定位信息，生产环境不得装配。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    - `{php}`、`{load}`、`raw`、`html`、动态函数和任意表达式在 RiseGo 中没有等价实现；业务逻辑请放回 Handler 或服务层。
    - `{defined}` 检查的是 PHP 常量，不要照搬；用 `{present}`/`{notpresent}`/`{empty}` 判断模板数据。
    - `{in}`、`{notin}`、`{between}`、`{notbetween}` 在旧模板里可能只是普通文本；升级后成为活动标签，要检查是否会误渲染。
    - `volist` 的 `offset`、`length`、`mod`、`empty` 与 `include` 的 `var`、`value` 在 TP5.1 中可能被忽略；RiseGo 会真正执行这些语义。
    - 模板不再通过 `assign()` 改状态；所有数据由 `ctx.View` 一次传入，部分更新需在 Controller 中先组装 DTO。
    - 不要试图寻找通用安全 HTML 直通；分页走受控 `pagination`，其他富文本需要业务层清洗与评审。

## 常见错误与排查

| 现象 | 可能原因 | 处理 |
| --- | --- | --- |
| `view.parse_failed` | 标签未闭合、属性非法、过滤器未知 | 看 cause 中的文件行列与片段 |
| `view.expr_type` | 字符串与数字字面量做有序比较 | 先判空，或统一两侧类型 |
| `view.filter_type` | `date`、`number_format` 等收到不支持类型 | 检查变量实际类型与过滤器要求 |
| `view.missing_key` | 严格模式下缺变量 | 补数据或调整 `MissingKey` 策略 |
| `view.cycle` | include/layout/extend 形成环 | 检查引用链 |
| `view.unknown_block` | 子模板覆盖父模板没有的 block | 核对 block 名 |
| 页面显示 `{in ...}` 原文 | 旧模板放在不支持该标签的版本 | 当前版本为活动标签，检查是否应改成 `{range}` |
| CSS/JS 大括号被误解析 | 误写成白名单标签形态 | 用 `{literal}` 包裹原样内容 |

## 相关章节

[第 10 章 视图](09-view.md) · [第 12 章 错误和日志](11-errors-logging.md) · [第 13 章 验证](13-validation.md) · [第 18 章 附录](18-appendix.md)
