// Package routes Web MVC 页面路由（bootstrap 调用；全部显式注册，无反射扫描）。
// 对照参考博客：/、/post/new、POST /post、/post/:id、POST /post/:id/delete。
package routes

import (
	"github.com/baibanser/risego/v2"
	webcontroller "github.com/baibanser/risego/v2/examples/blog-api/app/web/controller"
	"github.com/baibanser/risego/v2/middleware"
	"github.com/baibanser/risego/v2/session"
	"github.com/baibanser/risego/v2/session/memory"
)

// RegisterWeb 注册静态资源与文章列表/详情/新建/发布/删除页面路由。
// 样式走同源静态文件 public/assets/style.css（SecurityHeaders 默认 CSP
// default-src 'self' 会拦截内联 <style>，故不将样式写在模板里）。
// assetsDir 对应 URL 前缀 /assets 的根目录（即 public/assets）。
func RegisterWeb(r *risego.Router, assetsDir string, posts *webcontroller.PostController) {
	// Web 写请求启用 Session + CSRF（仅作用于本分组，不影响 /api/v1 的 Bearer/RBAC 分组）。
	// 示例使用内存 Session（单实例/演示）；生产请替换为 session/redis 或 session/database。
	r.Static("/assets", assetsDir)
	r.Group("", func(g *risego.Group) {
		g.Use(middleware.Session(memory.New(), localSessionConfig()), middleware.CSRF())

		// 静态段 /post/new 先于 /post/{id} 注册，避免被动态段匹配。
		g.Get("/post/new", posts.New)
		g.Post("/post", posts.Create)

		g.Get("/", posts.Index)
		g.Get("/post/{id}", posts.Show)
		g.Post("/post/{id}/delete", posts.Delete)
	})
}

// localSessionConfig 本示例按 README 经 http://127.0.0.1:8080 访问（本地 HTTP），
// 按 ADR-028/082 显式改用非 __Host- Cookie 名、关闭 Secure 并设 AllowInsecure=true。
// 这是仅用于本地演示的逃生口：生产部署必须改回 session.Config{} 的安全默认
// （__Host-session + Secure=true），并启用 HTTPS，否则不要暴露到公网。
func localSessionConfig() session.Config {
	return session.Config{
		CookieName:    "blog_session",
		Secure:        false,
		AllowInsecure: true,
	}
}
