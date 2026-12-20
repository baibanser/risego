package model

import "github.com/baibanser/risego/v2/orm"

// User 作者模型。
type User struct {
	orm.Model
	Username string `db:"username" json:"username"`
}

// TableName 显式表名。
func (User) TableName() string { return "ai_users" }

// Post 文章模型；Author/Comments 为声明式关系字段（不映射数据库列）。
type Post struct {
	orm.Model
	UserID   int64     `db:"user_id" json:"user_id"`
	Title    string    `db:"title"   json:"title"`
	Author   *User     `db:"-" json:"-"`
	Comments []Comment `db:"-" json:"-"`
}

// TableName 显式表名。
func (Post) TableName() string { return "ai_posts" }

// Comment 评论模型。
type Comment struct {
	orm.Model
	PostID int64  `db:"post_id" json:"post_id"`
	Body   string `db:"body"    json:"body"`
}

// TableName 显式表名。
func (Comment) TableName() string { return "ai_comments" }
