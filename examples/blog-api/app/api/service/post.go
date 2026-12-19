package service

import (
	"context"
	"sort"
	"time"

	"github.com/baibanser/risego/cache"
	"github.com/baibanser/risego/database"
	"github.com/baibanser/risego/examples/blog-api/app/api/job"
	"github.com/baibanser/risego/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/examples/blog-api/app/api/validate"
	"github.com/baibanser/risego/orm"
	"github.com/baibanser/risego/paginate"
	"github.com/baibanser/risego/queue"
)

const totalCacheTTL = time.Minute

// PostService 文章模块：创建后经队列派发摘要任务（异步解耦）；
// 同时为 API 与 Web MVC 页面提供查询/缓存能力。
type PostService struct {
	db       *database.DB
	repo     *orm.Repository[model.Post]
	comments *orm.Repository[model.Comment]
	cache    cache.Store
	totalKey string
}

func NewPostService(
	db *database.DB,
	repo *orm.Repository[model.Post],
	comments *orm.Repository[model.Comment],
	store cache.Store,
) *PostService {
	return &PostService{
		db:       db,
		repo:     repo,
		comments: comments,
		cache:    store,
		totalKey: cache.MustKey("blog", "post", "total"),
	}
}

// PostInclude 列表接口按需预加载的声明式关系白名单。
type PostInclude struct {
	Author   bool
	Comments bool
}

// Paginate API 分页列表（默认不加载关联）。
func (s *PostService) Paginate(ctx context.Context, page, perPage int) (*paginate.Result[model.Post], error) {
	return s.PaginateWithRelations(ctx, page, perPage, PostInclude{})
}

// PaginateWithRelations API 分页列表：仅对请求的 include 项显式 Preload，
// 每个关联一次批量查询（避免 N+1）；未请求时查询与响应保持默认形态。
func (s *PostService) PaginateWithRelations(ctx context.Context, page, perPage int, include PostInclude) (*paginate.Result[model.Post], error) {
	q := s.repo.Query(ctx)
	if include.Author {
		q = q.Preload("Author")
	}
	if include.Comments {
		q = q.Preload("Comments")
	}
	return q.OrderBy("id", orm.Desc).Paginate(ctx, page, perPage)
}

// Search Web 列表：按标题模糊搜索 + 分页（空 kw 即全量列表）。
func (s *PostService) Search(ctx context.Context, kw string, page, perPage int) (*paginate.Result[model.Post], error) {
	q := s.repo.Query(ctx)
	if kw != "" {
		q = q.WhereLike("title", "%"+kw+"%")
	}
	return q.OrderBy("id", orm.Desc).Paginate(ctx, page, perPage)
}

func (s *PostService) Find(ctx context.Context, id int64) (*model.Post, error) {
	return s.repo.Find(ctx, id)
}

// FindWithComments 详情 + 预载评论（orm.LoadHasMany 一次 IN 查询，避免 N+1）。
func (s *PostService) FindWithComments(ctx context.Context, id int64) (*model.Post, []model.Comment, error) {
	p, err := s.repo.Find(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if s.comments == nil {
		return p, nil, nil
	}
	grouped, err := orm.LoadHasMany[model.Post, model.Comment](ctx, s.comments, []model.Post{*p}, "ID", "post_id")
	if err != nil {
		return nil, nil, err
	}
	list := grouped[p.ID]
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.Before(list[j].CreatedAt)
		}
		return list[i].ID < list[j].ID
	})
	return p, list, nil
}

// SiteTotal 站点文章总数，缓存 60 秒（写路径失效，避免读到旧值）。
func (s *PostService) SiteTotal(ctx context.Context) (int64, error) {
	if s.cache == nil {
		return s.repo.Query(ctx).Count(ctx)
	}
	return cache.Remember(ctx, s.cache, s.totalKey, totalCacheTTL, func(ctx context.Context) (int64, error) {
		return s.repo.Query(ctx).Count(ctx)
	})
}

// Create 在单一事务内创建文章并经 DispatchTx 投递 post.summarize 任务
// （Transactional Outbox，ADR-018）：业务写与任务同事务原子提交，
// 任一步失败则整体回滚，消除「文章已落库但任务未投递」的丢失窗口。
func (s *PostService) Create(ctx context.Context, in validate.CreatePostRequest) (int64, error) {
	return s.create(ctx, model.Post{UserID: in.UserID, Title: in.Title, Body: in.Body, Status: 1})
}

// Publish Web 表单发布文章：演示页未接入登录，user_id 记 0（匿名作者）；
// 与 API 共用同一事务 + Outbox 投递逻辑。
func (s *PostService) Publish(ctx context.Context, title, body string) (int64, error) {
	return s.create(ctx, model.Post{Title: title, Body: body, Status: 1})
}

func (s *PostService) create(ctx context.Context, p model.Post) (int64, error) {
	if err := s.db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		txRepo := orm.New[model.Post](tx)
		if err := txRepo.Create(ctx, &p); err != nil {
			return err
		}
		return queue.DispatchTx(ctx, tx, job.NewSummarizePostJob(s.repo, p.ID))
	}); err != nil {
		return 0, err
	}
	s.invalidateTotal(ctx)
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

// Delete 软删除；成功后失效文章总数缓存。
func (s *PostService) Delete(ctx context.Context, id int64) error {
	if err := s.repo.Delete(ctx, id); err != nil {
		return err
	}
	s.invalidateTotal(ctx)
	return nil
}

// invalidateTotal 数据变更后删除缓存；删除失败不阻断业务（缓存最多 60 秒自愈）。
func (s *PostService) invalidateTotal(ctx context.Context) {
	if s.cache == nil {
		return
	}
	_ = s.cache.Delete(ctx, s.totalKey)
}
