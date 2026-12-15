// Package controller 演示控制器返回 ctx.View 渲染页面模板。
package controller

import (
	"time"

	"github.com/baibanser/risego"
)

// Article 是示例列表项。
type Article struct {
	Title  string
	Author string
	Views  int
}

// HomeController 首页控制器。
type HomeController struct{}

// Index 渲染 resources/view/index/index.html。
func (HomeController) Index(ctx *risego.Context) error {
	return ctx.View("index/index", map[string]any{
		"title": "页面模板示例",
		"user": map[string]any{
			"name":     "Tom",
			"nickname": "",
		},
		"articles": []Article{
			{Title: " 布局与继承 ", Author: "ALICE", Views: 1234567},
			{Title: "条件与循环", Author: "Bob", Views: 89},
		},
		"updated_at": time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC),
	})
}
