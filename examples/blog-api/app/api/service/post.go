package service

import (
	"context"
	"sort"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/job"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/validate"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/paginate"
	"github.com/baibanser/risego/v2/queue"
)

const totalCacheTTL = time.Minute

// PostService 文章模块：创建后经队列派发摘要任务（Transactional Outbox）；
// 同时为 API 与 Web MVC 页面提供查询/缓存能力。
type PostService struct {
	db       *database.DB
	repo     *orm.Repository[model.Post]
	comments *orm.Repository[model.Comment]
	cache    cache.Store
	totalKey string
}

// NewPostService 构造文章服务。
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

// PaginateWithRelations 仅对请求的 include 项显式 Preload，每个关联一次批量查询（避免 N+1）。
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

// Find 按主键查询文章。
func (s *PostService) Find(ctx context.Context, id int64) (*model.Post, error) {
	return s.repo.Find(ctx, id)
}

// FindWithComments 详情 + 声明式 Comments 显式 Preload（一次批量 IN 查询，避免 N+1）。
func (s *PostService) FindWithComments(ctx context.Context, id int64) (*model.Post, []model.Comment, error) {
	if s.comments == nil {
		p, err := s.repo.Find(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		return p, nil, nil
	}
	p, err := s.repo.Query(ctx).Preload("Comments").Where("id", id).First(ctx)
	if err != nil {
		return nil, nil, err
	}
	list := append([]model.Comment(nil), p.Comments...)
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
// （Transactional Outbox）：业务写与任务同事务原子提交，任一步失败整体回滚。
func (s *PostService) Create(ctx context.Context, in validate.CreatePostRequest) (int64, error) {
	return s.create(ctx, model.Post{UserID: in.UserID, Title: in.Title, Body: in.Body, Status: 1})
}

// Publish Web 表单发布文章：演示页未接入登录，user_id 记 0（匿名作者）。
func (s *PostService) Publish(ctx context.Context, title, body string) (int64, error) {
	return s.create(ctx, model.Post{Title: title, Body: body, Status: 1})
}

func (s *PostService) create(ctx context.Context, p model.Post) (int64, error) {
	if err := s.db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		txRepo := s.repo.WithExecutor(tx)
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

type updatePostMask struct {
	Title bool `db:"title"`
	Body  bool `db:"body"`
}

// Update 禁改 user_id/summary（summary 由异步任务维护）；PUT 使用 UpdateFields 投影更新，
// 写入与回查在同一显式事务内完成。
func (s *PostService) Update(ctx context.Context, id int64, in validate.UpdatePostRequest) (*model.Post, error) {
	var out *model.Post
	err := s.db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		repo := s.repo.WithExecutor(tx)
		if _, err := repo.Find(ctx, id); err != nil {
			return err
		}
		m := &model.Post{Title: in.Title, Body: in.Body}
		if _, err := repo.UpdateFields(ctx, id, m, orm.FieldsOf[model.Post](&updatePostMask{Title: true, Body: true})); err != nil {
			return err
		}
		got, err := repo.Find(ctx, id)
		if err != nil {
			return err
		}
		out = got
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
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
