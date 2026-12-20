package service

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/paginate"

	"example.com/risego-ai-t01/model"
)

// Service 用户业务逻辑。
type Service struct {
	db   *database.DB
	repo *orm.Repository[model.User]
}

// New 构造用户服务。
func New(db *database.DB) *Service {
	return &Service{db: db, repo: orm.New[model.User](db)}
}

// Create 创建用户；唯一冲突由 ORM 映射为 errs.ErrUniqueViolation。
func (s *Service) Create(ctx context.Context, username, email string) (int64, error) {
	u := model.User{Username: username, Email: email}
	if err := s.repo.Create(ctx, &u); err != nil {
		return 0, err
	}
	return u.ID, nil
}

// List 分页列表。
func (s *Service) List(ctx context.Context, page, perPage int) (*paginate.Result[model.User], error) {
	return s.repo.Query(ctx).OrderBy("id", orm.Desc).Paginate(ctx, page, perPage)
}

// Get 详情；未命中返回 errs.ErrNotFound。
func (s *Service) Get(ctx context.Context, id int64) (*model.User, error) {
	return s.repo.Find(ctx, id)
}
