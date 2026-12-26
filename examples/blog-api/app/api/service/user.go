// Package service 业务逻辑层：数据访问经 orm.Repository，事务显式传参（D10）。
package service

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/baibanser/risego/v2/cache"
	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/v2/examples/blog-api/app/api/validate"
	"github.com/baibanser/risego/v2/orm"
	"github.com/baibanser/risego/v2/paginate"
)

const userDetailCacheTTL = time.Minute

// UserService 用户模块。
type UserService struct {
	db    *database.DB
	repo  *orm.Repository[model.User]
	cache cache.Store
}

// NewUserService 构造用户服务；cacheStore 为 nil 时关闭详情缓存。
func NewUserService(db *database.DB, repo *orm.Repository[model.User], store cache.Store) *UserService {
	return &UserService{db: db, repo: repo, cache: store}
}

// Paginate 分页列表（count + data 两条 SQL）。
func (s *UserService) Paginate(ctx context.Context, page, perPage int) (*paginate.Result[model.User], error) {
	return s.repo.Query(ctx).OrderBy("id", orm.Desc).Paginate(ctx, page, perPage)
}

// Find 未命中 → errs.ErrNotFound（404 包络）。
// 详情经 cache.Remember 缓存 60 秒（防击穿；错误不缓存），写路径成功后主动失效。
func (s *UserService) Find(ctx context.Context, id int64) (*model.User, error) {
	if s.cache == nil {
		return s.repo.Find(ctx, id)
	}
	u, err := cache.Remember(ctx, s.cache, userDetailKey(id), userDetailCacheTTL, func(ctx context.Context) (model.User, error) {
		got, err := s.repo.Find(ctx, id)
		if err != nil {
			return model.User{}, err
		}
		return *got, nil
	})
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// Create 唯一约束冲突 → errs.ErrUniqueViolation（409 包络）。
func (s *UserService) Create(ctx context.Context, in validate.CreateUserRequest) (int64, error) {
	u := model.User{Username: in.Username, Email: in.Email}
	if err := s.repo.Create(ctx, &u); err != nil {
		return 0, err
	}
	return u.ID, nil
}

// UpdateUserInput PUT 完整更新输入。
type UpdateUserInput struct {
	Username string
	Email    string
}

type updateUserMask struct {
	Username bool `db:"username"`
	Email    bool `db:"email"`
}

// Update 按 PUT 完整更新语义写入 username/email；写入与回查在同一显式事务内完成，
// 成功后失效详情缓存。事务内经 repo.WithExecutor(tx) 沿用同一仓储配置。
func (s *UserService) Update(ctx context.Context, id int64, in UpdateUserInput) (*model.User, error) {
	m := &model.User{Username: in.Username, Email: in.Email}
	mask := &updateUserMask{Username: true, Email: true}
	var out *model.User
	err := s.db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		repo := s.repo.WithExecutor(tx)
		if _, err := repo.UpdateFields(ctx, id, m, orm.FieldsOf[model.User](mask)); err != nil {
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
	s.invalidateDetail(ctx, id)
	return out, nil
}

// PatchUserInput PATCH 部分更新输入（三态：缺键=None，null=Null，提交值=Some）。
type PatchUserInput struct {
	Username orm.Optional[string] `db:"username"`
	Email    orm.Optional[string] `db:"email"`
}

// Patch 按 PATCH 三态仅更新已提交字段；更新与回查在同一显式事务内完成，成功后失效详情缓存。
func (s *UserService) Patch(ctx context.Context, id int64, in PatchUserInput) (*model.User, error) {
	var out *model.User
	err := s.db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		repo := s.repo.WithExecutor(tx)
		if _, err := repo.UpdatePatch(ctx, id, orm.PatchOf[model.User](&in)); err != nil {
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
	s.invalidateDetail(ctx, id)
	return out, nil
}

// Delete 软删除；成功后失效详情缓存。
func (s *UserService) Delete(ctx context.Context, id int64) error {
	if err := s.repo.Delete(ctx, id); err != nil {
		return err
	}
	s.invalidateDetail(ctx, id)
	return nil
}

// FirstOrCreateByUsername 供 Seeder 使用（按 username 幂等）。
func (s *UserService) FirstOrCreateByUsername(ctx context.Context, username, email string) (*model.User, error) {
	u, err := s.repo.Query(ctx).Where("username", username).First(ctx)
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, errs.ErrNotFound) {
		return nil, err
	}
	created := model.User{Username: username, Email: email}
	if err := s.repo.Create(ctx, &created); err != nil {
		return nil, err
	}
	return &created, nil
}

func userDetailKey(id int64) string {
	return cache.MustKey("blog", "user", "detail", strconv.FormatInt(id, 10))
}

// invalidateDetail 数据变更后删除缓存；删除失败不阻断业务（缓存最多 60 秒自愈）。
func (s *UserService) invalidateDetail(ctx context.Context, id int64) {
	if s.cache == nil {
		return
	}
	_ = s.cache.Delete(ctx, userDetailKey(id))
}
