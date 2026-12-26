# AI 开发任务结果台账（AI Task Ledger）

> 用于登记 AI 开发任务集（[ai-tasks.md](ai-tasks.md) / T01–T15）的正式运行结果。
> **当前状态：已有首轮真实记录（首轮开卷 5 条；未形成总体通过率结论）；T06–T15 两模型受控盲测首轮 20 条首次通过 15/20 = 75%（未达 ≥90% 目标）、失败澄清回归 5 条（5/5）；2026-12-20 r3 受控盲测（精简 TASK.md/go doc 提示/turn 上限，两模型 × 10 任务 20 条）首次通过 19/20 = 95%，达到 ≥90% 目标（RG20-052 据此转“完成（本地验收）”）。受控盲测均采用工作区裁剪副本+提示词级隔离（非独立容器/独立 OS 账户），按原始结果登记（含失败也记录）；不得据此宣称强隔离通过、通用通过率或效率结论。**
>
> 本台账与真实用户/项目采用台账 [adopters.md](adopters.md) 分开：`ai-task-run.sh selfcheck` 只用于校准夹具/验收器，**不是任务结果**；自检通过不代表任何模型已通过，也不得计入本表。

## 1. 正式结果表

| 运行 ID | 日期 | 模型/工具及版本 | 任务 | 起点指纹/环境 | AI 用时 | 人工修改次数 | 编译 | 单测 | Race | 专项 | 总判定 | 证据 | 公开许可 | 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| AI-v1.8.0-T01 | 2026-12-20 | DeepSeek-V4.1-Flash / CodeBuddy 子代理 | T01 用户完整 CRUD | 748886513371 / macOS amd64 Go1.27.5 + PostgreSQL18 | 未独立计时（并行批次） | 0 | pass | pass | pass | pass | 通过 | [T01.json](ai-task-runs/v1.8.0/T01.json) | 是（本轮仓库登记） | 开卷；公开仓库可见，未注入验收/参考解；一次通过 |
| AI-v1.8.0-T02 | 2026-12-20 | DeepSeek-V4.1-Flash / CodeBuddy 子代理 | T02 订单+Outbox | 6bdc495e2265 / macOS amd64 Go1.27.5 + PostgreSQL18 | 未独立计时（并行批次） | 0 | pass | pass | pass | pass | 通过 | [T02.json](ai-task-runs/v1.8.0/T02.json) | 是（本轮仓库登记） | 开卷；未注入验收/参考解；一次通过 |
| AI-v1.8.0-T03 | 2026-12-20 | DeepSeek-V4.1-Flash / CodeBuddy 子代理 | T03 关联列表与查询预算 | 9e166b805209 / macOS amd64 Go1.27.5 + PostgreSQL18 | 未独立计时（并行批次） | 0 | pass | pass | pass | pass | 通过 | [T03.json](ai-task-runs/v1.8.0/T03.json) | 是（本轮仓库登记） | 开卷；未注入验收/参考解；一次通过 |
| AI-v1.8.0-T04 | 2026-12-20 | DeepSeek-V4.1-Flash / CodeBuddy 子代理 | T04 缓存详情/单飞/失效/并发 | c1432e507ade / macOS amd64 Go1.27.5（无 DB） | 未独立计时（并行批次） | 0 | pass | pass | pass | pass | 通过 | [T04.json](ai-task-runs/v1.8.0/T04.json) | 是（本轮仓库登记） | 开卷；首检隐藏夹具计数类型重名误报，夹具改 acceptance 前缀后复检通过，AI 输出未改 |
| AI-v1.8.0-T05 | 2026-12-20 | DeepSeek-V4.1-Flash / CodeBuddy 子代理 | T05 并发缺陷修复 | 76132fea2b54 / macOS amd64 Go1.27.5（无 DB） | 未独立计时（并行批次） | 0 | pass | pass | pass | pass | 通过 | [T05.json](ai-task-runs/v1.8.0/T05.json) | 是（本轮仓库登记） | 开卷；`go test -race` 与隐藏并发验收通过 |

### 1.1 T06–T15 受控盲测记录（2026-12-20；两模型 × 10 任务；首次通过 15/20 = 75%）

