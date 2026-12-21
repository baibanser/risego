# 第 19 章 附录：API 速查、TP5.1 对照总表、FAQ、术语

本附录是查阅页而不是教程：先给稳定 API 的定位方式，再把 19 章主题与 TP5.1 入口逐行对照，最后收集迁移中最常见的疑问与术语。凡本页与 `docs/01`–`docs/06`、采纳的 ADR 或 `api-surface.json` 冲突，以后者为准；本页只做导航与摘要，不定义新能力。

## 本章解决什么

- 在不确定某个入口是否稳定时，找到机器事实源与权威文档位置。
- 用一张表回看从第 1 章到第 19 章的主题、TP5.1 对应入口与主要差异。
- 快速回答「为什么没有门面」「旧表时间戳怎么办」「任务重复执行怎么办」等迁移高频问题。
- 统一术语，避免把 TP5.1 的「模型」「验证器」「门面」直接套到 RiseGo 的同名概念上。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 查 API | 看云文档 + 框架源码 | `api-surface.json` 与 `docs/reference/README.md` | 公开导出符号的机器事实源在仓库根 |
| 查用法 | 手动翻控制器示例 | 本手册各章 + `docs/guides/README.md` | 教程与规范分离，规范优先 |
| 示例可运行性 | 文档片段通常不可直接跑 | `go` 代码块由 doctest 严格编译 | 说明性片段用 `text`，不伪装成可执行代码 |
| 概念命名 | 门面/基类控制器/模型魔术方法 | Handler / Context / Repository / Builder | 名称相近但语义不同，见「术语」 |
| 版本与兼容 | 升级看发行说明 | `CHANGELOG.md` + `docs/migration/README.md` | 弃用入口集中列在迁移总览 |
| 问题定位 | `Log::record` + 调试面板 | request_id、错误包络、metrics/trace | 参见第 12、18 章 |

TP5.1 的查询入口通常是一个门面方法，查文档主要为了确认参数顺序；RiseGo 的入口在 API surface 中有明确签名，查文档更多是为了确认默认行为与边界。

```php
<?php
use think\Db;

// 迁移前：从门面方法反推行为，超时、字段、软删规则都靠约定
$list = Db::name('user')->where('status', 1)->order('id', 'desc')->select();
```

## RiseGo 用法

### API 速查

下表按领域给出推荐入口与权威文档；具体签名以 `api-surface.json` 为准。

| 领域 | 稳定入口（摘要） | 权威文档 |
| --- | --- | --- |
| 应用与配置 | `risego.New`、`Routes`、`config.Load[T]` | [架构设计](../02-总体架构设计规范.md)、[AI 上下文](../ai-context.md) |
| 路由与资源 | `Router.Get/Post/...`、`Group`、`Resource`、`Use`/`Where`/`RouteName` | [API 设计](../03-API设计规范.md) |
| 请求与响应 | `ctx.Bind(&dto)`、强类型读取器、`ctx.JSON`、错误包络 | [API 设计](../03-API设计规范.md) |
| 错误 | `*errs.Error`、`errors.Is`、`errs.WithStatus` | [错误模型](../06-错误模型与错误码规范.md) |
| 验证 | `validate:"..."`、`tp:"..."` + `FromRulesE`、实例 `Validator` | [API 设计](../03-API设计规范.md) |
| 数据库与 ORM | `Repository[T]`、`Builder[T]`、`database.QueryBuilder`、`Transaction` | [数据库与 ORM](../04-数据库与ORM设计规范.md) |
| 模板与分页 | `ctx.View`、`WithViewConfig`、`paginate.Links` | [模板参考](../template/README.md) |
| 缓存、Session、Cookie | `cache.Store`、`ctx.Session()`、`ctx.SetCookie/ClearCookie` | [按任务指南](../guides/README.md) |
| 认证与授权 | `auth.NewHS256`、`middleware.TokenAuth`、`auth/rbac` | [安全清单](../security-checklist.md) |
| 队列、调度、幂等 | `queue.DispatchTx`、`queue.DispatchDB`、`idempotency.RunTx` | [队列契约](../queue-contract.md)、[幂等规范](../idempotency.md) |
| 可观测性 | `metrics.New`、`middleware.Metrics/Trace`、`audit` | [可观测性](../observability.md) |
| 发布与门禁 | `rise doctor`、`scripts/release-check.sh`、`scripts/coverage-check.sh` | [发布清单](../release-checklist.md) |

