# 第 16 章 命令行

RiseGo 有两套彼此分离的命令行入口：全局脚手架 `rise`（`cmd/rise`）负责生成项目与代码，应用二进制的内置子命令（`cli` 包）负责运行服务、迁移、队列、调度与环境检查。前者在开发机安装一次，后者随每个应用编译。生成物只改自己的文件和标记区，不做运行时扫描或自动发现。

## 本章解决什么

- 用 `rise new` 生成分层 Starter，并用 `make:*` 生成器增量扩展模块与资源。
- 用 `cli.Options` 在 bootstrap 显式注入组件，决定哪些内置子命令可用。
- 用 `make:command` / `make:middleware` 生成应用专有命令与中间件骨架。
- 区分脚手架命令与应用命令，避免把全局生成器塞进生产二进制。
- 用 `doctor` 与 `config:check` 做部署前体检，并识别生成器的冲突与回滚行为。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 命令入口 | `php think` 单入口 | 全局 `rise` + 应用二进制 `./app` | 脚手架与运行时命令分离 |
| 自定义命令 | `think\console\Command` 子类 | `cobra.Command` + `cli.Options.Commands` | 显式注册，无目录扫描 |
| 生成器 | 无内置 CRUD 生成器 | `rise make:module` / `make:resource` / `make:command` / `make:middleware` | 只维护自有文件与标记区 |
| 模块接线 | 自动加载模块目录 | `module.go` + `bootstrap/modules_gen.go` 显式标记区 | 不修改 `bootstrap/app.go` 或根 `routes/` |
| 迁移 | `php think migrate:run` | `go run . migrate` / `migrate:status` / `migrate:fresh --force` | 破坏性操作强制 `--force` |
| 队列/调度 | Crontab + `think queue:work` | `queue:work` / `queue:failed` / `queue:retry` / `schedule:run` | 推荐独立进程，`--once` 供巡检 |
| 环境检查 | 无统一命令 | `rise doctor --database/--redis/--config/--security` | 值不打印；`config:check` 校验配置 |

TP5.1 的命令类写法在 RiseGo 中改为 cobra 命令并显式注册：

```php
<?php
// TP5.1：自定义命令类 + setName/configure
namespace app\command;
use think\console\Command;

class SyncUsers extends Command {
    protected function configure() {
        $this->setName('sync:users')->setDescription('同步用户');
    }
    protected function execute($input, $output) {
        // 业务逻辑
        return 0;
    }
}
```

## RiseGo 用法

### 16.1 两套入口与安装

```bash
go install github.com/baibanser/risego/v2/cmd/rise@v2.1.5
rise version                       # 显示 CLI 版本（也是模板版本基准）
rise new myapp --module github.com/you/myapp
rise new myapi --template api      # minimal（默认）/ api / web / admin
rise docs                          # 文档索引
cd myapp && go run . --help        # 应用二进制：内置子命令树
```

`rise` 提供 `version`、`new`、`doctor`、`docs` 与全部 `make:*` 命令；应用二进制由 `cli.Execute` / `cli.NewRootCommand` 构建，包含 `serve`、`route:list`、`view:check`、`view:list`、`config:check`、`migrate`、`migrate:rollback`、`migrate:status`、`migrate:fresh`、`queue:work`、`queue:failed`、`queue:retry`、`schedule:run`、`db:seed`。两套命令互不感知，生产二进制不需要 `rise`。

### 16.2 rise new：模板分层

`minimal` 只生成并读取 `config/database.yaml` 与最小 `.env.example`（`RISEGO_DATABASE_DSN` 启用数据库，`RISEGO_APP_ADDR` 可选），基础中间件为 RequestID、AccessLog、Recover、SecurityHeaders、BodyLimit、CORS，带 `/api/v1/healthz`。`api`/`web`/`admin` 生成完整七件套配置（`app`/`auth`/`cache`/`database`/`log`/`queue`/`session`）与 OTEL、Metrics、Session、TokenAuth、CSRF、限流等接线；`web`/`admin` 另含页面与静态资源。

```bash
rise new mycrud --module github.com/you/mycrud   # 默认 minimal
cd mycrud && cp .env.example .env && go mod tidy
# 编辑 .env：至少配置 RISEGO_DATABASE_DSN=postgres://...
go run . serve
```

### 16.3 生成器：make:module / make:resource / make:command / make:middleware