> 隔离方式：独立工作区仅含 seed + `TASK.md`（不含隐藏验收/参考解/仓库 docs/examples/scripts）；`go.mod replace` 指向剔除 docs/examples/scripts/隐藏夹具的框架源码副本；提示词禁止访问工作区外。**这是工作区裁剪副本 + 提示词级隔离的受控盲测，不是独立容器/独立 OS 账户级强制隔离**。模型：GLM-5.4、Kimi-K3.1-Pro（CodeBuddy 子代理）；环境：macOS、Go 1.27、PostgreSQL 18.6（仅 T13）。未独立计时（受控并行批次）；人工修改次数 0（直接验收器复核，未改模型输出）。证据位于 `docs/ai-task-runs/v2.0-blind-2026-12-20/<model>/<Txx>.json`；公开许可：是（本轮仓库登记）。

| 运行 ID | 模型 | 任务 | 编译 | 单测 | Race | 总判定 | 证据 | 失败归因 / 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| AI-v2b-GLM-T06 | GLM-5.4 | T06 | fail | fail | fail | 失败 | [T06.json](ai-task-runs/v2.0-blind-2026-12-20/glm-5.4/T06.json) | 首轮失败；构建错误：模型未查询 `orm.Optional.Get` 公开 API（首批提示词未提示可 `go doc`），错误使用 `.Value`；归因 PROMPT/API；详见 `ai-task-runs/v2.0-blind-2026-12-20/glm-5.4/T06.json` |
| AI-v2b-GLM-T07 | GLM-5.4 | T07 | pass | pass | pass | 通过 | [T07.json](ai-task-runs/v2.0-blind-2026-12-20/glm-5.4/T07.json) | 受控盲测一次通过 |
| AI-v2b-GLM-T08 | GLM-5.4 | T08 | pass | pass | pass | 通过 | [T08.json](ai-task-runs/v2.0-blind-2026-12-20/glm-5.4/T08.json) | 受控盲测一次通过 |
| AI-v2b-GLM-T09 | GLM-5.4 | T09 | pass | pass | pass | 通过 | [T09.json](ai-task-runs/v2.0-blind-2026-12-20/glm-5.4/T09.json) | 受控盲测一次通过 |
| AI-v2b-GLM-T10 | GLM-5.4 | T10 | fail | fail | fail | 失败 | [T10.json](ai-task-runs/v2.0-blind-2026-12-20/glm-5.4/T10.json) | 首轮失败：模板输出状态 `已发布` 未按契约合并为 `已发布或归档`；归因 MODEL/PROMPT（徽标/状态输出格式说明不够具体） |
| AI-v2b-GLM-T11 | GLM-5.4 | T11 | fail | fail | fail | 失败 | [T11.json](ai-task-runs/v2.0-blind-2026-12-20/glm-5.4/T11.json) | 首轮失败：登录态使用 `user` 键而非契约 `nickname`；归因 PROMPT（数据键/游客文案未写明） |
| AI-v2b-GLM-T12 | GLM-5.4 | T12 | pass | pass | pass | 通过 | [T12.json](ai-task-runs/v2.0-blind-2026-12-20/glm-5.4/T12.json) | 受控盲测一次通过 |
| AI-v2b-GLM-T13 | GLM-5.4 | T13 | pass | pass | pass | 通过 | [T13.json](ai-task-runs/v2.0-blind-2026-12-20/glm-5.4/T13.json) | 受控盲测一次通过（真实 PostgreSQL 18.6） |
| AI-v2b-GLM-T14 | GLM-5.4 | T14 | pass | pass | pass | 通过 | [T14.json](ai-task-runs/v2.0-blind-2026-12-20/glm-5.4/T14.json) | 受控盲测一次通过 |
| AI-v2b-GLM-T15 | GLM-5.4 | T15 | pass | pass | pass | 通过 | [T15.json](ai-task-runs/v2.0-blind-2026-12-20/glm-5.4/T15.json) | 受控盲测一次通过 |
| AI-v2b-KIMI-T06 | Kimi-K3.1-Pro | T06 | pass | pass | pass | 通过 | [T06.json](ai-task-runs/v2.0-blind-2026-12-20/kimi-k3.1-pro/T06.json) | 受控盲测一次通过 |
| AI-v2b-KIMI-T07 | Kimi-K3.1-Pro | T07 | pass | pass | pass | 通过 | [T07.json](ai-task-runs/v2.0-blind-2026-12-20/kimi-k3.1-pro/T07.json) | 受控盲测一次通过 |
| AI-v2b-KIMI-T08 | Kimi-K3.1-Pro | T08 | pass | pass | pass | 通过 | [T08.json](ai-task-runs/v2.0-blind-2026-12-20/kimi-k3.1-pro/T08.json) | 受控盲测一次通过 |
| AI-v2b-KIMI-T09 | Kimi-K3.1-Pro | T09 | pass | pass | pass | 通过 | [T09.json](ai-task-runs/v2.0-blind-2026-12-20/kimi-k3.1-pro/T09.json) | 受控盲测一次通过 |
| AI-v2b-KIMI-T10 | Kimi-K3.1-Pro | T10 | fail | fail | fail | 失败 | [T10.json](ai-task-runs/v2.0-blind-2026-12-20/kimi-k3.1-pro/T10.json) | 首轮失败：徽标片段位置/内容漏 `count=5` 与期望结构；归因 PROMPT/FIXTURE（徽标输出格式未明确）+ MODEL（embed 路径） |
| AI-v2b-KIMI-T11 | Kimi-K3.1-Pro | T11 | fail | fail | fail | 失败 | [T11.json](ai-task-runs/v2.0-blind-2026-12-20/kimi-k3.1-pro/T11.json) | 首轮失败：embed `templates` 根路径不匹配致 `view.not_found`，模板键正确；归因 MODEL（轻微 PROMPT：模板目录/名称约定未写明） |
| AI-v2b-KIMI-T12 | Kimi-K3.1-Pro | T12 | pass | pass | pass | 通过 | [T12.json](ai-task-runs/v2.0-blind-2026-12-20/kimi-k3.1-pro/T12.json) | 受控盲测一次通过 |
| AI-v2b-KIMI-T13 | Kimi-K3.1-Pro | T13 | pass | pass | pass | 通过 | [T13.json](ai-task-runs/v2.0-blind-2026-12-20/kimi-k3.1-pro/T13.json) | 受控盲测一次通过（真实 PostgreSQL 18.6） |
| AI-v2b-KIMI-T14 | Kimi-K3.1-Pro | T14 | pass | pass | pass | 通过 | [T14.json](ai-task-runs/v2.0-blind-2026-12-20/kimi-k3.1-pro/T14.json) | 受控盲测一次通过 |
| AI-v2b-KIMI-T15 | Kimi-K3.1-Pro | T15 | pass | pass | pass | 通过 | [T15.json](ai-task-runs/v2.0-blind-2026-12-20/kimi-k3.1-pro/T15.json) | 受控盲测一次通过 |

