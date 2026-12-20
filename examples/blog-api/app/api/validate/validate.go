// Package validate 请求绑定与验证目标（文档 03 §8.1；*validate.Errors → 422）。
package validate

import (
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
	rvalidate "github.com/baibanser/risego/v2/validate"
)

// CreateUserRequest POST /api/v1/users。
type CreateUserRequest struct {
	Username string `json:"username" form:"username" validate:"required,min=3,max=30"`
	Email    string `json:"email"    form:"email"    validate:"required,email"`
}

// UpdateUserRequest PUT /api/v1/users/{id}（完整更新：未提交字段按零值写入）。
type UpdateUserRequest struct {
	Username string `json:"username" form:"username" validate:"required,min=3,max=30"`
	Email    string `json:"email"    form:"email"    validate:"required,email"`
}

// PatchUserRequest PATCH /api/v1/users/{id}（三态：缺键=None，null=Null，提交值=Some）。
// 字段规则由 Validate() 对 Some 值投影执行；username/email 非 nullable。
type PatchUserRequest struct {
	Username orm.Optional[string] `json:"username" form:"username" validate:"-"`
	Email    orm.Optional[string] `json:"email"    form:"email"    validate:"-"`
}

// Validate 校验 PATCH 三态与字段规则；空补丁或显式 null 返回 invalid_argument（422）。
func (r PatchUserRequest) Validate() error {
	if r.Username.IsNull() {
		return errs.ErrInvalid.WithMessage("字段 username 不允许显式 null")
	}
	if r.Email.IsNull() {
		return errs.ErrInvalid.WithMessage("字段 email 不允许显式 null")
	}
	if !r.Username.IsSet() && !r.Email.IsSet() {
		return errs.ErrInvalid.WithMessage("PATCH 至少需要一个已提交字段")
	}
	// 仅对已提交（Some）字段投影校验；缺键字段不参与，显式空串/非法值仍被拒绝。
	if v, ok := r.Username.Get(); ok {
		check := struct {
			Username string `json:"username" validate:"required,min=3,max=30"`
		}{Username: v}
		if err := rvalidate.Struct(&check); err != nil {
			return err
		}
	}
	if v, ok := r.Email.Get(); ok {
		check := struct {
			Email string `json:"email" validate:"required,email"`
		}{Email: v}
		if err := rvalidate.Struct(&check); err != nil {
			return err
		}
	}
	return nil
}

// CreatePostRequest POST /api/v1/posts。
type CreatePostRequest struct {
	UserID int64  `json:"user_id" validate:"required,min=1"`
	Title  string `json:"title"   validate:"required,min=1,max=128"`
	Body   string `json:"body"    validate:"required,min=1"`
}

// UpdatePostRequest PUT /api/v1/posts/{id}。
type UpdatePostRequest struct {
	Title string `json:"title" validate:"required,min=1,max=128"`
	Body  string `json:"body"  validate:"required,min=1"`
}

// CreatePostForm POST /post（Web MVC 表单提交；规则对应参考博客标题/正文约束）。
type CreatePostForm struct {
	Title string `form:"title" json:"title" validate:"required,max=100"`
	Body  string `form:"body"  json:"body"  validate:"required,min=10"`
}
