# 第 1 章 序言

本手册面向从 ThinkPHP 5.1（下称 TP5.1）转向 RiseGo 的开发者，也适合第一次接触 RiseGo 的 Go 开发者。RiseGo v2.x 是一套用 Go 编写的全栈 Web/API 框架，模块路径为 `github.com/baibanser/risego/v2`，HTTP 层基于 Go 1.22+ 的 `net/http` ServeMux。本册采用“心智模型迁移”而非“API 逐字复刻”的写法：保留 MVC 模块化、路由分组、请求绑定、统一响应等开发直觉，明确放弃 TP5.1 的入口自动调度、门面静态调用与运行时魔术方法。读完本章，你应当能独立创建项目、理解本册后续章节的组织方式，并知道遇到差异时该回查哪份仓库文档。

## 本章解决什么

- 建立 RiseGo 的整体印象：它借鉴 TP5.1 的哪些开发体验，又刻意不照搬哪些动态机制。
- 给出最小可运行路径：用 `rise` CLI 创建默认 `minimal` 项目，跑通 `/api/v1/healthz`。
- 说明 v2.x 的几条口径：显式依赖、`minimal/api/web/admin` 模板、默认认证 `required`、统一响应包络、数据库读查询必须显式 `Limit`/`Page`/`NoLimit`。
- 交代本册的阅读顺序与章节边界：第 2 章基础、第 3 章架构、第 4 章路由、第 5 章控制器、第 6 章请求、第 7 章响应；ORM、模板、队列等不在本册范围内。

本册所有结论都可在仓库内找到依据；优先参考 `docs/quickstart.md`、`docs/01-产品需求与总体规划.md`、`docs/02-总体架构设计规范.md`、`docs/03-API设计规范.md`、`docs/migration/tp51-to-risego.md` 与根包源码（`app.go`、`router.go`、`context.go`、`route_options.go`、`middleware/`）。不确定之处采用保守描述并给出文档路径，不臆造 API。

## TP5.1 对照速览

| 能力 | TP5.1 | RiseGo | 差异提示 |
| --- | --- | --- | --- |
| 框架定位 | PHP MVC 框架，动态运行 | Go 全栈框架，编译期类型检查 | 借鉴开发体验，不复刻 PHP 动态机制 |
| 入口调度 | `/模块/控制器/方法` 自动映射 | `App.Routes` 中显式注册 | 无目录扫描、无注解路由 |
| 控制器 | 继承 `Controller`，`$this->request` | 普通结构体 Handler `func(*Context) error` | 无基类、无服务定位器 |
| 数据访问 | `Db::name()` 门面 + ActiveRecord | `orm.Repository[T]` / `database.DB` 注入 | 无全局门面，依赖经 bootstrap 注入 |
| 请求取值 | `request()->param()` 多来源合并 | `ctx.Bind(&dto)` 单一来源 | 兼容层顺序也不同，见第 6 章 |
| 响应输出 | `return json(...)` / `return view(...)` | `ctx.Success/Created/NoContent` | 默认统一包络 `code/message/data` |
| 配置 | `config/*.php` + `Env::get` | `config/*.yaml` + `config.Load[T]` + `RISEGO_*` | 未知字段启动期报错 |
| 认证默认 | 依业务自行加中间件 | 生成 CRUD 默认 `required` | `--auth=none` 仅限本地原型 |
| 查询上限 | 默认无隐式限制 | 顶层读查询须显式 `Limit/Page/NoLimit` | 否则构建期 `invalid_argument` |

TP5.1 侧的典型写法如下（仅用于建立对照，本册所有 PHP 片段均为自写示例）：

```php
<?php
// TP5.1：入口按 /index/user/read 自动调度到控制器方法
namespace app\index\controller;

class User extends Controller
{
    public function read()
    {
        $id = $this->request->param('id/d', 0);
        return json(UserModel::get($id));
    }
}
```

对应的 RiseGo 写法是把路由显式注册出来，控制器只负责解析输入、调用 Service、组织响应：

```go
package main

import "github.com/baibanser/risego/v2"

func main() {
	app := risego.New()
	app.Routes(func(r *risego.Router) {
		r.Get("/api/v1/users/{id}", func(c *risego.Context) error {
			id, err := c.ParamInt64E("id")
			if err != nil {
				return err
			}
			return c.Success("操作成功", map[string]any{"id": id})
		})
	})
	_ = app.Run()
}
```

## RiseGo 用法

### 环境与安装

框架以 Go module 分发，模块路径固定为 `github.com/baibanser/risego/v2`。仓库 `go.mod` 声明了当前要求的工具链版本，实际构建以仓库 `go.mod` 为准；HTTP 路由使用的是 Go 1.22+ ServeMux 的模式语法。安装生成器 CLI：

```bash
go install github.com/baibanser/risego/v2/cmd/rise@v2.0.3
rise --help
```

### 创建第一个项目

默认模板是 `minimal`，只装配核心层与基础中间件：

```bash
rise new myapp --module github.com/you/myapp
cd myapp
cp .env.example .env
go mod tidy
go run . serve
```

