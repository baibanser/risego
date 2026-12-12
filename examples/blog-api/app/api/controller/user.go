// Package controller 解析输入、调用 Service、组织响应；不写 SQL（总纲 §7.2）。
package controller

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/examples/blog-api/app/api/service"
	"github.com/baibanser/risego/examples/blog-api/app/api/validate"
)

// UserController 用户模块。
type UserController struct {
	svc *service.UserService
}

func NewUserController(svc *service.UserService) *UserController {
	return &UserController{svc: svc}
}

// Index GET /api/v1/users?page=1&per_page=15
func (h *UserController) Index(c *risego.Context) error {
	page, err := h.svc.Paginate(c, c.QueryInt("page", 1), c.QueryInt("per_page", 15))
	if err != nil {
		return err
	}
	return c.Success("操作成功", page)
}

// Show GET /api/v1/users/{id}
func (h *UserController) Show(c *risego.Context) error {
	u, err := h.svc.Find(c, c.ParamInt64("id"))
	if err != nil {
		return err // errs.ErrNotFound → 404 包络
	}
	return c.Success("操作成功", u)
}

// Create POST /api/v1/users
func (h *UserController) Create(c *risego.Context) error {
	var req validate.CreateUserRequest
	if err := c.Bind(&req); err != nil {
		return err // *validate.Errors → 422
	}
	id, err := h.svc.Create(c, req)
	if err != nil {
		var ee *errs.Error
		if errors.As(err, &ee) && ee.Status == http.StatusConflict {
			slog.Warn("duplicate user", "msg", err.Error())
		}
		return err
	}
	c.Response().Header().Set("Location", "/api/v1/users/"+strconv.FormatInt(id, 10))
	return c.Created("创建成功", map[string]any{"id": id})
}