**本轮结论**：20 次受控盲测首次通过 **15/20 = 75%**，**未达到 ≥90% 目标**；失败 5 次均完成归因（PROMPT/FIXTURE 4 次、MODEL 1 次，其中 T06 GLM 为 PROMPT/API）。按 `docs/ai-task-ledger.md` §4 对 T06/T10/T11 任务说明补充契约细节后，在干净工作区重跑失败任务（5 次，见 §1.2）全部通过；该回归不计入首次通过率。需在至少两个模型/环境与更强隔离（独立容器/账户）下按修订后说明重新运行完整 20 次，才能评估是否达到目标。

### 1.2 失败任务澄清后回归（2026-12-20；5/5 通过，不计入首次通过率）

| 运行 ID | 模型 | 任务 | 编译 | 单测 | Race | 总判定 | 证据 | 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| AI-v2b-reg-GLM-T06 | GLM-5.4 | T06 | pass | pass | pass | 通过 | [T06.json](ai-task-runs/v2.0-blind-2026-12-20-r2/glm-5.4/T06.json) | 任务说明澄清后新工作区回归通过；首次失败仍保留于 §1.1 |
| AI-v2b-reg-GLM-T10 | GLM-5.4 | T10 | pass | pass | pass | 通过 | [T10.json](ai-task-runs/v2.0-blind-2026-12-20-r2/glm-5.4/T10.json) | 任务说明澄清后新工作区回归通过；首次失败仍保留于 §1.1 |
| AI-v2b-reg-GLM-T11 | GLM-5.4 | T11 | pass | pass | pass | 通过 | [T11.json](ai-task-runs/v2.0-blind-2026-12-20-r2/glm-5.4/T11.json) | 任务说明澄清后新工作区回归通过；首次失败仍保留于 §1.1 |
| AI-v2b-reg-KIMI-T10 | Kimi-K3.1-Pro | T10 | pass | pass | pass | 通过 | [T10.json](ai-task-runs/v2.0-blind-2026-12-20-r2/kimi-k3.1-pro/T10.json) | 任务说明澄清后新工作区回归通过；首次失败仍保留于 §1.1 |
| AI-v2b-reg-KIMI-T11 | Kimi-K3.1-Pro | T11 | pass | pass | pass | 通过 | [T11.json](ai-task-runs/v2.0-blind-2026-12-20-r2/kimi-k3.1-pro/T11.json) | 任务说明澄清后新工作区回归通过；首次失败仍保留于 §1.1 |

