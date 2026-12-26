# 路由与分组（应用开发）

适用版本：v2.0.0+（risego）

## 模块用途
声明 HTTP 路由、分组前缀与路由级中间件。底层基于标准库 `http.ServeMux` 更具体者优先匹配语义，尾部斜杠默认严格；路由方法支持 `opts ...risego.RouteOption`（如命名路由）。

## 正确 API

```go
package demo

import (
	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/middleware"
)

func RegisterRoutes(app *risego.App) {
	app.Use(middleware.RequestID())
	app.Routes(func(r *risego.Router) {
		r.Group("/api/v1", func(g *risego.Group) {
			g.Use(middleware.Recover())
			g.Get("/posts", listPosts)
			g.Get("/posts/{id}", getPost)
			g.Post("/posts", createPost)
		})
	})
}

func listPosts(ctx *risego.Context) error  { return ctx.JSON([]string{}) }
func getPost(ctx *risego.Context) error    { return ctx.JSON(map[string]string{"id": ctx.Param("id")}) }
func createPost(ctx *risego.Context) error { return ctx.NoContent() }
```

资源控制器（导出 `Index/Show/Store/Update/Destroy` 等方法）可用 `r.Resource("/posts", NewPostController())` 一键映射，再用 `go run . route:list` 核对展开结果。

## 常见反例
- 写操作只用 GET；用字符串拼接路径参数且不做类型/白名单校验。
- 依赖 TP 式大小写/尾斜杠自动归一而忽略严格匹配（应显式注册所需路径）。
- 路由存在冲突时不检查 `route:list` 而靠猜测匹配优先级。

## 参考
- https://pkg.go.dev/github.com/baibanser/risego/v2#Router
