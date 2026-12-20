# 内置过滤器

语法：`{$value|filter}` 或 `{$value|filter="arg"}`，过滤器链从左到右依次包裹。

```html
{$name|trim|upper}
{$amount|number_format="2"}
{$created_at|date="Y-m-d H:i:s"}
{$meta|json}
```

| 过滤器 | 参数 | 语义 | 类型不符时 |
| --- | --- | --- | --- |
| `default` | 必填字符串 | 仅 `nil` / `""` 时取默认值 | 编译期缺参报 `view.parse_failed` |
| `upper` / `lower` / `trim` | 无 | string / `[]byte` / nil 转大写/小写/去首尾空白 | `view.filter_type` |
| `length` | 无 | string 按 rune 数；slice/array/map 取 len；nil→0 | `view.filter_type` |
| `date` | 必填 PHP 格式子集 | 值须为 `time.Time` 或 `*time.Time`（nil→空串）；格式串仅允许 `Y m d H i s`，其他 ASCII 字母编译期报 `view.parse_failed` | `view.filter_type` |
| `number_format` | 可选整数 `0..10`（默认 0） | 数值/数字字符串格式化千分位，四舍五入（half away from zero） | `view.filter_type` |
| `json` | 无 | `json.Marshal` 输出字符串，再由 `html/template` 做 HTML 转义（不是 `template.JS`） | `view.filter_type` |

## 示例

```html
<p>{$title|trim|upper}</p>
<p>{$price|number_format="2"}</p>
<p>{$updated_at|date="Y-m-d H:i"}</p>
<pre>{$payload|json}</pre>
```

## 明确不提供

- `raw` / `html` 过滤器：不提供；用户数据默认自动转义。唯一受控例外是应用层显式注册的受信模板函数（如 `paginate.Links` 经 `pagination` 返回受控 `template.HTML`），不构成通用 HTML 直通；
  富文本请在业务层清洗后以标准库 `template.HTML` 传入（需明确评审）。
- 无参过滤器带参数、有参过滤器缺参数、未知过滤器：编译期报 `view.parse_failed`。
- 数值格式化舍入规则为 half away from zero（1234.5 → 1,235），避免二进制浮点格式化差异。
