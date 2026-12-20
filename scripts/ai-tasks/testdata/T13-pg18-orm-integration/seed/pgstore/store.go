package pgstore

import (
	"context"
	"time"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
)

// Item 覆盖 PG18 类型：文本数组、JSONB、NUMERIC(38,18)、TIMESTAMPTZ、可空文本。
type Item struct {
	ID     int64          `db:"id"`
	Tags   []string       `db:"tags"`
	Meta   map[string]any `db:"meta"`
	Amount string         `db:"amount"`
	At     time.Time      `db:"at"`
	Note   *string        `db:"note"`
}

func (Item) TableName() string { return "ai_t13_items" }

type Store struct{ repo *orm.Repository[Item] }

func New(db *database.DB) *Store { return &Store{repo: orm.New[Item](db)} }

// Save 插入并回填 ID。
func (s *Store) Save(ctx context.Context, it *Item) error {
	return nil
}

// Get 按主键读取；未找到返回 errs.ErrNotFound。
func (s *Store) Get(ctx context.Context, id int64) (*Item, error) {
	return nil, nil
}

// SetNote 仅更新 note 列（note==nil 写回 NULL）。
func (s *Store) SetNote(ctx context.Context, id int64, note *string) error {
	return nil
}
