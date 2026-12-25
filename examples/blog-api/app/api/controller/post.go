package controller

import (
	"strconv"
	"strings"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/service"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/validate"
	"github.com/baibanser/risego/v2/paginate"
)

// PostResponse 响应 DTO（总纲 §7.3：不直接编码 Model）。
// Author/CommentCount 仅在请求 include 时填充，未请求时 omitempty 保持既有响应不变。
type PostResponse struct {
	ID           int64               `json:"id"`
	UserID       int64               `json:"user_id"`
	Title        string              `json:"title"`
	Body         string              `json:"body"`
	Summary      string              `json:"summary"`
	Status       int                 `json:"status"`
	StatusText   string              `json:"status_text"`
	Author       *PostAuthorResponse `json:"author,omitempty"`
	CommentCount *int                `json:"comment_count,omitempty"`
}

// PostAuthorResponse 列表 include=author 时的作者摘要 DTO。
type PostAuthorResponse struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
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

func toPostResponseWithInclude(p *model.Post, include service.PostInclude) PostResponse {
	out := toPostResponse(p)
	if include.Author && p.Author != nil {
		out.Author = &PostAuthorResponse{ID: p.Author.ID, Username: p.Author.Username}
	}
	if include.Comments {
		n := len(p.Comments)
		out.CommentCount = &n
	}
	return out
}

// PostController 文章模块。
type PostController struct {
	svc *service.PostService
}

func NewPostController(svc *service.PostService) *PostController {
	return &PostController{svc: svc}
}

// Index GET /api/v1/posts?page=1&per_page=15&include=author,comments
// include 仅接受白名单值 author/comments；非法值返回 422，未传时响应与默认列表一致。
func (h *PostController) Index(c *risego.Context) error {
	include, err := parsePostInclude(c.Query("include"))
	if err != nil {
		return err
	}
	page, err := h.svc.PaginateWithRelations(c, c.QueryInt("page", 1), c.QueryInt("per_page", 15), include)
	if err != nil {
		return err
	}
	items := make([]PostResponse, 0, len(page.Items))
	for i := range page.Items {
		items = append(items, toPostResponseWithInclude(&page.Items[i], include))
	}
	return c.Success("操作成功", paginateOf(page, items))
}

// parsePostInclude 解析 include 逗号列表并做白名单校验。
func parsePostInclude(raw string) (service.PostInclude, error) {
	var include service.PostInclude
	if strings.TrimSpace(raw) == "" {
		return include, nil
	}
	for _, part := range strings.Split(raw, ",") {
		switch strings.TrimSpace(part) {
		case "":
			continue
		case "author":
			include.Author = true
		case "comments":
			include.Comments = true
		default:
			return include, errs.ErrInvalid.WithMeta("include", part).WithMessage("不支持的 include 字段")
		}
	}
	return include, nil
}

// Show GET /api/v1/posts/{id}——summary 由 post.summarize 任务回填。
func (h *PostController) Show(c *risego.Context) error {
	id, err := c.ParamInt64E("id")
	if err != nil {
		return err // 非法 id → 422 包络
	}
	p, err := h.svc.Find(c, id)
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
	id, err := c.ParamInt64E("id")
	if err != nil {
		return err
	}
	var req validate.UpdatePostRequest
	if err := c.Bind(&req); err != nil {
		return err
	}
	p, err := h.svc.Update(c, id, req)
	if err != nil {
		return err
	}
	return c.Success("更新成功", toPostResponse(p))
}

// Destroy DELETE /api/v1/posts/{id}（软删除）。
func (h *PostController) Destroy(c *risego.Context) error {
	id, err := c.ParamInt64E("id")
	if err != nil {
		return err
	}
	if err := h.svc.Delete(c, id); err != nil {
		return err
	}
	return c.NoContent()
}

// paginateOf 按相同元数据重载 Items 类型（DTO 映射）。
func paginateOf(src *paginate.Result[model.Post], items []PostResponse) *paginate.Result[PostResponse] {
	return &paginate.Result[PostResponse]{Items: items, Total: src.Total, Page: src.Page, PerPage: src.PerPage}
}
