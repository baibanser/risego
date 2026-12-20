package model

import "github.com/baibanser/risego/v2/orm"

// User 用户模型：表名推导为 user（snake_case 单数）。
type User struct {
	orm.Model
	Username string `db:"username" json:"username"`
	Email    string `db:"email"    json:"email"`
}
