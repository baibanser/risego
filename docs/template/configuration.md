# 配置（`view.Config`）

```text
app := risego.New(
    risego.WithViewConfig(view.Config{
        Directory:       "resources/view",
        Suffix:          ".html",
        MissingKey:      view.MissingKeyEmpty,
        DevReload:       false,
        MaxTemplateSize: 1 << 20,
        MaxIncludeDepth: 32,
        MaxExtendDepth:  8,
        Globals:         map[string]any{"site_name": "RiseGo"},
        Funcs:           template.FuncMap{...},
    }),
    risego.WithViewFuncs(template.FuncMap{
        "format_date": func(t time.Time) string { return t.Format("2006-01-02") },
    }),
)
```

| 字段 | 类型 | 默认 | 说明 |
| --- | --- | --- | --- |
| `Directory` | `string` | `"resources/view"` | 模板根目录；`FS` 为 nil 时读取磁盘 |
| `FS` | `fs.FS` | `nil` | 非 nil 时直接作为模板根（需子目录由调用方 `fs.Sub`）；支持 `embed.FS`/`fstest.MapFS` |
| `Suffix` | `string` | `".html"` | 模板后缀，必须以 `.` 开头且不含路径分隔符 |
| `MissingKey` | `MissingKeyPolicy` | `MissingKeyEmpty` | 缺失变量策略（`MissingKeyEmpty` / `MissingKeyError`） |
| `DevReload` | `bool` | `false` | 开发期热重载（生产 MUST 关闭；每次渲染前比对文件 mtime，开销较高） |
| `MaxTemplateSize` | `int64` | 1 MiB | 单模板文件字节上限 |
| `MaxIncludeDepth` | `int` | 32 | `{include}` 展开深度上限 |
| `MaxExtendDepth` | `int` | 8 | `{extend}`/`{layout}` 继承与嵌套深度上限 |
| `Globals` | `map[string]any` | `nil` | 启动期只读全局数据；`New` 时递归冻结受支持容器（map/slice/array），渲染时合并为新 map |
| `Funcs` | `template.FuncMap` | `nil` | 与 `WithViewFuncs` 合并，重名/非法名报 `view.func_invalid` |

- `<=0` 的体量/深度值按默认值处理；非法 `Suffix`/`MissingKey` 返回 `view.config_invalid`。
- `WithViewConfig` 与 `WithTemplates` 互斥；`WithViewFuncs` 与 `WithViewConfig` 的书写顺序无关。
- `WithViewFuncs` 在 `risego.New` 装配期注册；`New()` 之后再调用直接 panic。
- 编译/配置失败在 `risego.New` 期 panic（fail fast，文案含定位）。

## 与 `Globals` 的合并规则

- `Globals` 为空：`View(name, data)` 的 `data` 原样透传（struct 方法对所有模板动作可用）。
- `Globals` 非空：`nil` → Globals 副本；`map[string]any` / 字符串键 map / struct → 转为新 map
  与 Globals 合并，显式数据同名键覆盖 Globals。
- struct 转为 map 后只含导出字段，**方法在模板中不可用**；需要方法时不要配置 Globals。
- 其他不可合并类型（切片、标量等）返回 `view.config_invalid`。
- `Globals` 与调用方传入 map 永不被修改；每请求产生新 map，并发安全。
- `Globals` 中的 map/slice/array 在 `New` 时递归复制冻结（超过深度/节点预算时按
  “启动后只读”契约处理）；指针、自定义结构体及函数类型不会被深度复制，调用方
  MUST 在启动后保持其不可变。
