package controller

import (
	"strconv"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/paginate"

	"example.com/risego-ai-t01/model"
	"example.com/risego-ai-t01/service"
	"example.com/risego-ai-t01/validate"
)

// UserResponse 响应 DTO。
type UserResponse struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

func toUserResponse(u *model.User) UserResponse {
	return UserResponse{ID: u.ID, Username: u.Username, Email: u.Email}
}

// UserController 用户接口控制器。
type UserController struct {
	svc *service.Service
}

// New 构造控制器。
func New(svc *service.Service) *UserController {
	return &UserController{svc: svc}
}

// Index GET /api/v1/users
func (h *UserController) Index(c *risego.Context) error {
	page, err := h.svc.List(c, c.QueryInt("page", 1), c.QueryInt("per_page", 15))
	if err != nil {
		return err
	}
	items := make([]UserResponse, 0, len(page.Items))
	for i := range page.Items {
		items = append(items, toUserResponse(&page.Items[i]))
	}
	return c.Success("操作成功", &paginate.Result[UserResponse]{
		Items: items, Total: page.Total, Page: page.Page, PerPage: page.PerPage,
	})
}

// Show GET /api/v1/users/{id}
func (h *UserController) Show(c *risego.Context) error {
	id, err := c.ParamInt64E("id")
	if err != nil {
		return err
	}
	u, err := h.svc.Get(c, id)
	if err != nil {
		return err
	}
	return c.Success("操作成功", toUserResponse(u))
}

// Create POST /api/v1/users
func (h *UserController) Create(c *risego.Context) error {
	var req validate.CreateUserRequest
	if err := c.Bind(&req); err != nil {
		return err
	}
	id, err := h.svc.Create(c, req.Username, req.Email)
	if err != nil {
		return err
	}
	c.Response().Header().Set("Location", "/api/v1/users/"+strconv.FormatInt(id, 10))
	return c.Created("创建成功", map[string]any{"id": id})
}
