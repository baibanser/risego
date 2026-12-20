package bookstore

import (
	"context"

	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/orm"
)

// Book 是模块内资源模型；Bookstore 负责完整 CRUD 生命周期。
type Book struct {
	ID     int64  `db:"id" json:"id"`
	Title  string `db:"title" json:"title"`
	Author string `db:"author" json:"author"`
	Status string `db:"status" json:"status"`
}

// Patch 是 PATCH 三态输入：未设置 = 不修改，Some = 更新，Null = 显式清空（仅 Author 可空）。
type Patch struct {
	Title  orm.Optional[string] `json:"title"`
	Author orm.Optional[string] `json:"author"`
	Status orm.Optional[string] `json:"status"`
}

type Store struct {
	books  map[int64]Book
	nextID int64
}

func NewStore() *Store {
	return &Store{books: map[int64]Book{}, nextID: 1}
}

// Create 校验 title 非空并分配自增 ID 后保存。
func (s *Store) Create(ctx context.Context, b Book) (Book, error) {
	return Book{}, errs.NewError("invalid_argument", "Create 未实现")
}

// Get 未找到返回 errs.ErrNotFound。
func (s *Store) Get(ctx context.Context, id int64) (Book, error) {
	return Book{}, errs.ErrNotFound
}

// Update 完整替换（PUT）：title 不得为空，找不到返回 errs.ErrNotFound。
func (s *Store) Update(ctx context.Context, id int64, b Book) (Book, error) {
	return Book{}, errs.NewError("invalid_argument", "Update 未实现")
}

// Patch 局部更新：未设置字段不变；Title/Status 为 Null 时返回 errs.ErrInvalid；
// Author 为 Null 时清空；找不到返回 errs.ErrNotFound。
func (s *Store) Patch(ctx context.Context, id int64, p Patch) (Book, error) {
	return Book{}, errs.NewError("invalid_argument", "Patch 未实现")
}

// Delete 找不到返回 errs.ErrNotFound。
func (s *Store) Delete(ctx context.Context, id int64) error {
	return errs.ErrNotFound
}