```bash
rise make:module billing
rise make:resource Invoice --dir billing --field "title:string:64,price:decimal:12:2:default=0.00"
rise make:resource Session --uuid --field "title:string:64"
rise make:resource LegacyInvoice --dir billing --timestamps=tp51
rise make:command sync
rise make:middleware Audit
rise make:model User          # 单项最小骨架：make:service / controller / validate
rise make:migration add_users
```

关键行为：

- `make:resource` 是 CRUD 主入口，`make:crud` 为兼容别名（共享实现与参数）。生成 controller/service/model/validate/migration/routes/测试，并维护 `app/<module>/module.go` 与 `bootstrap/modules_gen.go` 标记区；不修改 `bootstrap/app.go` 或根 `routes/`。
- 模块配置固定 `config/<module>.yaml`，env 为 `RISEGO_<MODULE大写>_<Go字段名大写>`（嵌套用 `_`），与全局配置不隐式合并；已有配置不覆盖，新模块生成注释占位。
- `--field` 支持 `string/text/int/bigint/bool/decimal/uuid/time/jsonb`，以及 `nullable`/`unique`/`ref`/`belongs` 等修饰；敏感列默认不进入 PUT/PATCH 更新。
- `--uuid` 生成 `orm.UUIDModel` + `WithUUIDPK` + `ParamUUID`（默认 int64）；`--timestamps=tp51` 生成 `create_time/update_time/delete_time` 列与 `orm.WithTP51Timestamps`。
- `--auth=required|none` 默认 `required`；`--auth=none` 仅本地原型，路由不接收认证包装且文件头带 `//rise:auth=none`，`rise doctor --security` 会告警，禁止生产使用。
- `make:command <name>` 生成 `app/command/<name>.go` 并维护 `commands.All()` 标记区；`make:middleware <name>` 生成 `app/http/middleware/<name>.go`，签名为 `func(next risego.Handler) risego.Handler`。
- 生成器只改自有文件；冲突、路径穿越、标记损坏时整体回滚，不留下半套文件。跨模块生成相同默认路由 `/api/v1/<table>` 会在写入前返回 `conflict`。

### 16.4 应用内置命令与 cli.Options

所有字段可选；未注入的组件在对应命令执行时报错提示（显式优于隐式）。`Commands` 追加自定义命令，nil 或与内置/其他自定义命令重名在构造期 panic。

```go
package cliapp

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/cli"
	"github.com/spf13/cobra"
)

// Run 展示 bootstrap 如何把组件与自定义命令注入 cli.Options。
func Run() error {
	app := risego.New(risego.WithAddr(":8080"))
	sync := &cobra.Command{
		Use:   "sync:users",
		Short: "同步用户",
		RunE: func(cmd *cobra.Command, args []string) error { return nil },
	}
	return cli.Execute(cli.Options{
		App:      app,
		Commands: []*cobra.Command{sync},
	})
}
```

Starter 的 `bootstrap.Execute` 通过 `cli.Options.Commands: commands.All()` 显式注册 `make:command` 生成的命令；没有 `init()` 自动发现。`migrate*` 需要 `DB` + `Migrations`，`queue:work`/`queue:failed`/`queue:retry` 需要 `Worker`，`schedule:run` 需要 `Scheduler`，`db:seed` 需要 `Seeder`——缺哪个就在 bootstrap 补哪个。

```bash
go run . serve
go run . route:list                 # 列出路由与 middleware 数量
go run . migrate                    # 需要 DB + Migrations；含 _destructive 迁移需 --allow-destructive
go run . migrate:status
go run . migrate:rollback --step 2  # 旧 checksum 记录需先 migrate 升级，或显式 --allow-legacy-checksum
go run . migrate:fresh --force      # 破坏性，生产 MUST 显式 --force；待应用 _destructive 需 --allow-destructive
go run . queue:work                 # 常驻；--once 执行一轮后退出
go run . queue:failed --limit 50
go run . queue:retry <id> [id...]
go run . schedule:run --once
go run . config:check
go run . view:check --dump
go run . db:seed
```

`queue:failed` 输出含 `max_attempts`/`priority`/`trace_id`/`error`；`queue:retry` 原子重投并恢复元数据。`config:check` 默认校验环境变量与密钥强度（`CheckEnv`），`ConfigDir` 非空时扫描目录中实际存在的 `*.yaml` 校验语法（不要求七件套齐全），类型化校验需显式注册 `ConfigSchemas`（Starter 模板已注册自身加载的 `log`/`database`/`auth` 或 `database` Schema）；`doctor --config` 同样扫描实际配置并按内置模板结构严格校验字段。`config:check`/`migrate:status`/`queue:failed`/`queue:retry`/`view:check`/`view:list` 与 `route:list` 均支持 `--json`。队列与调度推荐独立进程，常驻模式响应 SIGINT/SIGTERM 优雅停机。

