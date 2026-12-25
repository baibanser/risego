# 第 2 章 基础

本章把第 1 章的快速体验落到可重复的开发流程：安装 CLI、读懂生成项目的目录、加载配置、用生成器产出资源，并掌握每次改动后应跑的验证命令。RiseGo v2.x 的基线是 Go module `github.com/baibanser/risego/v2`、显式依赖、默认 `minimal` 模板与默认认证 `required`。本章所有命令与片段均可在 `docs/quickstart.md` 与 `docs/02-总体架构设计规范.md` §8 找到出处。

## 本章解决什么

- 用 `rise` CLI 从零创建项目，并在 `minimal` / `api` / `web` / `admin` 之间做出正确选择。
- 理解生成项目的目录约定：`bootstrap/app.go` 是唯一装配点，`app/<module>/` 承载业务，`routes/` 只是薄接线。
- 掌握 `config.Load[T]` 与环境变量覆盖规则，知道为什么未知 YAML 字段会让启动失败。
- 用 `rise make:module` / `rise make:resource` 生成模块与 CRUD，并理解生成物自动维护哪些标记区。
- 建立本地验证闭环：`gofmt`、`go vet`、`go test`、`route:list`、`go build`。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 工程创建 | `composer create-project` | `rise new myapp --module ...` | CLI 生成可直接编译的 Go 项目 |
| 依赖管理 | `composer.json` | `go.mod` / `go.sum` | 显式 require，无运行时自动装载 |
| 应用入口 | `public/index.php` | `main.go` 调用 `bootstrap.Execute` | 入口只做分发 |
| 目录划分 | `application/<module>/controller` | `app/<module>/controller|service|model|validate` | 多一层 Service，职责更窄 |
| 配置文件 | `config/*.php` + `.env` | `config/*.yaml` + `RISEGO_*` | env 覆盖 YAML，未知字段报错 |
| 路由接线 | `route/*.php` | `bootstrap/app.go` 内 `app.Routes(...)` | 生成器不修改根 `routes/` |
| 资源生成 | 手工建控制器/模型 | `rise make:resource Invoice --dir billing` | `make:crud` 为兼容别名 |
| 认证默认 | 业务自行接入 | 生成 CRUD 默认 `required` | `--auth=none` 仅本地原型 |
| 查询保护 | 无隐式上限 | 读查询须显式 `Limit/Page/NoLimit` | 遗漏在构建期失败 |

TP5.1 侧常见的是配置数组加 `.env` 读取：

```php
<?php
// TP5.1：config/database.php 读取 .env
return [
    'type'     => 'mysql',
    'hostname' => env('database.hostname', '127.0.0.1'),
    'database' => env('database.database', 'app'),
    'prefix'   => '',
];
```

RiseGo 对应做法是类型化配置结构 + `config.Load[T]`，env 覆盖由框架统一处理：

```text
// bootstrap/app.go（节选，结构定义见 examples/blog-api/bootstrap/app.go）
type DatabaseConfig struct {
	DSN      string `yaml:"dsn" config:"required"`
	MaxConns int    `yaml:"max_conns"`
	MinConns int    `yaml:"min_conns"`
}

cfg, err := config.Load[DatabaseConfig]("database", config.WithDir(cfgDir))
if err != nil {
	return err
}
```

## RiseGo 用法

### 安装与首次运行

```bash
go install github.com/baibanser/risego/v2/cmd/rise@v2.0.3

rise new myapp --module github.com/you/myapp
cd myapp
cp .env.example .env
go mod tidy
go run . serve
```

`.env` 中至少确认监听地址；启用数据库时再补 DSN：

```text
RISEGO_APP_ADDR=:8080
RISEGO_DATABASE_DSN=postgres://user:pass@127.0.0.1:5432/mydb?sslmode=disable
```

### 目录结构

生成项目遵循固定目录约定（见 `docs/02-总体架构设计规范.md` §8）：

```text
myapp/
├── app/{common,api,admin,<module>}/{controller,service,model,validate}/
├── app/<module>/routes/<resource>.go   # make:resource 生成的模块路由
├── app/command/{commands.go,<name>.go} # make:command 生成命令与注册表
├── app/http/middleware/<name>.go       # make:middleware 生成中间件
├── bootstrap/app.go                    # 唯一装配点
├── bootstrap/modules_gen.go            # 生成器维护的模块注册表
├── config/*.yaml
├── database/{migrations,seeders,factories}/
├── public/  view/  routes/{api,web,auth}.go
├── tests/  .env.example  go.mod  main.go
```

要点：`main.go` 只调用 `bootstrap.Execute`；生成器只维护 `app/<module>/module.go` 与 `bootstrap/modules_gen.go` 的标记区，不修改 `bootstrap/app.go` 或根 `routes/`。

### 配置加载

配置名与 `config/<name>.yaml` 一一对应，加载失败即启动失败：

```yaml
# config/database.yaml
dsn: "postgres://user:pass@127.0.0.1:5432/mydb?sslmode=disable"
max_conns: 20
min_conns: 2
```

