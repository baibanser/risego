package bootstrap

import (
	"html/template"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/paginate"
	"github.com/baibanser/risego/v2/view"
)

// 模板门禁：编译 view 全部模板，并用与 Web 控制器一致的视图数据渲染三页。
func TestPostViewTemplates(t *testing.T) {
	m, err := view.New(view.Config{
		Directory: resolveViewDir(""),
		Globals:   map[string]any{"site_name": "RiseGo 博客"},
		Funcs: template.FuncMap{
			"pagination": func(p paginate.PageInfo) template.HTML { return paginate.Links(p) },
		},
	})
	if err != nil {
		t.Fatalf("模板编译失败: %v", err)
	}
	created := time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)

	// 列表页：转义、日期过滤器、分页高亮/链接与总数。
	var index strings.Builder
	if err := m.Render(&index, "post/index", map[string]any{
		"title": "文章列表",
		"kw":    "Go",
		"list": []map[string]any{
			{"id": int64(1), "title": "<b>转义</b>", "created_at": created, "status_text": "已发布"},
		},
		"total": int64(12),
		"page":  map[string]any{"current": 1, "last": 2, "total": 8},
		"Pagination": paginate.PageInfo{
			Page: 1, PerPage: 5, Total: 8, BaseURL: "/", Query: url.Values{"kw": {"Go"}},
		},
	}); err != nil {
		t.Fatalf("渲染 post/index 失败: %v", err)
	}
	idx := index.String()
	for _, want := range []string{
		"RiseGo 博客", "文章列表", `href="/assets/style.css"`, "&lt;b&gt;转义&lt;/b&gt;", "2026-12-17", "已发布",
		`class="page current"`, `aria-current="page"`, "page=2", "第 1 / 2 页", "下一页", "站点共 12 篇文章",
	} {
		if !strings.Contains(idx, want) {
			t.Fatalf("post/index 缺少 %q:\n%s", want, idx)
		}
	}
	if strings.Contains(idx, "<b>转义</b>") {
		t.Fatal("post/index 未自动转义标题")
	}
	if strings.Contains(idx, "<style>") {
		t.Fatal("样式应来自同源静态文件而非内联 <style>（默认 CSP 会拦截内联样式）")
	}
	if _, err := os.Stat(filepath.Join(resolveAssetsDir(), "style.css")); err != nil {
		t.Fatalf("静态样式文件缺失: %v", err)
	}

	// 详情页：评论列表 + 空评论分支。
	var show strings.Builder
	if err := m.Render(&show, "post/show", map[string]any{
		"title":       "示例文章",
		"body":        "第一行\n<script>alert(1)</script>",
		"summary":     "自动摘要",
		"status_text": "已发布",
		"created_at":  created,
		"comments": []map[string]any{
			{"author": "张三", "body": "写得实在", "created_at": created},
		},
	}); err != nil {
		t.Fatalf("渲染 post/show 失败: %v", err)
	}
	body := show.String()
	for _, want := range []string{"示例文章", "自动摘要", "张三", "写得实在", "2026-12-17 09:30"} {
		if !strings.Contains(body, want) {
			t.Fatalf("post/show 缺少 %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatal("post/show 未自动转义正文")
	}

	var showEmpty strings.Builder
	if err := m.Render(&showEmpty, "post/show", map[string]any{
		"title": "无评论", "body": "正文", "status_text": "草稿", "created_at": created, "comments": nil,
	}); err != nil {
		t.Fatalf("渲染空评论 post/show 失败: %v", err)
	}
	if !strings.Contains(showEmpty.String(), "还没有评论") {
		t.Fatalf("post/show 空评论分支缺失:\n%s", showEmpty.String())
	}

	// 新建页：错误提示与已填值回显（含转义）。
	var newPage strings.Builder
	if err := m.Render(&newPage, "post/new", map[string]any{
		"title": "写文章",
		"form":  map[string]any{"title": `标题" onmouseover="x`, "body": "太短"},
		"error": "Body 长度不能小于 10",
	}); err != nil {
		t.Fatalf("渲染 post/new 失败: %v", err)
	}
	np := newPage.String()
	for _, want := range []string{"写文章", "Body 长度不能小于 10", "太短", `value="标题&#34; onmouseover=&#34;x"`} {
		if !strings.Contains(np, want) {
			t.Fatalf("post/new 缺少 %q:\n%s", want, np)
		}
	}
}