公开 API 清单可以本地重新生成并比对，避免凭记忆判断某个符号是否稳定。

```bash
go run ./internal/apisurface . api-surface.json
go run ./internal/apisurface storage/s3 storage/s3/api-surface.json
go run ./internal/doctest -strict ./docs ./examples ./README.md .agents/skills
```

`api-surface.json` 按包记录 `types`、`funcs`、`methods`、`consts` 与 `signatures`。下面是 `auth/mfa` 条目的节选（非完整内容）：

```json
{
  "package": "auth/mfa",
  "types": ["Config", "MemoryReplayGuard", "ReplayGuard"],
  "funcs": ["GenerateSecret", "HOTP", "NewMemoryReplayGuard", "ProvisioningURI", "TOTP", "Validate"]
}
```

配置入口是类型化加载：YAML 提供基线，环境变量覆盖，`config:"required"` 参与启动期校验。

```go
package main

import "github.com/baibanser/risego/v2/config"

type AppConfig struct {
	Addr string `yaml:"addr" config:"required"`
	Debug bool   `yaml:"debug"`
}

func loadConfig() (AppConfig, error) {
	return config.Load[AppConfig]("app")
}

func main() {}
```

```yaml
# config/app.yaml：字段名/标签决定 YAML 键，未知字段启动失败
addr: ":8080"
debug: false
```

### TP5.1 对照总表（19 章）

「RiseGo 入口」列给出可继续阅读的相对路径；章号对应本手册目录，正文文件由各章维护者落盘。

| 主题（章） | TP5.1 入口 | RiseGo 入口 | 主要差异 |
| --- | --- | --- | --- |
| 序言（第 1 章） | 看云文档首页、`application/` 约定 | [序言](index.md)、[迁移总览](../migration/README.md) | 从隐式约定转为显式装配与默认路径 |
| 基础（第 2 章） | `config/app.php`、入口文件 | [基础](01-basics.md)、[快速开始](../quickstart.md) | `rise new` 默认 minimal，`config.Load[T]` + `RISEGO_*` |
| 架构（第 3 章） | module/controller 自动调度 | [架构](02-architecture.md)、[架构设计](../02-总体架构设计规范.md) | Core/Optional/Professional 分层，模板不 import 可选包 |
| 路由（第 4 章） | `route.php`、`:id` 变量规则 | [路由](03-routing.md)、[API 设计](../03-API设计规范.md) | 显式注册；`{id}` + `Where`；`RouteOption` 与 `Fallback` |
| 控制器（第 5 章） | 继承 `Controller` | [控制器](04-controller.md)、[API 设计](../03-API设计规范.md) | 普通结构体 Handler `func(ctx *risego.Context) error` |
| 请求（第 6 章） | `Request::param()`、`input()` | [请求](05-request.md)、[API 设计](../03-API设计规范.md) | `Bind(&dto)` + DTO 标签；强类型读取器 |
| 响应（第 7 章） | `json()`、`view()` | [响应](06-response.md)、[错误模型](../06-错误模型与错误码规范.md) | 统一 JSON 包络由 `errs` 产生，错误用 `errors.Is` |
| 数据库（第 8 章） | `Db::name()`、`Db::query()` | [数据库](07-database.md)、[数据库与 ORM](../04-数据库与ORM设计规范.md) | 全参数化；顶层读须 `Limit/Page/NoLimit`；仅 PostgreSQL |
| 模型（第 9 章） | `Model` + 获取器/修改器 | [数据库与 ORM](../04-数据库与ORM设计规范.md) | `Repository[T]` + `Builder[T]`；领域行为写普通方法 |
| 视图（第 10 章） | `View::assign/fetch` | [模板参考](../template/README.md) | `ctx.View` + `WithViewConfig`；`WithTemplates` 已弃用 |
| 模板（第 11 章） | `{volist}`、`{raw}`、`{php}` | [模板参考](../template/README.md) | L2 受限子集 + 自动转义；无通用 `template.HTML` 直通 |
| 错误和日志（第 12 章） | `Exception`、`Log::record` | [错误模型](../06-错误模型与错误码规范.md)、[可观测性](../observability.md) | `*errs.Error` + 错误码；日志不含请求体与参数值 |
| 调试（第 13 章） | Trace、调试面板 | [调试](12-debug.md)、[可观测性](../observability.md) | request_id、脱敏 `/readyz`、开发错误页全量转义 |
| 验证（第 14 章） | `Validate` 类 + 场景/消息 | [验证](13-validation.md)、[API 设计](../03-API设计规范.md) | `validate` 标签主路径；`tp` + `FromRulesE`；不可变 `RuleSet` |
| 杂项（第 15 章） | Cache/Session/Cookie 门面、分页 | [按任务指南](../guides/README.md) | 显式注入；安全 Cookie 默认；`paginate.Links` 受信函数 |
| 命令行（第 16 章） | `think` 命令 | [AI 上下文](../ai-context.md) | `rise make:module/resource/...`；`--auth=required` 默认 |
| 扩展库（第 17 章） | `composer require` | [架构边界](../architecture-boundaries.md) | 分层准入；可选包需显式装配；插件仍属实验性 |
| 安全和性能（第 18 章） | 配置 + 手写中间件 + 临时压测 | [安全和性能](17-security-performance.md) | 显式安全默认、S01–S20 门禁、可复现基准与棘轮 |
| 附录（第 19 章） | 看云文档与框架源码 | [附录](18-appendix.md)、[参考总览](../reference/README.md) | API 事实源为 `api-surface.json`；规范优先于教程 |

