package service

import (
	"context"

	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/examples/blog-api/app/api/job"
	"github.com/baibanser/risego/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/examples/blog-api/app/api/validate"
	"github.com/baibanser/risego/orm"
	"github.com/baibanser/risego/paginate"
	"github.com/baibanser/risego/queue"
)

// PostService 文章模块：创建后经队列派发摘要任务（异步解耦）。
type PostService struct {
	db   *database.DB
	repo *orm.Repository[model.Post]
}

func NewPostService(db *database.DB, repo *orm.Repository[model.Post]) *PostService {
	return &PostService{db: db, repo: repo}
}

func (s *PostService) Paginate(ctx context.Context, page, perPage int) (*paginate.Result[model.Post], error) {
	return s.repo.Query(ctx).OrderBy("id", orm.Desc).Paginate(ctx, page, perPage)
}

func (s *PostService) Find(ctx context.Context, id int64) (*model.Post, error) {
	return s.repo.Find(ctx, id)
}

// Create 在单一事务内创建文章并经 DispatchTx 投递 post.summarize 任务
// （Transactional Outbox，ADR-018）：业务写与任务同事务原子提交，
// 任一步失败则整体回滚，消除「文章已落库但任务未投递」的丢失窗口。
func (s *PostService) Create(ctx context.Context, in validate.CreatePostRequest) (int64, error) {
	p := model.Post{UserID: in.UserID, Title: in.Title, Body: in.Body}
	if err := s.db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		txRepo := orm.New[model.Post](tx)
		if err := txRepo.Create(ctx, &p); err != nil {
			return err
		}
		return queue.DispatchTx(ctx, tx, job.NewSummarizePostJob(s.repo, p.ID))
	}); err != nil {
		return 0, err
	}
	return p.ID, nil
}

// Update 禁改 user_id/summary（summary 由异步任务维护）。
func (s *PostService) Update(ctx context.Context, id int64, in validate.UpdatePostRequest) (*model.Post, error) {
	if _, err := s.repo.Find(ctx, id); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateByID(ctx, id, map[string]any{"title": in.Title, "body": in.Body}); err != nil {
		return nil, err
	}
	return s.repo.Find(ctx, id)
}

// Delete 软删除。
func (s *PostService) Delete(ctx context.Context, id int64) error {
	return s.repo.Delete(ctx, id)
}
