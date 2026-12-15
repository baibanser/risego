# 变量输出与空值语义

## 写法

```html
{$title}
{$user.name}
{$user.profile.nickname}
{$list.0}
{$user.nickname|default="游客"}
```

- 路径由 `.` 分隔；首段必须是合法标识符，后续段可为字段名或数字索引（如 `0`）。
- 支持 map 键、struct 导出字段（精确匹配、大小写不敏感唯一匹配、`json`/`db` 标签名匹配）、切片/数组索引。
- 不会调用方法（避免副作用）。
- 输出经 `html/template` 上下文转义（HTML/属性/URL/JS/CSS），**不存在 `raw`**。

## 取不到值时的行为

| 场景 | `MissingKeyEmpty`（默认） | `MissingKeyError`（开发严格） |
| --- | --- | --- |
| map 缺键 / 路径中间层 nil | 输出空串 | 编译期不报错；渲染返回 `view.missing_key` |
| map 键存在但值为 nil | 输出空串 | 视为已存在的 nil 值，输出空串 |
| 切片越界 / 索引非法 | 输出空串 | 返回 `view.missing_key` |
| 数据本身为 nil | 输出空串 | 返回 `view.missing_key` |
| struct 字段不存在 | 渲染失败 `view.render_failed` | 渲染失败 `view.render_failed` |

说明：

- 单段路径走 `__rgValue`，多段路径走 `__rgDig`（`map[string]any` 走快路径，其余按反射遍历）。
- struct 是编译期已知类型，字段拼错保持报错，便于尽早暴露问题。
- 条件表达式中，缺失值在宽松模式下保持 nil 语义，因此 `$missing == nil` 为真、`!$missing` 为真；
  仅最终输出时把 nil 归一化为空串。
- 严格模式下缺失值返回的错误码是 `view.missing_key`（不是笼统的 `view.render_failed`）。

## 与 Go 原生 `{{ }}` 的关系

Go 原生动作仍遵循 `html/template` 的 `missingkey` 选项：
`MissingKeyEmpty` 下输出空串，`MissingKeyError` 下返回渲染错误（`view.render_failed`）。
建议新页面使用 RiseGo 语法，由 `__rgValue`/`__rgDig` 统一空值语义。

## 默认值过滤器 `default`

```html
{$user.nickname|default="游客"}
```

- 仅在值为 `nil` 或空字符串 `""` 时取默认值；`0`、`false`、空切片不会触发默认值。
- 参数必须使用引号包裹的字符串字面量。
- 其他过滤器（`upper`/`lower`/`trim`/`length`/`date`/`number_format`/`json`）已可用，语义与类型规则见 [filters.md](filters.md)。
- `Config.Globals` 为模板提供启动期只读全局数据；与显式数据合并时显式数据优先，规则见 [configuration.md](configuration.md)。
