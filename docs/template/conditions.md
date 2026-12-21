# 条件标签与受限表达式

## 条件标签

```html
{if condition="$user.id > 0"}
  <p>欢迎回来</p>
{elseif condition="$user.id == 0" /}
  <p>资料待完善</p>
{else /}
  <p>请登录</p>
{/if}
```

- `{if}` 与 `{/if}` 必须配对；`{elseif ... /}`、`{else /}` 只能出现在 `{if}` 内。
- `{else}` 之后不允许再出现 `{elseif}`/`{else}`。
- `{if}` 内可嵌套 `{if}` / 循环 / 包含片段。

## 独立条件标签

```html
{present name="items"}有数据{/present}
{notpresent name="items"}无数据{/notpresent}
{empty name="items"}为空{/empty}
{notempty name="items"}非空{/notempty}
```

`name` 为点路径数据名（不带 `$`），例如 `name="user.items"`。块级标签需要闭合。

真值表（对齐 TP `empty()`）：`nil`、`""`、`0`、`"0"`、`false`、空切片/空数组/空 map 为假，其余为真。

## L2 条件标签（ADR-076）

```html
{switch name="status"}
  {case value="1"}草稿{/case}
  {case value="2|3"}已发布或归档{/case}
  {case value="$target"}命中变量{/case}
  {default /}其他
{/switch}

{compare name="age" value="18" type="egt"}成年{/compare}
{range name="id" value="1,2,3" type="in"}在列表内{/range}
{between name="n" value="10,20"}在区间内{/between}
{notbetween name="n" value="10,20"}不在区间内{/notbetween}
```

- `switch`：`name` 为数据路径（不带 `$`）；`case`/`default` 只能作为 `switch` 的直接分支，编译为 `if/else if/else`。`case value` 支持字面量、`|` 多值与 `$路径`；`default` 最多一个且之后不能再出现 `case`；至少一个分支。
- `case` 的闭合标签 `{/case}` 可选：`{case value="1"}...{/case}` 与省略闭合的 `{case value="1"}...` 两种写法均支持且等价，遇到下一 `case`/`default` 自动结束上一分支；`{/case}` 只能闭合当前打开的 `case`，重复或错位报 `view.parse_failed`；`{default /}` 保持自闭合。
- `compare`：`name` 数据路径，`value` 为字面量或 `$路径`，`type` 支持 `eq|neq|gt|egt|lt|elt|equal|notequal`（默认 `eq`）；比较复用受限表达式同一运行时规则。
- `range`：`name`/`value`/`type`（默认 `in`），`type` 支持 `in|notin|between|notbetween`；`in/notin` 的字面量值为逗号列表，`between/notbetween` 必须恰为两个逗号边界（编译期校验）；`value="$path"` 可为逗号字符串、slice/array 或 map 值集合（运行时校验边界数量/类型）。
- 语法糖：`{in name=... value=...}...{/in}`、`{notin ...}`、`{between ...}`、`{notbetween ...}` 与对应 `range` 等价。
- 值属性仅支持字面量或 `$` 简单路径；`:` 动态表达式、函数调用、任意表达式一律编译期 `view.parse_failed`；标签内属性错误定位到属性值位置且不进入错误 `Meta`。

## 受限表达式

`condition` 属性值是受限表达式，**不会**翻译成 Go 模板语法直接求值，而是编译为对内部函数的调用。

| 类别 | 支持 | 类型规则 |
| --- | --- | --- |
| 比较 | `==` `!=` `>` `<` `>=` `<=` | 一侧为数字字面量：两侧数值化（字符串可解析则转换，失败报 `view.expr_type`）；一侧为字符串字面量：两侧字符串化；否则按宽松比较 |
| 逻辑 | `&&` `\|\|` `!` | 短路语义由模板执行；两侧按真值判断 |
| 括号 | `()` | 优先级：`!` > 比较 > `&&` > `\|\|` |
| 常量 | 字符串、整数/小数、`true`/`false`、`nil`/`null` | 字符串支持单/双引号与 `\n`、`\t`、`\\`、转义引号 |
| 变量 | `$user.id`、`$list.0` | 缺失/中间层 nil 按缺失键策略取值 |
| 函数 | `fn(arg1, arg2)` | 仅允许已注册模板函数（`Config.Funcs`/`WithViewFuncs`），不能调用 `__rg` 内部函数或未注册函数 |

限制：

- 比较运算不支持链式写法（如 `a < b < c`），请用 `&&` 组合。
- 变量引用必须以 `$` 开头；未知标识符必须带括号作为函数调用，否则编译期报错。
- 函数调用在编译期校验是否已注册，参数类型/个数由 `html/template` 在构建期校验。
- 表达式中不能写 Go 模板语法（如 `{{ }}`、`eq` 等内置函数）。

## 示例

```html
{if condition="$user.id > 0 && ($name == 'tom' || !$flag)"}...</if>
{if condition="hasPrefix($user.role, 'admin')"}管理员{/if}
{if condition="$x == nil"}未设置{/if}
```

类型不匹配示例：`$s` 为 `"abc"` 时执行 `condition="$s > 0"` 会返回 `view.expr_type`（500，生产响应不泄漏细节）。
