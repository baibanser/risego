# ThinkPHP 5.1 迁移对照

> 本页仅对照模板语法；路由/验证/ORM/时间戳/Session/Cookie/CLI 的全栈迁移见 [ThinkPHP 5.1 → RiseGo 迁移指南](../migration/tp51-to-risego.md)，弃用与兼容入口集中表见 [迁移与弃用总览](../migration/README.md)。

| ThinkPHP 5.1 | RiseGo 写法 | 说明 |
| --- | --- | --- |
| `{$title}` / `{$user.name}` | `{$title}` / `{$user.name}` | 支持 map/struct/切片索引；缺失默认空串 |
| `{$user.nickname|default="游客"}` | 同名 | 过滤器全集见 [filters.md](filters.md) |
| `{if condition="..."}` / `{elseif ... /}` / `{else /}` | 同名 | 条件为受限表达式（见 [conditions.md](conditions.md)） |
| `{present}`/`{notpresent}`/`{empty}`/`{notempty}` | 同名 | 真值规则对齐 TP `empty()` |
| `{volist name="xs" id="v" key="k"}` | 同名 | `key` 切片从 1 起、map 为键本身；支持 `offset`/`length`/`mod`/`empty`（`mod` 显式声明时循环内可用 `$mod`，0 起） |
| `{foreach name="xs" item="v"}` | 同名 | 支持可选 `key` 属性 |
| `{include file="partials/header" /}` | 同名 | 支持 `var`/`value`（`var` 为片段内变量名，`value` 为字面量或 `$` 简单路径，作用域限于片段内） |
| `{layout name="layout/base" /}` + `{__CONTENT__}` | 同名 | 支持嵌套；`{layout name="" /}` 关闭 |
| `{extend name="..." /}` + `{block name="..."}` | 同名 | 多级继承、默认内容、嵌套 block |
| `{literal}...{/literal}` | 同名 | 内容原样输出 |
| `{load ...}` | **不提供** | 按普通文本保留，不产生资源标签 |
| `{php}...{/php}` | **不提供** | 无代码执行入口 |
| `{switch}`/`{case}`/`{default}`/`{compare}`/`{range}`/`{in}`/`{notin}`/`{between}`/`{notbetween}` | 同名 | L2 已支持（ADR-076/093）；`case` 以 `value` 字面量/`|` 列表/`$` 路径表示，可选 `{/case}` 闭合（与省略闭合等价），属性值不支持函数/任意表达式 |
| `assign()` / `fetch()` / `display()` | `ctx.View(name, data)` 单一入口 | 不提供 `ctx.Assign`；站点常量用 `Config.Globals` |
| `raw` / `html` 过滤器 | **不提供** | S02：默认自动转义，无通用 `template.HTML` 直通；分页由显式注册的 `pagination`（`paginate.Links`）受控输出 |

## L2 标签补充说明（ADR-076）

- `switch/case/default`：`case`/`default` 仅作为 `switch` 直接分支，`default` 最多一个且需在最后；`case value` 支持 `1|3` 多值与 `$变量路径`；`{case}` 的 `{/case}` 闭合标签可选（两种写法等价，`{default /}` 自闭合）。
- `compare`：`type` 支持 `eq|neq|gt|egt|lt|elt|equal|notequal`（默认 `eq`）；`value` 字面量或 `$路径`。
- `range`/`in`/`notin`/`between`/`notbetween`：`in/notin` 为逗号列表；`between/notbetween` 为两个逗号边界；`value="$路径"` 可传逗号字符串或 slice/array/map 值集合。
- `{defined}`/`{notdefined}` 不实现 PHP 常量语义；模板数据存在性使用 `{present}`/`{notpresent}`/`{empty}`/`{notempty}` 或 `volist empty`。
- `{in ...}` 等标签在旧版本按普通文本输出；升级后成为活动标签，需检查旧模板是否把该文本误当普通内容。
- `volist` 的 `offset/length/mod/empty` 属性与 `include var/value` 会使此前被忽略的属性产生新行为；请对照 `loops.md`/`include.md` 检查旧模板。

## 差异与注意事项

- 缺失变量在默认模式输出空串，但条件表达式中的显式数字/字符串比较遵循受限类型规则
  （非数字字符串与数字字面量比较会报 `view.expr_type`），迁移时请先判空。
- 模板函数与常量必须显式装配（`WithViewFuncs` / `Config.Globals`），不存在模板内隐式查询数据库或赋值。
- 模板标签独占一行时，换行属于模板文本：放在 `{volist}` 后的换行会随每次迭代输出，这与 PHP 模板 foreach 语义一致。
- 开发期用 `risego.DevErrorHandler{}` 查看文件/行列/源码片段；生产使用默认处理器只返回 `code/message`。