### 16.5 rise doctor

```bash
rise doctor --database --redis --config --security --migrate --environment
```

`doctor` 检查 Go 版本（≥1.27）、`.risego-version` 模板版本、模块注册表与 `app/<module>/module.go` 一致性、PostgreSQL/Redis 连通性、实际存在的 `config/*.yaml` 配置与 `.env` 提示、`.env` 权限与密钥长度、`--auth=none` 路由标记、迁移版本表健康度。`--environment` 只输出信息，不作为失败项。所有键值都不打印。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"
    - 没有 `php think` 单入口：脚手架命令（`rise`）与应用命令（`go run . ...`）分离，生成器不会出现在生产二进制里。
    - 没有命令类自动发现：`cobra.Command` 必须通过 `cli.Options.Commands` 显式注册；`make:command` 只生成文件与 `commands.All()` 标记区，不写 `init()`。
    - 没有控制器目录即模块的隐式约定：`make:module`/`make:resource` 维护显式标记区；手写文件若与生成目标冲突会被 `conflict` 拒绝，不会覆盖。
    - `migrate:fresh` 是破坏性操作，必须显式 `--force`；TP5.1 的"一条命令重建库"习惯需要收紧。含待应用 `_destructive` 迁移时还需 `--allow-destructive`；已应用过的破坏性迁移在 `Fresh` 重跑时视为此前已批准。
    - 迁移 checksum v2 同时校验 `Up` 与 `Down`；升级后首次 `rollback`/`fresh` 前先执行一次 `migrate` 完成旧记录升级，或显式 `--allow-legacy-checksum`（仅校验 Up，存在 Down 无法校验风险）。
    - `--auth=none` 只用于本地原型：默认 `required`，生成器输出警告且 `doctor --security` 告警；不要把它带进生产配置。
    - 队列/调度不是 Crontab 直接驱动：常驻进程推荐独立部署，`--once` 供脚本巡检；停机预算遵循 `WithShutdownTimeout < min(App 阶段预算, HookTimeout, 剩余 TotalTimeout)`。
    - `config:check` 不等于完整配置校验：未注册 `ConfigSchemas` 时只保证 YAML 语法与存在性，typed required 校验需显式注册。

## 常见错误与排查

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| `未找到 go.mod：请在应用项目内执行 make:*` | 在项目外运行生成器 | 进入应用根目录后重试 |
| 生成器报 `conflict` | 目标文件是用户手写的 | 手工合并或换目录，生成器不会覆盖 |
| 启动报 `serve 需要 cli.Options.App` | 未注入 App | 在 bootstrap 设置 `cli.Options.App` |
| `migrate` 提示需要 DB 与迁移清单 | 未注入 `DB`/`Migrations` | 由 bootstrap 显式注入 `migrations.All()` |
| `migrate:fresh` 返回 `conflict` | 缺少 `--force` | 确认破坏性影响后显式加 `--force` |
| `migrate`/`migrate:fresh` 对 `_destructive` 返回 `conflict` | 未显式允许破坏性迁移 | 确认影响后加 `--allow-destructive`（`fresh` 仍需 `--force`） |
| `migrate:rollback` 报旧版 checksum | 记录仍是 Up-only 旧格式 | 先执行一次 `migrate` 升级，或显式 `--allow-legacy-checksum` |
| 自定义命令重名 panic | 与内置命令或其他自定义命令同名 | 改 `cobra.Command.Use` 的首词 |
| 生成的 CRUD 返回 401 | 默认 `required` 但应用未装配认证 | 用 `--template api` 配 TokenAuth，或仅本地用 `--auth=none` |
| `doctor --security` 报 auth=none | 生成物含 `//rise:auth=none` 标记 | 生产重新以 `required` 生成 |
| `queue:work` 提示需要 Worker | 未注入 `cli.Options.Worker` | 在 bootstrap 装配 Worker 后端 |

## 相关章节

- [第 13 章 调试](12-debug.md)：`rise doctor` 与健康检查。
- [第 15 章 杂项](14-misc.md)：`make:resource` 生成的分页与 CRUD 路径。
- [第 17 章 扩展库](16-extensions.md)：`make:module` 与显式装配、包层级。
- 权威参考：[`docs/quickstart.md`](../quickstart.md) §1、`cli/cli.go`、`cmd/rise/main.go`、`docs/05-实施与质量验收规范.md` §20。