另开一个终端验证健康检查：

```http
GET /api/v1/healthz HTTP/1.1
Host: 127.0.0.1:8080
```

返回：

```http
HTTP/1.1 200 OK
Content-Type: application/json; charset=utf-8

{"code":"ok","message":"ok","data":{"status":"ok"}}
```

`minimal` 不装配数据库、Session、认证、OTEL 等设施；未配置 `RISEGO_DATABASE_DSN` 时以无数据库模式启动，`/healthz` 仍可用，但 `/readyz` 与迁移不可用。完整清单见 `docs/quickstart.md` 的“minimal 默认配置清单”。

### 模板选择

需要生产设施或页面时显式选择模板，三者层层叠加：

```bash
rise new myapp --template api     # 纯 JSON API + 生产设施
rise new myapp --template web     # api + 页面模板/静态资源
rise new myapp --template admin   # web + /admin 页面骨架
```

- `minimal`：默认，仅 `config/database.yaml` 与最小 `.env.example`。
- `api`：增加 TokenAuth、Session/Redis、CSRF、限流、Metrics、OTEL、结构化日志等。
- `web` / `admin`：在 `api` 基础上增加 `view` 页面与静态资源。

### 统一响应包络

业务成功响应默认包一层 `code/message/data`，错误响应复用同一结构：

```json
{
  "code": "ok",
  "message": "操作成功",
  "data": {
    "items": [],
    "total": 0,
    "page": 1,
    "per_page": 15
  }
}
```

错误包络的 `code` 为语义错误码，`data` 在校验失败时携带字段明细。详见第 7 章。

### 本册导航

- [第 2 章 基础](01-basics.md)：项目结构、配置、生成器与验证命令。
- [第 3 章 架构](02-architecture.md)：分层、显式依赖、请求生命周期与停机。
- [第 4 章 路由](03-routing.md)：显式注册、分组、参数约束、资源路由。
- [第 5 章 控制器](04-controller.md)：Handler 形态、控制器/Service/DTO。
- [第 6 章 请求](05-request.md)：绑定、验证、强类型读取器、上传与会话。
- [第 7 章 响应](06-response.md)：缓冲响应、包络、错误映射与流式输出。

## 与 TP5.1 的关键差异

!!! warning "迁移注意"

    不要把“借鉴 TP5.1”理解成“可以照搬 TP5.1 写法”。以下四条最容易踩坑：

    1. 没有 `app_init` / `action_begin` 之类的全局 Hook 总线；拦截用中间件，领域事件用 `event.Bus`，写入事件用 `orm.Hooks`，收尾用 `App.OnShutdown`。映射表见 `docs/02-总体架构设计规范.md` §7.1。
    2. 没有 `Db::` / `Cache::` / `Session::` 门面，也没有 `ctx.DB()` 这类访问器；应用级依赖在 `bootstrap` 构造并注入。
    3. 没有 `request()->param()` 的多来源合并语义；`ctx.Bind` 按 `Content-Type` 选单一来源，兼容层的 `Input` 顺序也不同。
    4. 数据库读查询没有“隐式全表读取”：顶层读未声明 `Limit`/`Page`/`NoLimit` 会在构建期报错。

    ```text
    TP5.1 习惯：Db::name('user')->select()        →  RiseGo：repo.Query(ctx).Where(...).Limit(15).Get()
    TP5.1 习惯：request()->param()               →  RiseGo：ctx.Bind(&dto) 或 ParamInt64E / QueryInt
    TP5.1 习惯：Hook::listen('app_end', ...)      →  RiseGo：中间件 next 之后的收尾 / OnShutdown
    ```

## 常见错误与排查

- **`rise: command not found`**：确认 `go install` 的二进制目录（通常为 `$(go env GOPATH)/bin`）在 `PATH` 中；CI 中建议固定 `@v2.0.3`。
- **`/healthz` 通但 `/readyz` 失败**：`minimal` 未配置 `RISEGO_DATABASE_DSN` 时 `/readyz` 不就绪属预期；需要就绪检查时配置 DSN 或改用 `api` 模板。
- **生成 CRUD 全部返回 401**：默认 `--auth=required`，而 `minimal` 不装配认证中间件，`rootroutes.RequireAuth` 在 `c.User() == nil` 时返回 401。改用 `api` 模板并配置 `RISEGO_AUTH_SECRET`，或仅本地原型使用 `--auth=none`。
- **Go 版本报错**：以仓库 `go.mod` 的 `go` 指令为准设置工具链；不要用低于声明版本的 Go 强行构建。
- **想查更多细节**：本册只覆盖第 1–7 章；配置字段、ORM、模板、队列等请回到 `docs/quickstart.md` 与 `docs/` 下的设计规范。

## 相关章节

- [第 2 章 基础](01-basics.md)
- [第 3 章 架构](02-architecture.md)
- [第 4 章 路由](03-routing.md)
- [第 5 章 控制器](04-controller.md)
- [第 6 章 请求](05-request.md)
- [第 7 章 响应](06-response.md)
