package controller

import (
	"strconv"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/examples/blog-api/app/api/service"
	"github.com/baibanser/risego/examples/blog-api/app/api/validate"
	"github.com/baibanser/risego/paginate"
)

// PostResponse 响应 DTO（总纲 §7.3：不直接编码 Model）。
type PostResponse struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	Summary    string `json:"summary"`
	Status     int    `json:"status"`
	StatusText string `json:"status_text"`
}

func toPostResponse(p *model.Post) PostResponse {
	return PostResponse{
		ID:         p.ID,
		UserID:     p.UserID,
		Title:      p.Title,
		Body:       p.Body,
		Summary:    p.Summary,
		Status:     p.Status,
		StatusText: p.StatusText(),
	}
}

// PostController 文章模块。
type PostController struct {
	svc *service.PostService
}

func NewPostController(svc *service.PostService) *PostController {
	return &PostController{svc: svc}
}

// Index GET /api/v1/posts?page=1&per_page=15
func (h *PostController) Index(c *risego.Context) error {
	page, err := h.svc.Paginate(c, c.QueryInt("page", 1), c.QueryInt("per_page", 15))
	if err != nil {
		return err
	}
	items := make([]PostResponse, 0, len(page.Items))
	for i := range page.Items {
		items = append(items, toPostResponse(&page.Items[i]))
	}
	return c.Success("操作成功", paginateOf(page, items))
}

// Show GET /api/v1/posts/{id}——summary 由 post.summarize 任务回填。
func (h *PostController) Show(c *risego.Context) error {
	p, err := h.svc.Find(c, c.ParamInt64("id"))
	if err != nil {
		return err // errs.ErrNotFound → 404 包络
	}
	return c.Success("操作成功", toPostResponse(p))
}

// Create POST /api/v1/posts——创建后派发 post.summarize 异步任务。
func (h *PostController) Create(c *risego.Context) error {
	var req validate.CreatePostRequest
	if err := c.Bind(&req); err != nil {
		return err // *validate.Errors → 422
	}
	id, err := h.svc.Create(c, req)
	if err != nil {
		return err
	}
	c.Response().Header().Set("Location", "/api/v1/posts/"+strconv.FormatInt(id, 10))
	return c.Created("创建成功，摘要生成中", map[string]any{"id": id})
}

// Update PUT /api/v1/posts/{id}（需 post.update 权限）。
func (h *PostController) Update(c *risego.Context) error {
	var req validate.UpdatePostRequest
	if err := c.Bind(&req); err != nil {
		return err
	}
	p, err := h.svc.Update(c, c.ParamInt64("id"), req)
	if err != nil {
		return err
	}
	return c.Success("更新成功", toPostResponse(p))
}

// Destroy DELETE /api/v1/posts/{id}（软删除）。
func (h *PostController) Destroy(c *risego.Context) error {
	if err := h.svc.Delete(c, c.ParamInt64("id")); err != nil {
		return err
	}
	return c.NoContent()
}

// paginateOf 按相同元数据重载 Items 类型（DTO 映射）。
func paginateOf(src *paginate.Result[model.Post], items []PostResponse) *paginate.Result[PostResponse] {
	return &paginate.Result[PostResponse]{Items: items, Total: src.Total, Page: src.Page, PerPage: src.PerPage}
}
