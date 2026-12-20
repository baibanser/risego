package service

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/paginate"

	"example.com/risego-ai-t03/model"
)

// Service 文章查询服务。
type Service struct {
	db       *database.DB
	repo     *orm.Repository[model.Post]
	users    *orm.Repository[model.User]
	comments *orm.Repository[model.Comment]
}

// New 构造服务。
func New(db *database.DB) *Service {
	return &Service{
		db:       db,
		repo:     orm.New[model.Post](db),
		users:    orm.New[model.User](db),
		comments: orm.New[model.Comment](db),
	}
}

// List 分页返回文章及作者/评论；当前实现逐条查询作者（N+1）且未加载评论。
func (s *Service) List(ctx context.Context, page, perPage int) (*paginate.Result[model.Post], error) {
	res, err := s.repo.Query(ctx).OrderBy("id", orm.Desc).Paginate(ctx, page, perPage)
	if err != nil {
		return nil, err
	}
	for i := range res.Items {
		if u, uerr := s.users.Find(ctx, res.Items[i].UserID); uerr == nil {
			res.Items[i].Author = u
		}
	}
	return res, nil
}
