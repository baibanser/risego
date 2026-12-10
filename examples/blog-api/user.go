package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/baibanser/risego"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/errs"
)

// CreateUserRequest 绑定与验证目标（文档 03 §8.1）。
type CreateUserRequest struct {
	Username string `json:"username" form:"username" validate:"required,min=3,max=30"`
	Email    string `json:"email"    form:"email"    validate:"required,email"`
}

// UserController 解析输入、调用 Service、组织响应；不写 SQL（总纲 §7.2）。
type UserController struct {
	svc *UserService
}

func NewUserController(svc *UserService) *UserController { return &UserController{svc: svc} }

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
	var req CreateUserRequest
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

// UserService 业务逻辑层：签名只接受 context.Context 与业务参数（文档 03 §11）。
type UserService struct {
	db *database.DB
}

func NewUserService(db *database.DB) *UserService { return &UserService{db: db} }

func (s *UserService) Paginate(ctx context.Context, page, perPage int) ([]map[string]any, error) {
	return s.db.Table("user").
		Field("id", "username", "email").
		OrderBy("id", database.Desc).
		Page(page, perPage).
		Get(ctx)
}

func (s *UserService) Find(ctx context.Context, id int64) (map[string]any, error) {
	return s.db.Table("user").Field("id", "username", "email").Where("id", id).First(ctx)
}

func (s *UserService) Create(ctx context.Context, in CreateUserRequest) (int64, error) {
	return s.db.Table("user").InsertGetID(ctx, map[string]any{
		"username": in.Username,
		"email":    in.Email,
	})
}
