# 继承（extend / block）

`{extend}` 子模板在父模板的区块（block）上做覆盖，比 `{layout}` 更适合“子页面只改局部”。

```html
<!-- resources/view/layout/base.html -->
<title>{block name="title"}RiseGo{/block}</title>
<body>{block name="body"}{__CONTENT__}{/block}</body>

<!-- resources/view/article/show.html -->
{extend name="layout/base" /}
{block name="title"}{$title}{/block}
{block name="body"}<article>{$title}</article>{/block}
```

## 语义

- 子模板用 `{block name="x"}...{/block}` 覆盖父模板同名 block；未覆盖的 block 保留父默认内容。
- 支持多级继承（C → B → A），深度由 `Config.MaxExtendDepth` 限制（默认 8，`<=0` 取默认值）。
- 支持嵌套 block；子模板可覆盖父模板任意层级的具名 block。
- 同一模板内重复定义同名 block 报 `view.duplicate_block`。
- 子模板定义了父模板中不存在的 block 名报 `view.unknown_block`（尽早暴露拼写错误）。
- 子模板 block 之外的非空白内容会被忽略（与 ThinkPHP 行为一致）；不要在子模板中写页面正文。
- 父模板可以是普通模板或布局文件；继承链中不支持 `{layout}`。
- 布局与 extend 互斥：同一模板不能同时声明。

## 展开算法（实现说明）

在 `html/template.Parse` 之前完成文本级展开，**AST 驱动、逐行替换**，不使用正则对整文件替换：

1. 解析入口模板与父链上的全部模板为 AST，收集各模板的 block。
2. 校验重复/未知 block 与循环/深度。
3. 以最顶层父模板为骨架，递归用子模板同名 block 的子树替换父节点；无覆盖保留默认内容。
4. 展开结果与转译产物维护 `lineMap`：产物行号可映射回原始文件与源行。
   错误定位与 `Included from:` 调用链通过 cause 提供，不进入响应 `Meta`。

## 错误

| 场景 | 错误码 |
| --- | --- |
| 继承链成环 | `view.cycle` |
| 超过最大继承深度 | `view.depth_exceeded` |
| 父模板不存在 | `view.not_found` |
| 同一模板 block 重名 | `view.duplicate_block` |
| 子模板覆盖未知 block | `view.unknown_block` |
| 缺少 `name` 属性、布局/继承混用 | `view.parse_failed` |

## 与布局的选择

- 只需要套统一外壳：用 `{layout}`（简单直接）。
- 需要保留父页面多个默认块并局部覆盖：用 `{extend}` + `{block}`。
