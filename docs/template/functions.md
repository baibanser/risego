# 模板函数

模板函数用于格式化/展示辅助，**禁止**读写文件、执行命令、访问网络/数据库或修改全局状态（§10.4）。

## 注册

两种等价写法，均与 `Config.Funcs` 合并（重名报 `view.func_invalid`）：

```text
app := risego.New(
    risego.WithViewConfig(view.Config{
        Directory: "view",
        Funcs: template.FuncMap{
            "format_date": func(t time.Time) string { return t.Format("2006-01-02") },
        },
    }),
    risego.WithViewFuncs(template.FuncMap{
        "shout": func(s string) string { return strings.ToUpper(s) + "!" },
    }),
)
```

校验规则：

- 名称仅允许字母/数字/下划线且不以数字开头；`__rg` 前缀为编译器保留，用户注册直接失败。
- 值必须为函数；签名合法性由 `html/template` 在构建期校验（错误经 `view.func_invalid` 或 `view.parse_failed` 暴露）。
- 启动后函数表只读；`risego.New` 之后调用 `WithViewFuncs` 直接 panic。

## 使用

Go 原生动作：

```html
<h1>{{ shout $title }}</h1>
<p>{{ format_date .updated_at }}</p>
```

条件表达式（编译期校验函数已注册，禁止调用 `__rg` 内部函数）：

```html
{if condition="hasPrefix($user.role, 'admin')"}管理员{/if}
```

## 受控 HTML 模板函数（分页）

`view` 保持默认自动转义，不提供 `raw`/`html` 过滤器或通用 `template.HTML` 直通；应用层可显式注册返回 `template.HTML` 的受信展示函数，必须只生成自身受控结构并对全部动态值转义。标准示例为 Web/Admin Starter 注册的 `pagination`：

```text
import "html/template"
import "github.com/baibanser/risego/v2/paginate"

risego.WithViewFuncs(template.FuncMap{
    "pagination": func(p paginate.PageInfo) template.HTML { return paginate.Links(p) },
})
```

模板中经 `{{ pagination .Pagination }}` 调用（数据来自 `paginate.Result[T].PageInfo(baseURL)` 或手动构造的 `paginate.PageInfo`）；`paginate.Links` 默认页码参数 `page`、文案 `上一页`/`下一页`，支持 `WithPageParam`/`WithPrevNextLabels`/`WithWindow`，默认仅渲染当前页左右各 2 页并以首尾页与省略号折叠，越界页码钳制到 `[1, LastPage]`，URL/查询参数/文案全部转义并保留非页码查询参数；`BaseURL` 仅允许站内本地路径/查询，带 scheme/host（`javascript:`/`data:`/`//host` 等）或编码斜杠混淆的值回退为同源 `?page=N` 链接（ADR-094）。`view` 不依赖 `paginate`，`paginate` 也不依赖 `view`。

## 与过滤器、Go 内置函数的关系

- 过滤器语法 `{$x|upper}` 编译为内部 `__rg*` 函数（见 [filters.md](filters.md)），与用户函数名互不冲突。
- Go 原生 `{{ }}` 中仍可使用 `html/template` 标准内置函数（如 `printf`/`len`），它们不参与条件表达式的注册表校验。
