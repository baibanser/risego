// Package model ORM 模型（嵌入 orm.Model；表名经 parseName 推导，
// D20：snake_case 单数——User→user、Post→post、Comment→comment）。
package model

import "github.com/baibanser/risego/v2/orm"

// User 用户。
type User struct {
	orm.Model
	Username string `db:"username" json:"username"`
	Email    string `db:"email"    json:"email"`
}

// Post 文章；summary 由 post.summarize 异步任务回填（queue:work）。
// Author/Comments 为声明式关系（ADR-046）：仅在显式 Preload 时加载，不映射数据库列。
type Post struct {
	orm.Model
	UserID   int64     `db:"user_id"  json:"user_id"`
	Title    string    `db:"title"    json:"title"`
	Body     string    `db:"body"     json:"body"`
	Summary  string    `db:"summary"  json:"summary"`
	Status   int       `db:"status"   json:"status"`
	Author   *User     `db:"-" json:"-"`
	Comments []Comment `db:"-" json:"-"`
}

// StatusText 状态文案（模型层简单领域行为，对应参考项目的获取器）。
func (p *Post) StatusText() string {
	if p.Status == 1 {
		return "已发布"
	}
	return "草稿"
}

// Excerpt 摘要（按 rune 截断，避免中文截半）。
func (p *Post) Excerpt() string {
	r := []rune(p.Body)
	if len(r) <= 60 {
		return p.Body
	}
	return string(r[:60]) + "…"
}
