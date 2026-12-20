package legacy

import "context"

// SchemaSQL 返回旧库迁移 DDL（需使用 TP5.1 时间戳预设 create_time/update_time/delete_time）。
func SchemaSQL() []string { return nil }

// Validate 校验 title(require|max:64) 与 email(require|email)，失败返回 *validate.Errors。
func Validate(ctx context.Context, data map[string]any) error { return nil }

// Render 渲染 templates/page.html（使用 present/notpresent 表示游客/登录态）。
func Render(data any) (string, error) { return "", nil }
