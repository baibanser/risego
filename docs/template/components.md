# 组件模式（最小兼容方案，ADR-052）

> `view` 不新增组件标签/动态参数/插槽语法；组件通过现有 `{include}` + `{extend}/{block}` + 控制器预组装数据实现。若要新增组件语法属于 v2 演进评估项。

## 1. 可复用组件 = include 片段

把可复用模板放在独立文件（如 `components/alert.html`），在页面中 `{include file="components/alert" /}`。片段内所有变量来自当前渲染 data 或 `Globals`；如需不同数据，由控制器在 data 中准备独立字段，或创建仅含该片段的包装模板。

```text
# 控制器（示意）
data := map[string]any{
    "alert": map[string]string{"level": "warn", "message": "库存不足"},
}
ctx.View("order/index", data)
```

```html
<!-- components/alert.html -->
<div class="alert alert-{{ $alert.level }}">{{ $alert.message }}</div>

<!-- order/index.html -->
{include file="components/alert" /}
```

## 2. 布局槽位 = extend + block

```html
<!-- layout/base.html -->
<title>{block name="title"}默认标题{/block}</title>
<main>{block name="content"}默认内容{/block}</main>

<!-- order/index.html -->
{extend name="layout/base" /}
{block name="title"}订单列表{/block}
{block name="content"}<section>...</section>{/block}
```

## 3. 安全与限制

- 所有输出继续经 `html/template` 自动转义，不存在 `template.HTML` 直通（S02）；不要把“模板函数返回 HTML 字符串”当作组件方案（会被转义或破坏安全边界）。
- `{include}` 是编译期内联，支持 `var`/`value` 显式数据传递（作用域限于片段内，V2.0/ADR-076）；嵌套深度受 `MaxIncludeDepth`/`MaxExtendDepth` 限制，循环引用编译期报 `view.cycle`。
- 不支持动态组件名、props/插槽随意组合、运行时局部作用域注册；需要参数化组件时优先由 Go 控制器构造数据，或按 v2 设计流程另行评估。
