// Package request 是可编译的 README/Skills 示例：DTO 绑定、校验与统一响应。
package request

import "github.com/baibanser/risego/v2"

// CreateUserRequest 请求 DTO；validate 标签由 ctx.Bind 触发校验。
type CreateUserRequest struct {
	Username string `json:"username" form:"username" validate:"required,min=3,max=30"`
	Email    string `json:"email" form:"email" validate:"required,email"`
}

// CreateUserHandler 绑定 DTO 并在校验通过后返回 201；失败由框架映射为 422 包络。
func CreateUserHandler(c *risego.Context) error {
	var req CreateUserRequest
	if err := c.Bind(&req); err != nil {
		return err
	}
	return c.Created("创建成功", map[string]any{"username": req.Username, "email": req.Email})
}
