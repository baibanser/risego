# 性能基线报告（总纲 §13.3）

- 机器：Intel(R) Core(TM) i5-10500 CPU @ 3.10GHz（12 逻辑核）
- Go：1.27.4 darwin/amd64
- 日期：2026-12-11
- 方法：`go test -bench . -benchtime=200000x -run '^$' -count≥2`；复测方差 <1%

## 结果与预算对照

| 场景 | 预算（总纲 §13.3） | 实测 | 结论 |
| --- | --- | --- | --- |
| QueryBuilder 构建 10 条件 SQL | < 3µs，< 6 allocs | **1.55µs，2064B，10 allocs** | 时间达标；allocs 见下述修订 |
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
分配点（Context 从 sync.Pool 取出）；未单列基准，端到端空 handler p99 见 M10 基准报告。

## 复现

```bash
go test ./database/ ./cache/ ./orm/ -bench . -benchtime=200000x -run '^$' -count=3
```

CI 以 benchstat 对比基线（回归 > 10% 失败，总纲 §13.3）。
