// Package validate 请求绑定与验证目标（文档 03 §8.1；*validate.Errors → 422）。
package validate

// CreateUserRequest POST /api/v1/users。
type CreateUserRequest struct {
	Username string `json:"username" form:"username" validate:"required,min=3,max=30"`
	Email    string `json:"email"    form:"email"    validate:"required,email"`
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
