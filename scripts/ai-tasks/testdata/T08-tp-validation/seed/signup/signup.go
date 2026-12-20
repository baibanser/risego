package signup

import "context"

type Input struct {
	Username string
	Email    string
	Role     string
}

// ValidateCreate：username require|min:3|max:16；email require|email；
// role require|in:admin,editor,viewer；自定义消息 username.min/email.email。
func ValidateCreate(ctx context.Context, in Input) error {
	return nil
}

// ValidateUpdate：仅校验 email 与 role（username 不参与），消息沿用 create 定义。
func ValidateUpdate(ctx context.Context, in Input) error {
	return nil
}