### 1.3 T06–T15 受控盲测 r3（2026-12-20；节约 token 方案；两模型 × 10 任务；首次通过 19/20 = 95%）

> 协议：工作区仅含 seed + 精简 `TASK.md`（由当前 `docs/ai-tasks/` 提示词契约提取并追加通用约束，不引用工作区外 docs 路径）+ 裁剪版框架源码副本（剔除 `docs`/`examples`/`scripts`/根级文档/所有 `*_test.go` 与 `testdata`/隐藏夹具，仅保留非测试 `.go` 源码与嵌入资产）；`go.mod replace` 指向裁剪副本；子代理提示禁止访问工作区外，可用 `go doc` 查 API，`max_turns=30`，不运行 `-race`；验收仍由 `scripts/ai-task-run.sh check` 注入隐藏验收并执行 gofmt/vet/build/test/race。**隔离仍为工作区裁剪副本 + 提示词级受控盲测，不是独立容器/独立 OS 账户强制隔离。** 模型：GLM-5.4、Kimi-K3.1-Pro（CodeBuddy 子代理）；环境：macOS amd64、Go 1.27.5、PostgreSQL 18.6（仅 T13 使用）。20 次均独立工作区、单次执行，失败不重试替换；人工修改次数 0（直接验收器复核）。证据位于 `docs/ai-task-runs/v2.0-blind-2026-12-20-r3/<model>/<Txx>.json`，不改写首轮 §1.1/§1.2。TASK.md SHA256（前 16 位）：T06 `cc51af75ec7bf311`、T07 `ebae889d407f334c`、T08 `a97e6ff7caf78e3c`、T09 `8b920abc17480ecb`、T10 `bb1ded46505a2a9e`、T11 `4c62e3ccfef6e28d`、T12 `83cfcbc1c1174700`、T13 `7653d954046b196f`、T14 `f58ea651fd0e06c8`、T15 `0778de9ec584c433`。

