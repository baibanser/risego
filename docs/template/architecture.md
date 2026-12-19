# 架构与编译流水线

## 分层边界

```text
根包 risego（App / Context / ErrorHandler）
        │ 只依赖 view.Renderer / *view.Manager
        ▼
view（Config / Manager / runtime / filters / diagnostics）
        │ 内部实现，不导出公开符号
        ▼
view/internal/{parser, compiler, tmplerr}
        │
        ▼
标准库 html/template（最终转义与执行）
```

- `view` **不依赖根包**（`AGENTS.md` 规则 1，`.golangci.yml` 的 `view-no-root` depguard 强制）；
  根包通过 `view.Renderer` 接口或 `*view.Manager` 使用它。
- `parser`、`compiler`、`tmplerr` 位于 `view/internal/`，不进入公开 `api-surface.json`（ADR-023）。
- 模板只能从 `Config` 指定的 FS/目录加载，不对外暴露“喂源码”接口。

## 编译流水线（启动期一次）

```text
load（扫描后缀文件、大小上限）
  → resolve（相对路径命名、双模注册、别名冲突 fail fast）
  → parser.Parse（词法：透传 {{ }} / literal / TP 标签与变量 → AST）
  → compiler.Compile
        ├─ 结构展开：include 内联、layout/__CONTENT__、extend/block
        ├─ 转译：AST → Go html/template 源码（逐行替换，保留 lineMap）
        └─ 过滤器链与受限表达式编译
  → html/template.New(key).Parse(产物)  （主名 + 带后缀别名）
  → atomic.Pointer[tree] 发布不可变集合
```

请求路径：`Manager.Render` 读取当前 `tree`（无锁）→ 读取阶段合并 `Globals` 与显式数据
（产生新 map）→ `Execute` 写入调用方缓冲（根包 `Context.View` 使用 `strings.Builder`，D09）。

## 热重载

`DevReload: true`（仅开发）按内部 200ms 节流窗口比对文件集合与 mtime（P-15，避免每次渲染都全量遍历/ stat）；变化时重建并原子替换，
重建失败保留旧集合（日志 warn）。开发期改动最多延迟一个节流周期可见；生产关闭后请求路径零锁、零 Stat。

## 错误模型

- 所有错误为 `*errs.Error`，`view.*` 码表见 [errors.md](errors.md)。
- 定位（文件/行列/源码片段/`Included from:`）由 `view/internal/tmplerr.Error` 携带，
  经 `*errs.Error` 的 cause 暴露；**不进入 `Meta`**（`DefaultEncoder` 会把 `Meta` 写进响应 data，S17）。
- `view.Location(err)` 提供只读结构化提取（供根包 `risego.DevErrorHandler` 使用）。
- `html/template` 解析错误经 `lineMap` 回填到原始模板文件与源行。
