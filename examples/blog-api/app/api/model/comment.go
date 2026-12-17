package model

import "time"

// Comment 评论；表名推断为 comment。
// 不嵌入 orm.Model：参考表只有主键与 created_at，没有 updated_at/deleted_at。
type Comment struct {
	ID        int64     `db:"id"         json:"id"`
	PostID    int64     `db:"post_id"    json:"post_id"`
	Author    string    `db:"author"     json:"author"`
	Body      string    `db:"body"       json:"body"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}