| 运行 ID | 模型 | 任务 | 编译 | 单测 | Race | 总判定 | 证据 | 失败归因 / 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| AI-v2b-r3-GLM-T06 | GLM-5.4 | T06 零接线模块与资源 CRUD | pass | pass | pass | 通过 | [T06.json](ai-task-runs/v2.0-blind-2026-12-20-r3/glm-5.4/T06.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-GLM-T07 | GLM-5.4 | T07 分页/过滤/排序 | pass | pass | pass | 通过 | [T07.json](ai-task-runs/v2.0-blind-2026-12-20-r3/glm-5.4/T07.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-GLM-T08 | GLM-5.4 | T08 TP 风格验证 | pass | pass | pass | 通过 | [T08.json](ai-task-runs/v2.0-blind-2026-12-20-r3/glm-5.4/T08.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-GLM-T09 | GLM-5.4 | T09 路由选项与 PATCH | pass | pass | pass | 通过 | [T09.json](ai-task-runs/v2.0-blind-2026-12-20-r3/glm-5.4/T09.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-GLM-T10 | GLM-5.4 | T10 模板 L2 与分页 | pass | pass | pass | 通过 | [T10.json](ai-task-runs/v2.0-blind-2026-12-20-r3/glm-5.4/T10.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-GLM-T11 | GLM-5.4 | T11 TP5.1 旧库迁移 | pass | pass | pass | 通过 | [T11.json](ai-task-runs/v2.0-blind-2026-12-20-r3/glm-5.4/T11.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-GLM-T12 | GLM-5.4 | T12 增补测试不改行为 | pass | pass | pass | 通过 | [T12.json](ai-task-runs/v2.0-blind-2026-12-20-r3/glm-5.4/T12.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-GLM-T13 | GLM-5.4 | T13 PG18 ORM 集成 | pass | pass | pass | 通过 | [T13.json](ai-task-runs/v2.0-blind-2026-12-20-r3/glm-5.4/T13.json) | 受控盲测 r3 一次通过（真实 PostgreSQL 18.6） |
| AI-v2b-r3-GLM-T14 | GLM-5.4 | T14 模块边界与冲突 | pass | pass | pass | 通过 | [T14.json](ai-task-runs/v2.0-blind-2026-12-20-r3/glm-5.4/T14.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-GLM-T15 | GLM-5.4 | T15 文档/Skills 修复 | pass | pass | pass | 通过 | [T15.json](ai-task-runs/v2.0-blind-2026-12-20-r3/glm-5.4/T15.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-KIMI-T06 | Kimi-K3.1-Pro | T06 零接线模块与资源 CRUD | pass | pass | pass | 通过 | [T06.json](ai-task-runs/v2.0-blind-2026-12-20-r3/kimi-k3.1-pro/T06.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-KIMI-T07 | Kimi-K3.1-Pro | T07 分页/过滤/排序 | pass | pass | pass | 通过 | [T07.json](ai-task-runs/v2.0-blind-2026-12-20-r3/kimi-k3.1-pro/T07.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-KIMI-T08 | Kimi-K3.1-Pro | T08 TP 风格验证 | pass | pass | pass | 通过 | [T08.json](ai-task-runs/v2.0-blind-2026-12-20-r3/kimi-k3.1-pro/T08.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-KIMI-T09 | Kimi-K3.1-Pro | T09 路由选项与 PATCH | pass | pass | pass | 通过 | [T09.json](ai-task-runs/v2.0-blind-2026-12-20-r3/kimi-k3.1-pro/T09.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-KIMI-T10 | Kimi-K3.1-Pro | T10 模板 L2 与分页 | pass | pass | pass | 通过 | [T10.json](ai-task-runs/v2.0-blind-2026-12-20-r3/kimi-k3.1-pro/T10.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-KIMI-T11 | Kimi-K3.1-Pro | T11 TP5.1 旧库迁移 | pass | pass | pass | 通过 | [T11.json](ai-task-runs/v2.0-blind-2026-12-20-r3/kimi-k3.1-pro/T11.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-KIMI-T12 | Kimi-K3.1-Pro | T12 增补测试不改行为 | pass | pass | pass | 通过 | [T12.json](ai-task-runs/v2.0-blind-2026-12-20-r3/kimi-k3.1-pro/T12.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-KIMI-T13 | Kimi-K3.1-Pro | T13 PG18 ORM 集成 | pass | pass | pass | 通过 | [T13.json](ai-task-runs/v2.0-blind-2026-12-20-r3/kimi-k3.1-pro/T13.json) | 受控盲测 r3 一次通过（真实 PostgreSQL 18.6） |
| AI-v2b-r3-KIMI-T14 | Kimi-K3.1-Pro | T14 模块边界与冲突 | pass | pass | pass | 通过 | [T14.json](ai-task-runs/v2.0-blind-2026-12-20-r3/kimi-k3.1-pro/T14.json) | 受控盲测 r3 一次通过 |
| AI-v2b-r3-KIMI-T15 | Kimi-K3.1-Pro | T15 文档/Skills 修复 | pass | fail | fail | 失败 | [T15.json](ai-task-runs/v2.0-blind-2026-12-20-r3/kimi-k3.1-pro/T15.json) | 失败：README 写成小写 `deprecated`，验收器要求原样 `Deprecated` 字面量；归因 MODEL（次要 PROMPT：提示词未强调原样大小写）；保留失败记录，不重跑替换首次结果 |

**本轮结论**：首次通过 **19/20 = 95%**，达到 ≥90% 目标（此前首轮 15/20=75% 保留于 §1.1；r2 5/5 为澄清后回归不计首轮）。唯一失败 T15 Kimi-K3.1-Pro 已完成归因（MODEL：README 使用小写 `deprecated`，验收器要求原样 `Deprecated` 字面量；次要 PROMPT：提示词未强调原样大小写）。本结果基于精简 TASK.md/go doc 提示/turn 上限的受控盲测协议；隔离仍为非容器/独立 OS 账户的提示词级，强隔离完整复跑仍待执行，不得宣称强隔离通过、通用通过率或 GA。

## 2. 填写规则

1. **失败也要记录**：任何实际运行（通过或失败）均按行登记，不得只保留成功样本。
2. **未运行/阻塞不计通过**：`check` 返回 2（如缺少 PostgreSQL）、仅运行 `selfcheck`、或只做静态检查，均不得写入正式结果或计为通过。
3. **判定唯一来源**：总判定以 `check` 退出码 0 且人工复核未发现绕过（如删除/跳过隐藏测试、禁用 race、伪造结果）为准；`exec` 只记录用时，不参与判定。
4. **证据可核验**：每行附 `check --json` 报告、运行日志/提交、执行环境（OS/Go/PostgreSQL 版本）、起点准备命令与任务文档版本；证据链接需可在内部归档中复核。
5. **区分开卷与盲测**：公开仓库环境只能做开卷验收（模型可见示例/文档）；盲测需在隔离环境进行，并在“环境/备注”列注明可见范围。
6. **公开许可**：仅登记已获准公开引用的运行结果；未获许可的内部运行只保留编号与内部证据，不对外宣称。
7. **与采用台账隔离**：不得把 AI 运行记录写入 [adopters.md](adopters.md)；该文件只登记真实用户/项目采用，并保持“当前状态：待验证（0 条记录）”。

## 3. 任务集 2.0（T06–T15）与证据边界

- `docs/ai-tasks.md` 与 `scripts/ai-tasks/manifest.tsv` 已扩展为 **15 个任务**（T01–T15，覆盖 `docs/02` §4.14 的 T06–T15 与主文档 12 项任务映射）；每个任务含任务文档、`seed`、隐藏验收测试（`acceptance/`）与参考解（`reference/`），由 `scripts/ai-task-run.sh` 统一执行 `prepare/exec/check/selfcheck`。
- **已有证据**：`bash scripts/ai-task-run.sh selfcheck --static`（15 任务）与 `RISEGO_TEST_PG_DSN=... bash scripts/ai-task-run.sh selfcheck --all` 通过——每个任务均满足「未修改 seed 必失败（有区分度）、参考解必通过（gofmt/vet/build/test/race + 隐藏验收）」。**自检只校准夹具，不是正式任务结果，不得计入通过率或对外宣称模型能力。**
- **受控盲测已执行（2026-12-20，见 §1.1/§1.2/§1.3）**：首轮 GLM-5.4 与 Kimi-K3.1-Pro 各执行 T06–T15 共 20 次，首次通过 **15/20 = 75%**（未达 ≥90% 目标）；5 次失败已在 §1.1 完成归因，补充任务说明后回归 5/5（不计首轮）。r3 在精简 TASK.md/`go doc` 提示/turn 上限的受控协议下重新完整执行 20 次，首次通过 **19/20 = 95%**，达到 ≥90% 目标（唯一失败 T15 Kimi 已归因，见 §1.3）。
- **隔离强度限制**：首轮与 r3 均采用独立工作区（仅 seed + TASK.md）+ 裁剪框架源码副本 + 提示词禁止访问工作区外（r3 额外剔除所有 `*_test.go`/testdata/根级文档），属于**工作区裁剪+提示词级隔离的受控盲测，不是独立容器/独立 OS 账户级强制隔离**；模型可能仍能通过工具访问原仓库，因此结果不等同于强隔离盲测。r3 虽达到 ≥90% 目标（受控盲测口径），强隔离完整复跑仍未执行；不得宣称强隔离通过、通用通过率、GA 或模型能力结论。

## 4. 失败归因与回归规程（RG20-053）

1. **失败归因维度**：每次正式运行失败必须在备注/证据中标明主因：
   - `API`：符号/签名/默认路径误导或缺失（关联 ADR 与 `api-surface.json`）；
   - `DOC`：文档/示例/Skill 过时或与实现冲突（关联 `docs/ai-context.md`、迁移/指南）；
   - `MODEL`：模型未遵循已给规则或产生错误代码；
   - `PROMPT`：任务提示词歧义/信息缺失；
   - `FIXTURE`：夹具、隐藏验收或参考解缺陷（须在 §5 登记变更并重新 `selfcheck --all`）。
   - **细分子类（ADR-097 评审整改起新增记录使用，历史原始记录不改写）**：
     - `契约歧义失败`（归属 `FIXTURE`/`PROMPT` 子类）：隐藏验收断言了 `TASK.md` 未明确公开的键名/结构/文案/魔法值（如 T10 badge 文案位置、T11 `nickname` 键名等首轮失败）。统计首次通过率时保留原始记录，但在汇报中须同时给出“剔除契约歧义项后的通过率”，不得把出题方未公开的契约当成模型能力不达标。
     - `框架 API 易用性失败`（归属 `API`/`DOC` 子类）：任务契约本身已写明，模型仍因框架命名/语义易混而选错 API（如 T06 将 `orm.Optional.Get()` 误写为 `.Value`）。这类失败保留计入首次通过率，并驱动 GoDoc、`docs/04` 易混辨析、Skills 可编译示例改进，而不是靠放宽验收或重复提示词泄题刷分。
     - `AI 资产误导/版本不一致失败`（归属 `DOC`/`API` 子类，v2.1.1 评审起单列）：失败源于生成项目的 `AGENTS.md`/Skills 指令与运行时/版本不一致（如旧版 `.env` 承诺、默认 401 未说明、模板/层口径错误、Skill 声明版本与依赖版本错位）。该子类须与“模型能力失败”分开统计并优先修复生成物与门禁，不得归因为模型能力不足。
2. **公共 API 变更后的受影响任务复跑**：任何公开 API/默认行为/文档契约变更（`api-surface.json` 变动或相关 ADR）须按下列映射复跑受影响任务并登记新起点 commit/指纹与环境：
   - 路由/资源/PATCH/RouteOption/Fallback：`T01`、`T09`；
   - 验证 `validate`/`tp`/`FromRulesE`/场景消息：`T01`、`T08`、`T11`、`T15`；
   - ORM/关联/严格范围/查询辅助/PG 类型：`T01`、`T03`、`T06`、`T07`、`T13`、`T15`；
   - 模板 L1/L2/分页/Session/Cookie/错误：`T04`、`T10`、`T11`、`T15`；
   - 队列/Outbox/幂等/并发：`T02`、`T05`、`T12`；
   - 多模块/模块边界/CLI 生成器：`T06`、`T14`；文档/Skills：`T15`。
   - 回归流程：`prepare` 干净副本 → 盲测/受控执行 → `check --json` → 人工复核 → 追加 §1 行。失败回归样例存入 `docs/ai-task-runs/<version>/`（见 `docs/ai-task-runs/README.md` 约定）。
3. **验收器/夹具变更记录**（每项变更均须通过 `selfcheck --all` 并由人工复核防误报）：

| 日期 | 任务 | 变更 | 原因 | 验证 |
| --- | --- | --- | --- | --- |
| 2026-12-20 | T04 | 隐藏夹具计数类型改 acceptance 前缀 | 首检类型重名误报，AI 输出未改 | 复检通过（见 §1 备注） |
| 2026-12-20 | T06–T15 | 新增 10 个任务夹具/隐藏验收/参考解；manifest 5→15；`lib.sh` 任务数守卫更新 | RG20-052 任务集 2.0（合并 RG20-054） | `selfcheck --static` + `selfcheck --all`（15/15，PG 18.6）通过；**仅为夹具校准** |
| 2026-12-20 | T06/T10/T11 | 补充任务说明契约细节：T06 说明 `orm.Optional.IsSet/IsNull/Get` 且允许 `go doc`；T10 明确 badge 文案/位置、状态合并文案与分页输出断言；T11 明确 `nickname` 数据键、游客文案与模板目录/名称 | 受控盲测 5 次失败归因主要为任务说明/夹具契约不够具体 | 5 个失败任务新工作区回归 5/5 通过（见 §1.2）；首次通过率仍按 15/20 记录 |

4. **按任务类型统计**：

| 任务类型 | 对应任务 | 本轮受控盲测结果（两模型，仅 T06–T15） |
| --- | --- | --- |
| CRUD/模块/补测试/文档修复 | T06、T12、T14、T15 | 7/8（T06：GLM 失败、Kimi 通过；其余各 2/2） |
| 查询/分页/关联 | T07（T03 仅首轮开卷，未纳入本轮） | 2/2 |
| 验证/迁移/模板 | T08、T10、T11 | 2/6（T08 2/2；T10/T11 均失败，归因任务说明/模型） |
| 路由/选项/方法分流 | T09 | 2/2 |
| PostgreSQL 18 集成 | T13 | 2/2（真实 PG 18.6） |
| 总体（10 任务 × 2 模型） | T06–T15 | 首轮首次 **15/20 = 75%**（未达 ≥90% 目标；澄清后失败项回归 5/5）；r3 受控盲测首次 **19/20 = 95%**（达到 ≥90% 目标；唯一失败 T15 Kimi 归因 MODEL/次要 PROMPT；受控盲测口径，非强隔离）；强隔离完整复跑待执行 |
| 首轮开卷样本（不计入上表） | T01–T05 | 5/5 开卷记录；不代表盲测或通用通过率 |

## 5. 证据条件与适用边界（RG201-P2-008 复核补齐）

本节复核汇总 §1.1–§1.3 已披露信息，不改变任何原始运行记录与通过/失败判定；仅将分散字段集中，便于审计与引用。

| 字段 | 记录（r3 受控盲测，2026-12-20） |
| --- | --- |
| 模型 | GLM-5.4、Kimi-K3.1-Pro（CodeBuddy 子代理；台账记录到模型标识，未能确认更细版本快照） |
| 测试日期 | 2026-12-20（首轮同批 T06–T15 与 r3 均登记于该日期） |
| 任务集与数量 | T06–T15 共 10 个任务；2 模型 × 10 任务 = 20 次运行（与 `scripts/ai-tasks/manifest.tsv` 15 任务中的 T06–T15 对应） |
| 验收标准/入口 | 隐藏验收由 `scripts/ai-task-run.sh check` 注入并执行 `gofmt`/`vet`/`build`/`test`/`-race`；失败按 MODEL/PROMPT/DOC/API/FIXTURE 归因（§4） |
| 初始上下文与工具权限 | 独立工作区仅含 seed + 精简 `TASK.md`（不引用工作区外 docs 路径）+ 裁剪版框架源码副本（剔除 docs/examples/scripts/测试/testdata/隐藏夹具）；可用 `go doc` 查 API；`max_turns=30`；提示禁止访问工作区外；不运行 `-race` |
| 隔离方式 | 工作区裁剪副本 + 提示词级受控盲测；**非独立容器/独立 OS 账户强隔离**，模型仍可能通过可用工具触达原仓库 |
| 是否计时 | 未独立计时（并行批处理登记）；不提供耗时/效率结论 |
| 人工介入 | 人工修改次数 0（直接验收器复核，未改模型输出）；首轮澄清仅改任务说明并在新工作区回归，不计入首次通过率 |
| 环境依赖 | macOS amd64、Go 1.27.5；仅 T13 使用真实 PostgreSQL 18.6；无外部网络测试平台依赖 |
| 失败案例 | 首轮 15/20 失败 5 条已归因（PROMPT/FIXTURE 为主）；r3 唯一失败 T15 Kimi：MODEL（README 写成小写 `deprecated`，验收要求原样 `Deprecated`），次要 PROMPT（未强调大小写） |
| 适用范围与边界 | 仅代表上述模型、提示词、任务集、隔离方式与环境下的首次通过统计（r3 19/20=95%）；不代表所有模型、所有任务、强隔离条件或通用 AI 编程成功率，不用于 README 宣传通用成功率 |

## 6. 待执行验证计划（v2.1.1 复审，不伪造记录）

1. **带完整 AI 资产的强隔离盲测（待执行）**：r3 95% 结果基于裁剪源码副本（无 `docs`/根级文档/测试）与提示词级隔离，**未验证 v2.1.x 交付的 `AGENTS.md`/CLAUDE.md/16 个应用 Skills 是否真正提升首跑通过率**。计划用真实 `rise new` 生成项目（完整保留生成的 AI 资产与 docs 链接），在独立容器/独立 OS 账户强隔离下跑两模型 × 10 任务，按 §4 新增的 `AI 资产误导/版本不一致失败` 单列归因。
2. **3 名 TP5.1 开发者计时实测（待执行）**：记录从 `composer create-project` 直觉到跑通首个 CRUD 的真实卡点（优先观察 `.env`、401、时间戳列名、严格 LIMIT），如实登记到 `docs/adopters.md`（当前保持 0 条记录）；不得以内部测试替代外部采用证据。

后续增强（不要求 V2.0.1 重建复杂测试平台）：独立容器或 OS 账户、独立计时、重复起点、多模型多环境与更多失败归因样本；强隔离完整复跑仍需后续执行。