```text
cfg, err := config.Load[DatabaseConfig]("database")
```

覆盖顺序为 `RISEGO_<NAME>_<FIELD>` 环境变量 > YAML > 零值（或 `config:"required"` 触发报错）。`minimal` 只生成并读取 `database`，不会生成未被读取的 `auth/cache/log/queue/session/app` 配置模板；模块配置固定为 `config/<module>.yaml`，env 为 `RISEGO_<MODULE大写>_<Go字段名大写>`，嵌套字段用 `_` 连接，且不与全局配置隐式合并。

### 生成模块与资源

```bash
rise make:module billing
rise make:resource Invoice --dir billing \
  --field "title:string:64,price:decimal:12:2:default=0.00"
go run . migrate
go run . serve
```

`make:resource` 是主入口，`make:crud` 为兼容别名；支持 `--uuid`、`--auth=required|none`、`--timestamps=laravel|tp51`。生成物包含 Controller/Service/Model/Validate/Migration/路由与测试，并自动维护模块注册表。单项生成器可独立使用：

```bash
rise make:model User
rise make:service User
rise make:controller User
rise make:validate User
rise make:command sync
rise make:middleware Audit
```

`make:resource` 默认路由路径是共享的 `/api/v1/<table>`；跨模块生成同名资源会在写入前报 `conflict`，不会留下半套文件。旧表可用 `--timestamps=tp51` 生成 `create_time/update_time/delete_time` 列与 `orm.WithTP51Timestamps` 仓储选项。

### 验证命令

每次改动后跑完整闭环（见 `docs/quickstart.md`）：

```bash
gofmt -l .
go vet ./...
go test ./... -count=1
go test -race ./... -count=1
go run . route:list
go build ./...
```

数据层集成测试需设置 `RISEGO_TEST_PG_DSN` 后运行 `go test -tags integration ./... -count=1`。

### 默认认证与查询上限

生成 CRUD 默认 `required`：路由经 `rootroutes.RequireAuth` 包装，未装配认证中间件时返回 401。仅本地原型可显式 `--auth=none`，生成文件头带 `//rise:auth=none` 标记，`rise doctor --security` 会扫描告警。

数据库读查询默认没有隐式全表读取：

```text
// 正确：显式上限
items, err := repo.Query(ctx).Where("status =", 1).Limit(15).Get()

// 正确：分页
page, err := repo.Paginate(ctx, 1, 15)

// 正确：确需全量时显式声明
all, err := repo.Query(ctx).NoLimit().Get()

// 错误：顶层读未声明 Limit/Page/NoLimit，构建期返回 invalid_argument
rows, err := repo.Query(ctx).Where("status =", 1).Get()
```

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    TP5.1 的“约定优于配置”在 RiseGo 中变成“生成器 + 显式装配”。三点必须调整：

    1. 生成器不会替你改 `bootstrap/app.go` 或根 `routes/`；它只维护自己的标记区。若接线缺失，模块路由不会生效。
    2. 配置是类型化的；YAML 里出现结构体未声明的字段会在启动期报错，不要照搬 PHP 配置里的“随便加键”。
    3. 默认认证是 `required`，不是“先裸奔再说”。本地 `--auth=none` 只用于原型，禁止带到生产。

    ```text
    TP5.1：.env + config/*.php 随意加键   →  RiseGo：config.Load[T]，未声明字段启动失败
    TP5.1：建好控制器即可访问             →  RiseGo：还要在 bootstrap 注册路由与认证包装
    TP5.1：select() 默认取全表            →  RiseGo：Limit(15) / Paginate(...) / NoLimit() 三选一
    ```

## 常见错误与排查

- **`rise: command not found`**：把 `$(go env GOPATH)/bin` 加入 `PATH`。
- **启动时报未知配置字段**：检查 YAML 键是否都在对应的 Go 结构体里；模块配置也要为模块自己的类型。
- **生成 CRUD 访问返回 401**：`minimal` 未装配认证；配置 `api` 模板与 `RISEGO_AUTH_SECRET`，或仅本地使用 `--auth=none`。
- **`go run . migrate` 失败**：检查 `RISEGO_DATABASE_DSN` 是否已配置且数据库可达；`minimal` 未配置 DSN 时不启用数据库能力。
- **读查询报 `invalid_argument`**：补齐 `Limit`/`Page`/`NoLimit`；确需全量用 `NoLimit()`，不要用 `Limit(0)` 代替。
- **跨模块生成资源报 `conflict`**：相同 `/api/v1/<table>` 路由路径被占用，改用不同资源名或手写带独立前缀的显式路由。
- **想深入某一层**：继续读第 3 章架构与第 4 章路由；ORM 细节见 `docs/04-数据库与ORM设计规范.md` §0.1。

## 相关章节

- [第 1 章 序言](index.md)
- [第 3 章 架构](02-architecture.md)
- [第 4 章 路由](03-routing.md)
- [第 5 章 控制器](04-controller.md)
- [第 6 章 请求](05-request.md)
- [第 7 章 响应](06-response.md)
