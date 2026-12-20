package service

import (
	"context"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/queue"

	"example.com/risego-ai-t02/job"
	"example.com/risego-ai-t02/model"
)

// CreateInput 创建订单输入。
type CreateInput struct {
	Item     string
	Quantity int
}

// Service 订单业务逻辑。
type Service struct {
	db   *database.DB
	repo *orm.Repository[model.Order]
}

// New 构造订单服务。
func New(db *database.DB) *Service {
	return &Service{db: db, repo: orm.New[model.Order](db)}
}

// Create 创建订单并投递 order.process 任务（当前实现不在同一事务内）。
func (s *Service) Create(ctx context.Context, in CreateInput) (int64, error) {
	o := model.Order{Item: in.Item, Quantity: in.Quantity, Status: "new"}
	if err := s.repo.Create(ctx, &o); err != nil {
		return 0, err
	}
	if err := queue.DispatchDB(ctx, s.db, job.NewProcessOrderJob(s.repo, o.ID)); err != nil {
		return 0, err
	}
	return o.ID, nil
}
