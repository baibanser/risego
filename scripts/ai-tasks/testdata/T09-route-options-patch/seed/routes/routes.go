package routes

import "github.com/baibanser/risego/v2"

// NewApp 尚未按契约接线：需注册全局/路由中间件、Where 约束、PATCH/PUT 处理器与 Fallback。
func NewApp() *risego.App {
	return risego.New()
}
