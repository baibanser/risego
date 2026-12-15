# ThinkPHP 5.1 迁移对照

| ThinkPHP 5.1 | RiseGo 写法 | 说明 |
| --- | --- | --- |
| `{$title}` / `{$user.name}` | `{$title}` / `{$user.name}` | 支持 map/struct/切片索引；缺失默认空串 |
| `{$user.nickname|default="游客"}` | 同名 | 过滤器全集见 [filters.md](filters.md) |
| `{if condition="..."}` / `{elseif ... /}` / `{else /}` | 同名 | 条件为受限表达式（见 [conditions.md](conditions.md)） |
| `{present}`/`{notpresent}`/`{empty}`/`{notempty}` | 同名 | 真值规则对齐 TP `empty()` |
| `{volist name="xs" id="v" key="k"}` | 同名 | `key` 切片从 1 起、map 为键本身 |
| `{foreach name="xs" item="v"}` | 同名 | 支持可选 `key` 属性 |
| `{include file="partials/header" /}` | 同名 | 首期不支持 `var`/`value` 参数覆盖 |
| `{layout name="layout/base" /}` + `{__CONTENT__}` | 同名 | 支持嵌套；`{layout name="" /}` 关闭 |
| `{extend name="..." /}` + `{block name="..."}` | 同名 | 多级继承、默认内容、嵌套 block |
| `{literal}...{/literal}` | 同名 | 内容原样输出 |
| `{load ...}` | **不提供** | 按普通文本保留，不产生资源标签 |
| `{php}...{/php}` | **不提供** | 无代码执行入口 |
| `{switch}`/`{case}`/`{compare}`/`{range}` | P2 预留 | 当前编译期报 `view.parse_failed` |
| `assign()` / `fetch()` / `display()` | `ctx.View(name, data)` 单一入口 | 不提供 `ctx.Assign`；站点常量用 `Config.Globals` |
| `raw` / `html` 过滤器 | **不提供** | S02：默认自动转义，无 `template.HTML` 直通 |

## 差异与注意事项

- 缺失变量在默认模式输出空串，但条件表达式中的显式数字/字符串比较遵循受限类型规则
  （非数字字符串与数字字面量比较会报 `view.expr_type`），迁移时请先判空。
- 模板函数与常量必须显式装配（`WithViewFuncs` / `Config.Globals`），不存在模板内隐式查询数据库或赋值。
- 模板标签独占一行时，换行属于模板文本：放在 `{volist}` 后的换行会随每次迭代输出，这与 PHP 模板 foreach 语义一致。
- 开发期用 `risego.DevErrorHandler{}` 查看文件/行列/源码片段；生产使用默认处理器只返回 `code/message`。
