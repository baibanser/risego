// Package model ORM 模型（嵌入 orm.Model；表名经 parseName 推导，
// D20：snake_case 单数——User→user、Post→post）。
package model

import "github.com/baibanser/risego/orm"

// User 用户。
type User struct {
	orm.Model
	Username string `db:"username" json:"username"`
	Email    string `db:"email"    json:"email"`
}

// Post 文章；summary 由 post.summarize 异步任务回填（queue:work）。
type Post struct {
	orm.Model
	UserID  int64  `db:"user_id"  json:"user_id"`
	Title   string `db:"title"    json:"title"`
	Body    string `db:"body"     json:"body"`
	Summary string `db:"summary"  json:"summary"`
}
