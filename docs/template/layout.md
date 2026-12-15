# 布局（layout）

布局用于把页面内容套进公共外壳。

```html
<!-- resources/view/layout/base.html -->
<!doctype html>
<html>
<head><title>{block name="title"}RiseGo{/block}</title></head>
<body>{__CONTENT__}</body>
</html>

<!-- resources/view/index/index.html -->
{layout name="layout/base" /}
<h1>首页</h1>
```

- 页面通过 `{layout name="布局模板名" /}` 声明布局；渲染时把页面主体替换到布局模板的 `{__CONTENT__}` 占位符处。
- 布局模板本身也可以声明 `{layout}`，实现布局嵌套（`MaxExtendDepth` 同时限制嵌套深度，默认 8）。
- 占位符 `{__CONTENT__}` 若出现在没有布局的模板中，渲染为空。
- 布局模板与页面模板同样参与名称解析、编译与热重载。
- 布局模板可包含 `{block}`，但首期不支持在布局中再写 `{extend}`（编译期报错）。
- 关闭布局的固定写法是模板内 `{layout name="" /}`；不提供全局布局配置。
- `{layout}` 与 `{extend}` 在同一模板中**互斥**，同时出现报 `view.parse_failed`。

## 错误

| 场景 | 错误码 |
| --- | --- |
| 缺少 `name` 属性/重复布局指令 | `view.parse_failed` |
| 布局模板不存在 | `view.not_found` |
| 布局引用成环 | `view.cycle` |
| 布局嵌套超过 `MaxExtendDepth` | `view.depth_exceeded` |

`{extend}` 继承与 `{block}` 语义见 [inheritance.md](inheritance.md)。
