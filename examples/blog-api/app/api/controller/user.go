// Package controller 解析输入、调用 Service、组织响应；不写 SQL、不开事务。
package controller

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/baibanser/risego/v2"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/service"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/validate"
)

// UserController 用户模块。
type UserController struct {
	svc *service.UserService
}

// NewUserController 构造用户控制器。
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
	id, err := c.ParamInt64E("id")
	if err != nil {
		return err
	}
	u, err := h.svc.Find(c, id)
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

// Update PUT /api/v1/users/{id}（完整替换语义）。
func (h *UserController) Update(c *risego.Context) error {
	id, err := c.ParamInt64E("id")
	if err != nil {
		return err
	}
	var req validate.UpdateUserRequest
	if err := c.Bind(&req); err != nil {
		return err
	}
	u, err := h.svc.Update(c, id, service.UpdateUserInput{
		Username: req.Username,
		Email:    req.Email,
	})
	if err != nil {
		return err
	}
	return c.Success("更新成功", u)
}

// Patch PATCH /api/v1/users/{id}（仅更新已提交字段）。
func (h *UserController) Patch(c *risego.Context) error {
	id, err := c.ParamInt64E("id")
	if err != nil {
		return err
	}
	var req validate.PatchUserRequest
	if err := c.Bind(&req); err != nil {
		return err
	}
	if err := req.Validate(); err != nil {
		return err
	}
	u, err := h.svc.Patch(c, id, service.PatchUserInput{
		Username: req.Username,
		Email:    req.Email,
	})
	if err != nil {
		return err
	}
	return c.Success("更新成功", u)
}

// Destroy DELETE /api/v1/users/{id}（软删除）。
func (h *UserController) Destroy(c *risego.Context) error {
	id, err := c.ParamInt64E("id")
	if err != nil {
		return err
	}
	if err := h.svc.Delete(c, id); err != nil {
		return err
	}
	return c.NoContent()
}
