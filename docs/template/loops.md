# 循环标签

## volist

```html
{volist name="articles" id="item" key="k"}
  <article><h2>{$k}. {$item.title}</h2></article>
{/volist}
```

- `name`：数据点路径（可写 `data.list`，不带 `$`、不以 `.` 开头）。
- `id`：当前元素变量名（必填），在循环体内可用 `{$item.title}` 访问。
- `key`：序号/键变量名（可选）；与 `id` 不能同名。
- `key` 语义：切片/数组为**从 1 开始的序号**；map 为**键本身**。
- 空集合不输出任何内容、不报错；需要“无数据”分支请用 `{empty}`。
- 支持嵌套循环与循环体内的 `name="row.items"`（引用外层循环变量）。

## foreach

```html
{foreach name="articles" item="item"}
  <p>{$item.title}</p>
{/foreach}
```

- 元素变量属性名为 `item`（不是 `id`）；同样支持可选 `key` 属性。
- 与 `volist` 的差别仅是属性名与默认键变量习惯，展开语义一致。

## 变量作用域

- 循环变量只在对应循环体内有效；内层循环同名变量会遮蔽外层。
- 循环体内访问数据根仍使用 `{$field}`；删除旧数据请由控制器准备。
- 循环变量名必须是合法标识符且不能以 `__` 开头（内部前缀保留）。

## map 迭代顺序

- 依赖 Go 模板的标准行为：基本类型键（字符串/整数）的 map 按键排序遍历。
- 需要稳定输出而非基本类型键时，请在控制器把数据转为有序切片。

## 错误

- 缺少 `name` / `id`（或 `item`）属性、变量名非法、`key` 与 `id` 同名：编译期 `view.parse_failed`。
- `name` 不是合法数据路径：编译期 `view.parse_failed`。
- 循环不存在独立深度上限；include/继承深度限制见各自文档。
