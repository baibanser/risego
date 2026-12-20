// Package controller 是 Web MVC 页面控制器：解析页面输入、调用 Service、
// 组织模板数据并返回 ctx.View；不写 SQL、不开事务。
package controller

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/service"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/validate"
)

const pageSize = 5

// PostController 文章页面（列表/详情/新建/发布/删除）。
type PostController struct {
	posts *service.PostService
}

// NewPostController 构造页面控制器（依赖经 bootstrap 注入）。
func NewPostController(posts *service.PostService) *PostController {
	return &PostController{posts: posts}
}

// csrfToken 读取当前会话 CSRF 令牌（Session 中间件缺失时返回空串）。
func csrfToken(ctx *risego.Context) string {
	if s := ctx.Session(); s != nil {
		return s.CSRFToken()
	}
	return ""
}

// Index 列表页：搜索 + 分页 + 站点文章总数（缓存 60 秒）。
func (c *PostController) Index(ctx *risego.Context) error {
	kw := strings.TrimSpace(ctx.Query("kw"))
	cur := ctx.QueryInt("page", 1)
	if cur < 1 {
		cur = 1
	}

	res, err := c.posts.Search(ctx, kw, cur, pageSize)
	if err != nil {
		return err
	}
	list := make([]map[string]any, 0, len(res.Items))
	for i := range res.Items {
		p := &res.Items[i]
		list = append(list, map[string]any{
			"id":          p.ID,
			"title":       p.Title,
			"created_at":  p.CreatedAt,
			"status_text": p.StatusText(),
		})
	}

	total, err := c.posts.SiteTotal(ctx)
	if err != nil {
		return err
	}

	path := ctx.Request().URL.Path
	if path == "" {
		path = "/"
	}
	lastPage := res.LastPage()
	curPage := res.Page
	if curPage > lastPage {
		curPage = lastPage
	}
	page := map[string]any{
		"current":  curPage,
		"last":     lastPage,
		"total":    res.Total,
		"prev_url": "",
		"next_url": "",
	}
	if curPage > 1 {
		page["prev_url"] = pageURL(path, kw, curPage-1)
	}
	if curPage < lastPage {
		page["next_url"] = pageURL(path, kw, curPage+1)
	}
	return ctx.View("post/index", map[string]any{
		"csrf":      csrfToken(ctx),
		"title":     "文章列表",
		"list":      list,
		"kw":        kw,
		"total":     total,
		"page":      page,
		"pageLinks": buildPageLinks(path, kw, curPage, lastPage),
	})
}

// Show 详情页：经 FindWithComments 的声明式 Comments + Preload 一次批量查询加载评论。
func (c *PostController) Show(ctx *risego.Context) error {
	id := ctx.ParamInt64("id")
	if id <= 0 {
		return errs.ErrNotFound.WithMessage("文章不存在")
	}
	p, comments, err := c.posts.FindWithComments(ctx, id)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return errs.ErrNotFound.WithMessage("文章不存在")
		}
		return err
	}

	list := make([]map[string]any, 0, len(comments))
	for _, cm := range comments {
		list = append(list, map[string]any{
			"author":     cm.Author,
			"body":       cm.Body,
			"created_at": cm.CreatedAt,
		})
	}
	return ctx.View("post/show", map[string]any{
		"csrf":        csrfToken(ctx),
		"title":       p.Title,
		"body":        p.Body,
		"excerpt":     p.Excerpt(),
		"summary":     p.Summary,
		"status_text": p.StatusText(),
		"created_at":  p.CreatedAt,
		"comments":    list,
	})
}

// New 新建文章表单页。
func (c *PostController) New(ctx *risego.Context) error {
	return ctx.View("post/new", map[string]any{
		"csrf":  csrfToken(ctx),
		"title": "写文章",
		"form":  map[string]any{"title": "", "body": ""},
		"error": "",
	})
}

// Create 保存文章：绑定 → 校验 → Service（事务 + Outbox 派发摘要任务）→ 跳转。
// 校验失败时带错误信息与已填内容重新渲染表单（自动转义）。
func (c *PostController) Create(ctx *risego.Context) error {
	var req validate.CreatePostForm
	if err := ctx.Bind(&req); err != nil {
		return ctx.View("post/new", map[string]any{
			"csrf":  csrfToken(ctx),
			"title": "写文章",
			"form":  map[string]any{"title": req.Title, "body": req.Body},
			"error": err.Error(),
		})
	}
	id, err := c.posts.Publish(ctx, req.Title, req.Body)
	if err != nil {
		return err
	}
	return ctx.Redirect("/post/" + strconv.FormatInt(id, 10))
}

// Delete 删除文章（软删除）后返回列表。
func (c *PostController) Delete(ctx *risego.Context) error {
	id := ctx.ParamInt64("id")
	if id <= 0 {
		return errs.ErrNotFound.WithMessage("文章不存在")
	}
	if err := c.posts.Delete(ctx, id); err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return errs.ErrNotFound.WithMessage("文章不存在")
		}
		return err
	}
	return ctx.Redirect("/")
}

// buildPageLinks 生成分页链接（保留搜索词 kw；仅 1 页时不输出分页条）。
func buildPageLinks(path, kw string, current, last int) []map[string]any {
	if last <= 1 {
		return nil
	}
	links := make([]map[string]any, 0, last)
	for n := 1; n <= last; n++ {
		links = append(links, map[string]any{
			"num":    n,
			"url":    pageURL(path, kw, n),
			"active": n == current,
		})
	}
	return links
}

// pageURL 构造分页地址：page=1 省略 page 参数，kw 非空时保留。
func pageURL(path, kw string, page int) string {
	q := url.Values{}
	if kw != "" {
		q.Set("kw", kw)
	}
	if page > 1 {
		q.Set("page", strconv.Itoa(page))
	}
	if enc := q.Encode(); enc != "" {
		return path + "?" + enc
	}
	return path
}