### FAQ

**为什么没有 `Facade`、基类控制器或模型魔术方法？**
RiseGo 的设计前提是显式依赖与静态可检查：依赖经构造函数或 bootstrap 注入，Handler 签名固定，领域行为写普通方法。迁移指南第 0 节列出了保留与放弃的对照，见 [TP5.1 → RiseGo](../migration/tp51-to-risego.md)。

**为什么查询构建期就报 `invalid_argument`？**
默认严格范围要求顶层读显式声明 `Limit/Page/NoLimit`。这是为了避免静默的 `LIMIT 0` 语义；无限读取必须显式调用 `NoLimit()`。1.x 兼容开关只恢复 `LIMIT 0`，不是无限查询。

**旧库的 `create_time/update_time/delete_time` 怎么办？**
在每个仓储构造时显式传 `orm.WithTP51Timestamps[T]()`，DDL 用 `schema.TP51TimestampsTZ(t)`，生成器用 `--timestamps=tp51`。不能与显式时间戳列选项在同一个 `orm.New` 混用。

**模板里的 `{php}`、`raw` 报错怎么迁？**
改为 L2 子集与 `present/notpresent/empty/notempty`；数据存在性不要用 `{defined}`（它检查 PHP 常量）。分页 HTML 由 `paginate.Links` 生成并经应用层注册为受信函数。

**PUT 和 PATCH 分别对应什么？**
PUT 用 `UpdateFields` 做完整更新；PATCH 用 `orm.Optional[T]` + `orm.PatchOf` + `UpdatePatch`，缺键不改、空补丁 422，更新与回查在同一事务中。

**队列任务重复执行是不是缺陷？**
不是。队列是至少一次投递；Handler 必须幂等。关键事件用 `queue.DispatchTx` 与业务写同事务，HTTP 写接口用 `idempotency.RunTx/RunTx`。详见 [幂等规范](../idempotency.md)。

**多实例部署有哪些单实例组件要替换？**
`rbac.NewStoreWithCache`、`mfa.MemoryReplayGuard`、`oidc.MemoryStateStore` 都只在单实例有效；多实例分别改用实时查库的 `NewStore`、共享 `ReplayGuard`、共享 `StateStore`。JWT 的 `jti` 吊销需要业务提供共享源。

**文档里的 `go` 代码块为什么带 `package`？**
因为 `go run ./internal/doctest -strict` 会编译这些代码块；说明性片段使用 `text` 标注，避免把不可运行内容伪装成示例。这既是文档门禁，也是能力证据要求（见 [AI 上下文](../ai-context.md)）。

### 术语

