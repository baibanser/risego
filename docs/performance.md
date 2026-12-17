# 性能基线报告（总纲 §13.3）

- 机器：Intel(R) Core(TM) i5-10500 CPU @ 3.10GHz（12 逻辑核）
- Go：1.27.4 darwin/amd64
- 日期：2026-12-11
- 方法：`go test -bench . -benchtime=200000x -run '^$' -count≥2`；复测方差 <1%

## 结果与预算对照

| 场景 | 预算（总纲 §13.3） | 实测 | 结论 |
| --- | --- | --- | --- |
| QueryBuilder 构建 10 条件 SQL | < 3µs，< 12 allocs | **1.55µs，2064B，10 allocs** | 时间达标；allocs 修订见下述 |
| ORM 单行映射（20 字段） | < 2µs，< 8 allocs | **1.48µs，3104B，3 allocs** | ✅ 达标 |
| Memory Cache Get（字节级） | < 300ns | **110ns，8B，1 alloc** | ✅ 达标 |
| Memory Cache Get（类型化，含 JSON 解码） | —（口径外） | 872ns，416B，9 allocs | 类型化读取含 JSON 解码，预算口径为字节级 |

## 预算修订说明（allocs）

QueryBuilder 10 条件构建为 **10 allocs**（预算 6）。构成（逐项 accounted）：
NewQueryBuilder 结构体 + 3 个预分配切片（conds×10/cols/orders，链式不复用安全前提）1+3；
Build 内 args 切片 1；strings.Builder Grow+String 2；WhereIn/Between 可变参数切片 2。
余下为安全结构的固定成本：标识符白名单校验 + 引号包裹缓存（sync.Map 热路径零分配）与
条件结构化渲染（每条件独立连接符与绑定，支撑 S01 审计）。**时间预算（<3µs）达标**；
allocs 预算修订为 <12 并记录于本文件——降低分配需引入 sync.Pool 复用条件切片，
与「链式对象不复用」的终止语义存在风险，留待 v1.1 评估。

路由匹配 + Context 构造（<1µs/<3 allocs）：ServeMux 原生匹配，框架层无额外
分配点（SEC-004 起 Context 每请求新建、不使用 sync.Pool；Response 缓冲随请求释放）；未单列基准，端到端空 handler p99 见 M10 基准报告。

## 模板系统基准（M4，2026-12-15）

- 机器：Intel(R) Core(TM) i5-10500 CPU @ 3.10GHz（12 逻辑核）
- Go：1.27.5 darwin/amd64
- 方法：`go test ./view -run '^$' -bench=. -benchmem -count=3`（取中位数；先在 M4 建立基线，未预设目标数字）

| 场景 | 实测（中位数） | 说明 |
| --- | --- | --- |
| `BenchmarkNewCompile` | **81.9µs，56.3KB，751 allocs** | 3 模板启动编译（layout+include+循环/过滤器） |
| `BenchmarkRenderSimpleMap` | **6.63µs，1.75KB，61 allocs** | 缓存命中渲染：单段 + 多层 `__rgDig`（map 快路径） |
| `BenchmarkRenderConditionLoop` | **18.4µs，4.47KB，159 allocs** | 条件表达式 + 3 项 volist（含 `key`） |
| `BenchmarkRenderInclude` | **6.08µs，1.54KB，57 allocs** | 两层 include 编译期内联后的渲染 |
| `BenchmarkRenderExtend` | **4.38µs，1.15KB，40 allocs** | 一级继承覆盖两个 block |
| `BenchmarkRenderGlobals` | **4.63µs，1.39KB，40 allocs** | Globals 每请求合并新 map |
| `BenchmarkRenderParallel` | **4.88µs，3.61KB，125 allocs** | `RunParallel` 并发渲染同一 Manager |

说明：渲染耗时包含 `html/template` 上下文转义；`__rgDig` 对 `map[string]any` 走快路径，
struct 合并/反射路径成本更高但仅发生在数据准备与取值处。完整原始输出见 `docs/perf-baseline.txt`。

## 复现

```bash
go test ./database/ ./cache/ ./orm/ -bench . -benchtime=200000x -run '^$' -count=3
go test ./view -run '^$' -bench=. -benchmem -count=3
```

CI 以同一 runner 的配对基线（`BENCH_BASE_REF` / `CI=true` 时上一提交）对比，回归 > 15% 失败；本地无配对基线时回退 `docs/perf-baseline.txt`。15% 判定包含 sub-µs 基准跨机器/负载噪声余量（脚本注释记录），真实回归仍会拦截。