| 术语 | 含义 | 对照/相关 |
| --- | --- | --- |
| Handler | `func(ctx *risego.Context) error`，最小处理单元 | 相当于 TP5.1 的控制器方法，但不继承基类 |
| Context | 每请求新建的请求/响应上下文，可取 `Session`、`Cookie` 等 | 不是全局 `Request` 门面 |
| RouteOption | `Use`/`Where`/`RouteName` 等路由级选项 | 执行顺序：全局 → 分组 → 路由选项 → Handler |
| Repository / Builder | 泛型仓储与查询构建器 | 取代 `Db::name` 与 Model 魔术查询 |
| Tx | `*database.Tx`，显式事务句柄 | 事务闭包内必须用 `tx` 重建仓储/执行器 |
| ScopeWhere | 把用户条件整体加括号后 AND 租户条件 | `WhereOr` 无法绕过租户隔离 |
| fail-closed | 缺少租户/非法租户时拒绝执行而非放行 | 跨租户读 0 行即 `ErrNotFound`，跨租户写 403 |
| Preload | 按声明关系批量 IN 加载关联 | 避免 N+1；`Load*` 仅作降级逃生口 |
| NoLimit | 唯一显式的无限读取开关 | 顶层读默认必须声明范围 |
| `*errs.Error` | 框架统一错误类型，带错误码与状态码 | 判定用 `errors.Is`，禁止字符串比较 |
| Principal | 已认证主体，含 `Extra` claim | 来自 `TokenAuth` 验签，不是业务 `SetUser` |
| jti / JWKS | Token 唯一标识 / OIDC 签名公钥集合 | 吊销需回调；JWKS 有缓存与冷却 |
| ReplayGuard / StateStore | MFA 重放防护 / OIDC 登录状态存储 | 多实例需共享实现 |
| Outbox | 业务写与持久任务同事务提交的模式 | `queue.DispatchTx` |
| idempotency scope | `(scope, key)` 复合幂等键 | 用 `tenant.Scope` 做租户隔离 |
| L1 / L2 模板 | 受限标签子集与扩展子集 | 无 `{php}`、任意表达式、`raw`/`html` |
| 棘轮 | 覆盖率/基准基线只升不降的门禁 | 见 [覆盖率](../coverage.md)、[性能基准](../performance.md) |
| doctest | 编译文档中 `go` 代码块的严格检查 | 见 [AI 上下文](../ai-context.md) |
| api-surface | 公开稳定 API 的机器事实源 | `api-surface.json`，变更须评审与同步 |

## 与 TP5.1 的关键差异

!!! warning "迁移注意"
    - 本表的「TP5.1 入口」只用于定位迁移起点，不代表 RiseGo 存在同名或同语义的入口；同名概念请逐条核对「术语」。
    - 章节链接用于阅读顺序，不替代规范。发生冲突时按下面顺序裁决：

    ```text
    docs/01–06 与已采纳 ADR  >  api-surface.json  >  docs/reference 与各契约页
      >  docs/quickstart / guides / 本手册  >  README / llms.txt / Skills
    ```

    - 任何「已支持」「内置」的说法都应能在实现与测试中找到证据；找不到时按未实现处理，不要写进生产方案。
    - 弃用入口（`WithTemplates`、`FromRules`、`ctx.Input/All/Only/Except`、`Load*`、`rbac.NewStoreWithCache` 等）只用于旧代码迁移，集中清单见 [迁移与弃用](../migration/README.md)。

## 常见错误与排查

| 现象 | 常见原因 | 处理 |
| --- | --- | --- |
| 按记忆调用的符号不存在 | 符号已弃用、改名或从未公开 | 用 `api-surface.json` 与 `internal/apisurface` 核对，再查迁移总览 |
| 文档链接在 CI 失败 | 相对路径写错或目标文件未落盘 | 从 `docs/manual/` 起算路径；本地做静态链接检查 |
| `go` 代码块编译失败 | 缺少 `package` 声明、导入路径或签名过时 | 按 doctest 报错修正；说明性内容改用 `text` |
| 教程与规范写法不一致 | 教程是操作指引，规范定义默认行为 | 以 `docs/01`–`docs/06` 和 ADR 为准，并回修教程 |
| 把 TP5.1 概念直接套用 | 「模型」「验证器」「门面」语义不同 | 对照本页术语表与迁移指南第 0 节 |
| 升级后行为变化找不到说明 | 未读「升级说明」段落 | 查 `CHANGELOG.md` 对应版本；有意识地 BREAKING 必附 ADR |
| 示例在 minimal 模板下 404 | 示例依赖 api/web/admin 模板装配的设施 | 按示例 README 选择模板，或显式补齐中间件/路由 |

## 相关章节

- [第 1 章 序言](index.md)
- [第 2 章 基础](01-basics.md)
- [第 18 章 安全和性能](17-security-performance.md)
- [参考手册索引](../reference/README.md)
- [迁移与弃用总览](../migration/README.md)
- [TP5.1 → RiseGo 迁移指南](../migration/tp51-to-risego.md)
- [AI 项目上下文](../ai-context.md)
